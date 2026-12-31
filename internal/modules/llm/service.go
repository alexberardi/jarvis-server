package llm

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/llm/dates"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/jsonmode"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
	"github.com/alexberardi/jarvis-server/internal/platform/db"
	"github.com/alexberardi/jarvis-server/internal/platform/queue"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// Service is the llm module's in-process API (02 §11): CC, OCR and phone call it directly;
// the HTTP handlers on the llm listener are thin adapters over it.
type Service struct {
	resolver Resolver
	client   *http.Client
	settings *settings.Service
	log      *slog.Logger
	clockMu  sync.RWMutex
	nowFn    func() time.Time

	// bg caps concurrent background calls (sync, streamed and queued alike): "one background
	// LLM call at a time" by default (03 §11, PLAN §3.2).
	bg chan struct{}

	// Live-first admission (autonomy PLAN §0.1), per engine (engineKey): live calls in flight,
	// when the last one ended, and a channel closed (and replaced) whenever one ends.
	lmu      sync.Mutex
	liveN    map[string]int
	liveEnd  map[string]time.Time
	liveWake chan struct{}
	// Test overrides for llm.background.live_grace_ms (0: the setting) and
	// llm.background.max_tokens (nil: the setting).
	graceOverride time.Duration
	capOverride   *int
	// Test overrides for the stream watchdog (0: the settings).
	idleOverride, firstOverride time.Duration

	mu      sync.Mutex
	streams map[string]*streamHandle

	// The live brain's current outage (BrainProblem) and who hears when one starts.
	pmu         sync.Mutex
	problem     *BrainProblem
	onBrainDown func(BrainProblem)

	db       *db.DB
	queue    *queue.Queue
	nmu      sync.RWMutex
	handlers map[string]NotifyFunc
}

// ServiceConfig builds a Service.
type ServiceConfig struct {
	Resolver Resolver
	// HTTPClient talks to engines; nil uses a client without an overall timeout (streams are
	// long; non-stream calls are bounded by llm.request_timeout_seconds, streams by
	// llm.stream_idle_timeout_seconds between engine bytes).
	HTTPClient *http.Client
	// Settings supplies the label defaults; nil uses the definitions' defaults.
	Settings *settings.Service
	Log      *slog.Logger
	// BackgroundParallel caps concurrent background calls; default 1.
	BackgroundParallel int
	// DB and Queue enable Enqueue (the durable job path).
	DB    *db.DB
	Queue *queue.Queue
	// OnBrainDown, if set, runs (in its own goroutine) when the live label's remote brain starts
	// refusing requests: once per outage (N7, BrainProblem).
	OnBrainDown func(BrainProblem)
	// LiveGrace, when > 0, replaces llm.background.live_grace_ms (tests: the 4 s default is a
	// real wait for every background call after a live one).
	LiveGrace time.Duration
}

// NewService builds a Service.
func NewService(c ServiceConfig) *Service {
	s := &Service{streams: map[string]*streamHandle{}, handlers: map[string]NotifyFunc{},
		liveN: map[string]int{}, liveEnd: map[string]time.Time{}, liveWake: make(chan struct{})}
	s.graceOverride = c.LiveGrace // here, not in configure: Register reconfigures without it
	s.configure(c)
	return s
}

func (s *Service) configure(c ServiceConfig) {
	s.resolver = c.Resolver
	s.client = c.HTTPClient
	s.settings = c.Settings
	s.log = c.Log
	if s.log == nil {
		s.log = slog.Default()
	}
	n := c.BackgroundParallel
	if n <= 0 {
		n = 1
	}
	s.bg = make(chan struct{}, n)
	s.db, s.queue = c.DB, c.Queue
	s.pmu.Lock()
	s.onBrainDown = c.OnBrainDown
	s.pmu.Unlock()
}

// setNow swaps the clock (tests).
func (s *Service) setNow(f func() time.Time) {
	s.clockMu.Lock()
	s.nowFn = f
	s.clockMu.Unlock()
}

// setAdmission overrides the live grace and the background max-tokens cap (tests).
func (s *Service) setAdmission(grace time.Duration, maxTokens int) {
	s.lmu.Lock()
	s.graceOverride, s.capOverride = grace, &maxTokens
	s.lmu.Unlock()
}

// setStreamIdle overrides the stream idle window and the first-byte allowance (tests).
func (s *Service) setStreamIdle(idle, first time.Duration) {
	s.lmu.Lock()
	s.idleOverride, s.firstOverride = idle, first
	s.lmu.Unlock()
}

func (s *Service) now() time.Time {
	s.clockMu.RLock()
	f := s.nowFn
	s.clockMu.RUnlock()
	if f == nil {
		return time.Now()
	}
	return f()
}

func (s *Service) httpClient() *http.Client {
	if s.client != nil {
		return s.client
	}
	return http.DefaultClient
}

// --- settings ---

func (s *Service) setting(ctx context.Context, key string) string {
	if s.settings != nil {
		return s.settings.String(ctx, key, settings.Scope{})
	}
	for _, d := range Definitions {
		if d.Key == key {
			return fmt.Sprint(d.Default)
		}
	}
	return ""
}

// labelBudget is the label's default thinking budget (llm.<label>.reasoning_budget).
// "server" (or anything unparsable) means send nothing, leaving the engine's launch flags in
// charge: the legacy blank, which the platform settings can't store (empty means default).
func (s *Service) labelBudget(ctx context.Context, label string) *int {
	raw := strings.TrimSpace(s.setting(ctx, "llm."+label+".reasoning_budget"))
	if raw == "" || raw == "None" || strings.EqualFold(raw, "server") {
		return nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return nil
	}
	return &n
}

func (s *Service) requestTimeout(ctx context.Context) time.Duration {
	n, err := strconv.Atoi(s.setting(ctx, "llm.request_timeout_seconds"))
	if err != nil || n <= 0 {
		n = 240
	}
	return time.Duration(n) * time.Second
}

// streamIdle is how long a stream may go without a byte from the engine
// (llm.stream_idle_timeout_seconds; 0 turns the watchdog off) and the allowance before the
// first byte: at least llm.request_timeout_seconds, since an engine sends nothing (not even
// headers) while it evaluates a long prompt.
func (s *Service) streamIdle(ctx context.Context) (idle, first time.Duration) {
	s.lmu.Lock()
	idle, first = s.idleOverride, s.firstOverride
	s.lmu.Unlock()
	if idle > 0 {
		return idle, max(idle, first)
	}
	n, err := strconv.Atoi(s.setting(ctx, "llm.stream_idle_timeout_seconds"))
	if err != nil || n < 0 {
		n = 60
	}
	if n == 0 {
		return 0, 0
	}
	idle = time.Duration(n) * time.Second
	return idle, max(idle, s.requestTimeout(ctx))
}

// --- labels ---

// echoLabel is the model name the legacy API echoed: "live"/"background" as sent (any case),
// anything else forced to "live".
func echoLabel(model string) string {
	if strings.EqualFold(model, LabelLive) || strings.EqualFold(model, LabelBackground) {
		return model
	}
	return LabelLive
}

// notLoaded is the model service's 503 (model_not_loaded).
func notLoaded(label string, err error) *APIError {
	state, reason := "unavailable", err.Error()
	var nr *NotReadyError
	if errors.As(err, &nr) {
		state, reason = nr.State, nr.Reason
	}
	if reason == "" {
		reason = "not loaded yet"
	}
	st := map[string]any{"status": state}
	if nr != nil && nr.Reason != "" {
		st["error"] = nr.Reason
	}
	msg := fmt.Sprintf("%s model is %s: %s", label, state, reason)
	if state == StateGPUUnavailable {
		msg = reason // already a sentence for the user
	}
	return &APIError{Status: http.StatusServiceUnavailable, Type: "model_not_loaded",
		Message: msg, Code: "model_not_loaded",
		Extra: map[string]any{"slot": label, "state": st}}
}

// UserMessage returns the sentence to show a user for an LLM error that has one (a label
// refused because its GPU is unusable), and ok; otherwise "", false.
func UserMessage(err error) (string, bool) {
	var ae *APIError
	if errors.As(err, &ae) {
		if st, _ := ae.Extra["state"].(map[string]any); st != nil && st["status"] == StateGPUUnavailable {
			return ae.Message, true
		}
	}
	var nr *NotReadyError
	if errors.As(err, &nr) && nr.State == StateGPUUnavailable && nr.Reason != "" {
		return nr.Reason, true
	}
	return "", false
}

func (s *Service) endpoint(ctx context.Context, label string) (Endpoint, error) {
	if s.resolver == nil {
		return Endpoint{}, notLoaded(label, &NotReadyError{State: StateNotConfigured, Reason: "no engine resolver"})
	}
	ep, err := s.resolver.Resolve(ctx, label)
	if err != nil && loading(err) {
		if wait, _ := ctx.Value(readyWaitKey{}).(time.Duration); wait > 0 {
			ep, err = s.waitReady(ctx, label, wait, err)
		}
	}
	if err != nil {
		return ep, notLoaded(label, err)
	}
	return ep, nil
}

type readyWaitKey struct{}

// readyPoll is how often a waiting call asks the resolver again.
var readyPoll = 250 * time.Millisecond

// WithReadyWait makes Chat, Stream and Embed calls on ctx wait up to d for a label whose
// engine is still loading (a restart or upgrade reloads the model for 5-10 s) instead of
// failing at once with 503 model_not_loaded (A10 F22). A failed, unconfigured or remote label
// fails at once as before. The HTTP API doesn't set it: its clients keep legacy's 503.
func WithReadyWait(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, readyWaitKey{}, d)
}

func loading(err error) bool {
	var nr *NotReadyError
	return errors.As(err, &nr) && nr.State == StateLoading
}

// waitReady polls the resolver until the label is ready, stops loading, ctx ends or wait
// passes; the last error says how long it waited.
func (s *Service) waitReady(ctx context.Context, label string, wait time.Duration, err error) (Endpoint, error) {
	deadline := time.Now().Add(wait)
	t := time.NewTicker(readyPoll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return Endpoint{}, err
		case <-t.C:
		}
		ep, rerr := s.resolver.Resolve(ctx, label)
		if rerr == nil || !loading(rerr) {
			return ep, rerr
		}
		err = rerr
		if !time.Now().Before(deadline) {
			var nr *NotReadyError
			errors.As(err, &nr)
			reason := strings.TrimSpace(nr.Reason + fmt.Sprintf(" (still loading after waiting %s; try again in a moment)", wait))
			return Endpoint{}, &NotReadyError{State: nr.State, Reason: reason}
		}
	}
}

// --- admission ---

// engineKey identifies an engine: its base URL without trailing slashes or "/v1", so two
// labels served by one llama-server share a key.
func engineKey(ep Endpoint) string {
	k := strings.TrimRight(ep.BaseURL, "/")
	k = strings.TrimSuffix(k, "/v1")
	return strings.TrimRight(k, "/")
}

// background reports whether a call yields to live ones: the background label, or a
// background priority on any label.
func background(label, priority string) bool {
	return label == LabelBackground || priority == PriorityBackground
}

// acquire admits a call. A live call never waits; it is counted against its engine until
// released. A background call takes a bg slot, then waits until no live call is in flight on
// its engine and the grace since the last one ended has passed (live-first, PLAN §0.1).
func (s *Service) acquire(ctx context.Context, label string, ep Endpoint, priority string) (func(), error) {
	key := engineKey(ep)
	if !background(label, priority) {
		s.lmu.Lock()
		s.liveN[key]++
		s.lmu.Unlock()
		return func() {
			s.lmu.Lock()
			s.liveN[key]--
			s.liveEnd[key] = admissionNow()
			close(s.liveWake)
			s.liveWake = make(chan struct{})
			s.lmu.Unlock()
		}, nil
	}
	select {
	case s.bg <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := s.waitLive(ctx, key); err != nil {
		<-s.bg
		return nil, err
	}
	return func() { <-s.bg }, nil
}

// admissionNow is the admission clock: always the real one, so a test that freezes s.now()
// (jobs) can't stall a grace period forever.
func admissionNow() time.Time { return time.Now() }

// waitLive blocks until no live call is in flight on the engine and the grace since the last
// one ended has passed, or ctx ends.
func (s *Service) waitLive(ctx context.Context, key string) error {
	grace := s.liveGrace(ctx)
	for {
		s.lmu.Lock()
		n := s.liveN[key]
		left := grace - admissionNow().Sub(s.liveEnd[key])
		if n == 0 && left <= 0 {
			s.lmu.Unlock()
			return nil
		}
		wake := s.liveWake
		s.lmu.Unlock()
		var t *time.Timer
		var timer <-chan time.Time
		if n == 0 {
			t = time.NewTimer(left)
			timer = t.C
		}
		select {
		case <-wake:
		case <-timer:
		case <-ctx.Done():
		}
		if t != nil {
			t.Stop()
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
}

// liveGrace is llm.background.live_grace_ms.
func (s *Service) liveGrace(ctx context.Context) time.Duration {
	s.lmu.Lock()
	o := s.graceOverride
	s.lmu.Unlock()
	if o > 0 {
		return o
	}
	n, err := strconv.Atoi(s.setting(ctx, "llm.background.live_grace_ms"))
	if err != nil || n < 0 {
		n = 4000
	}
	return time.Duration(n) * time.Millisecond
}

// backgroundCap is llm.background.max_tokens; 0 means no cap.
func (s *Service) backgroundCap(ctx context.Context) int {
	s.lmu.Lock()
	o := s.capOverride
	s.lmu.Unlock()
	if o != nil {
		return *o
	}
	n, err := strconv.Atoi(s.setting(ctx, "llm.background.max_tokens"))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// capTokens lowers a background call's max_tokens to the cap (setting none means the cap).
func (s *Service) capTokens(ctx context.Context, req *ChatRequest, label string) {
	if !background(label, req.Priority) {
		return
	}
	if c := s.backgroundCap(ctx); c > 0 && (req.MaxTokens == nil || *req.MaxTokens > c) {
		req.MaxTokens = &c
	}
}

// --- message checks ---

var dataURL = regexp.MustCompile(`^data:([^;]+);base64,(.+)$`)

// checkMessages is normalize_messages' validation: image parts must be data URLs carrying
// base64. It reports whether any image is present.
func checkMessages(msgs []Message) (bool, error) {
	images := false
	for _, m := range msgs {
		if m.Content == nil {
			continue
		}
		for _, p := range m.Content.Parts {
			if p.Type != "image_url" || p.ImageURL == nil {
				continue
			}
			images = true
			u := p.ImageURL.URL
			if !strings.HasPrefix(u, "data:") {
				return true, apiErr(400, "invalid_request_error", "Only data URLs are supported for images. HTTP(S) URLs are not yet supported.")
			}
			sub := dataURL.FindStringSubmatch(strings.TrimSuffix(u, "\n"))
			if sub == nil {
				return true, apiErr(400, "invalid_request_error", "Invalid data URL format. Expected: data:<mime_type>;base64,<data>")
			}
			if _, err := base64.StdEncoding.DecodeString(stripB64(sub[2])); err != nil {
				return true, apiErr(400, "invalid_request_error", "Invalid base64 image data: "+err.Error())
			}
		}
	}
	return images, nil
}

// stripB64 drops what Python's lenient b64decode discards (anything outside the alphabet).
func stripB64(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '+', r == '/', r == '=':
			return r
		}
		return -1
	}, s)
}

// userText is _get_user_text: the last user message's text (its first text part when
// structured), skipping user messages that have none.
func userText(msgs []Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Role != "user" || m.Content == nil {
			continue
		}
		if m.Content.Text != nil {
			return *m.Content.Text
		}
		for _, p := range m.Content.Parts {
			if p.Type == "text" {
				return p.Text
			}
		}
	}
	return ""
}

// injectJSON is inject_json_system_message.
func injectJSON(msgs []Message) []Message {
	hasSystem := false
	for _, m := range msgs {
		if m.Role == "system" {
			hasSystem = true
			break
		}
	}
	if !hasSystem {
		return append([]Message{{Role: "system", Content: TextContent(jsonmode.SystemMessage)}}, msgs...)
	}
	out := make([]Message, len(msgs))
	for i, m := range msgs {
		if m.Role != "system" {
			out[i] = m
			continue
		}
		var parts []string
		switch {
		case m.Content == nil:
			parts = []string{""}
		case m.Content.Text != nil:
			parts = []string{*m.Content.Text}
		default:
			for _, p := range m.Content.Parts {
				if p.Type == "text" {
					parts = append(parts, p.Text)
				}
			}
		}
		out[i] = Message{Role: "system", Content: TextContent(jsonmode.AugmentSystem(parts))}
	}
	return out
}

// --- request shaping ---

const defaultTemperature = 0.7

func (s *Service) payload(ctx context.Context, ep Endpoint, label string, req *ChatRequest, msgs []Message, stream bool) *chatPayload {
	t := defaultTemperature
	if req.Temperature != nil {
		t = *req.Temperature // D8: an explicit 0 is honoured (legacy `or 0.7` made it 0.7)
	}
	p := &chatPayload{Model: ep.Model, Messages: msgs, Temperature: &t, Stream: stream,
		MaxTokens: req.MaxTokens, TopP: req.TopP, Seed: req.Seed}
	if stream {
		p.StreamOptions = &streamOptions{IncludeUsage: true}
	}
	if len(req.Tools) > 0 {
		p.Tools = req.Tools
		if len(req.ToolChoice) > 0 && string(req.ToolChoice) != "null" {
			p.ToolChoice = req.ToolChoice
		}
	}
	p.applyThinking(s.budget(ctx, label, req), req.Effort, ep)
	p.applyLoRA(ep, req.NodeID)
	if rf := req.ResponseFormat; rf != nil && rf.Type == ResponseSchema && ep.Grammar && len(rf.JSONSchema) > 0 {
		p.ResponseFormat = rf
	}
	return p
}

// budget is the effective thinking budget: the request's, else the label default (LD8).
func (s *Service) budget(ctx context.Context, label string, req *ChatRequest) *int {
	if req.ReasoningBudget != nil {
		return req.ReasoningBudget
	}
	return s.labelBudget(ctx, label)
}

func jsonRequested(req *ChatRequest) bool {
	return req.ResponseFormat != nil && req.ResponseFormat.Type == "json_object"
}

// schemaOf decodes response_format.json_schema with Python semantics (key order matters to
// the validator's first error). Absent or undecodable means no schema.
func schemaOf(req *ChatRequest) any {
	if req.ResponseFormat == nil || len(req.ResponseFormat.JSONSchema) == 0 {
		return nil
	}
	v, err := pyjson.Loads(string(req.ResponseFormat.JSONSchema))
	if err != nil {
		return nil
	}
	return v
}

// prepare runs the checks shared by Chat and Stream: label readiness (503), image URLs (400)
// and image capability (400, LD4: no fallback to another label). It returns the messages to
// send: JSON mode's instruction added, folded for a strict chat template.
func (s *Service) prepare(ctx context.Context, req *ChatRequest) (string, Endpoint, []Message, error) {
	label := chatLabel(req.Label)
	ep, err := s.endpoint(ctx, label)
	if err != nil {
		return label, ep, nil, err
	}
	ep.Label = label
	images, err := checkMessages(req.Messages)
	if err != nil {
		return label, ep, nil, err
	}
	if images && !ep.Vision {
		return label, ep, nil, apiErr(400, "invalid_request_error",
			fmt.Sprintf("Model '%s' does not support images. Use a vision-capable model instead.", echoLabel(req.Label)))
	}
	msgs := req.Messages
	if jsonRequested(req) {
		msgs = injectJSON(msgs)
	}
	if ep.FoldSystemMessages {
		msgs = FoldSystemMessages(msgs) // strict chat template (ID12)
	}
	return label, ep, msgs, nil
}

// Chat runs a non-stream completion: JSON mode repair and retry, thinking control, tools and
// date keys (02 §3.1, 04).
func (s *Service) Chat(ctx context.Context, req ChatRequest) (*ChatResponse, error) {
	label, ep, msgs, err := s.prepare(ctx, &req)
	if err != nil {
		return nil, err
	}
	s.capTokens(ctx, &req, label)
	release, err := s.acquire(ctx, label, ep, req.Priority)
	if err != nil {
		return nil, err
	}
	defer release()

	cctx, cancel := context.WithTimeout(ctx, s.requestTimeout(ctx))
	defer cancel()
	p := s.payload(ctx, ep, label, &req, msgs, false)
	c, err := s.complete(cctx, ep, p)
	if err != nil {
		return nil, s.upstreamErr(err)
	}
	if len(req.Tools) == 0 {
		c.Content = jsonmode.PyStrip(c.Content) // the legacy text and vision paths strip
	}
	resp := &ChatResponse{Content: c.Content, ToolCalls: c.ToolCalls, FinishReason: c.FinishReason, Usage: c.Usage}
	if resp.FinishReason == "" {
		resp.FinishReason = "stop"
		if len(resp.ToolCalls) > 0 {
			resp.FinishReason = "tool_calls"
		}
	}
	if req.WantDateKeys {
		resp.DateKeys = dates.Extract(userText(req.Messages)) // [] for no text (04 §8.4)
	}
	if len(c.ToolCalls) > 0 || !jsonRequested(&req) {
		return resp, nil
	}

	// JSON mode (run_chat_completion): repair, validate, one correction retry.
	schema := schemaOf(&req)
	final := c.Content
	repaired, valid := jsonmode.Parse(final)
	schemaErr := ""
	if valid {
		if schema != nil && valueTruthy(schema) {
			v, _ := pyjson.Loads(repaired)
			e, perr := jsonmode.Validate(v, schema)
			switch {
			case perr != nil:
				schemaErr = "invalid JSON: " + pyErrMsg(perr)
			case e != "":
				schemaErr = e
			default:
				final = repaired
			}
		} else {
			final = repaired
		}
	}
	if !valid || schemaErr != "" {
		fixed, ok, err := s.retryJSON(cctx, ep, label, &req, msgs, final, schema)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, apiErr(500, "invalid_response_error",
				strings.TrimSpace("Model returned invalid JSON response. "+schemaErr))
		}
		final = fixed
	}
	resp.Content = final
	return resp, nil
}

func pyErrMsg(err error) string {
	var pe *jsonmode.PyError
	if errors.As(err, &pe) {
		return pe.Msg
	}
	return err.Error()
}

func valueTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case *pyjson.Object:
		return x.Len() > 0
	case []any:
		return len(x) > 0
	case string:
		return x != ""
	case bool:
		return x
	}
	return true
}

// retryJSON is fix_json_with_retry with max_retries=1: a correction turn, a cooler and
// longer generation with the same thinking budget, no tools.
func (s *Service) retryJSON(ctx context.Context, ep Endpoint, label string, req *ChatRequest, msgs []Message, invalid string, schema any) (string, bool, error) {
	turn, err := jsonmode.CorrectionTurn(invalid, schema)
	if err != nil {
		return "", false, apiErr(500, "internal_server_error", "Internal error: "+pyErrMsg(err))
	}
	retry := append(append([]Message{}, msgs...), Message{Role: "user", Content: TextContent(turn)})
	t := defaultTemperature
	if req.Temperature != nil {
		t = *req.Temperature
	}
	orig := 0
	if req.MaxTokens != nil {
		orig = *req.MaxTokens
	}
	mt := jsonmode.RetryMaxTokens(orig, invalid)
	if c := s.backgroundCap(ctx); background(label, req.Priority) && c > 0 && mt > c {
		mt = c
	}
	rt := jsonmode.RetryTemperature(t)
	p := &chatPayload{Model: ep.Model, Messages: retry, Temperature: &rt,
		MaxTokens: &mt, TopP: req.TopP, Seed: req.Seed}
	p.applyThinking(s.budget(ctx, label, req), req.Effort, ep)
	p.applyLoRA(ep, req.NodeID)
	s.log.Warn("llm: JSON invalid, retrying once", "label", label)
	c, err := s.complete(ctx, ep, p)
	if err != nil {
		return "", false, s.upstreamErr(err)
	}
	fixed, valid := jsonmode.Parse(jsonmode.PyStrip(c.Content))
	if !valid {
		return "", false, nil
	}
	if schema != nil && valueTruthy(schema) {
		v, _ := pyjson.Loads(fixed)
		e, perr := jsonmode.Validate(v, schema)
		var pe *jsonmode.PyError
		if perr != nil && errors.As(perr, &pe) && pe.Type == "AttributeError" {
			// Not one of the exceptions the legacy retry caught: it surfaced as a 500.
			return "", false, apiErr(500, "internal_server_error", "Internal error: "+pe.Msg)
		}
		if perr != nil || e != "" {
			return "", false, nil
		}
	}
	return fixed, true, nil
}

// upstreamErr keeps engine statuses (APIError) and wraps transport failures as the legacy
// 500 "Internal error: …".
func (s *Service) upstreamErr(err error) error {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae
	}
	return apiErr(500, "internal_server_error", "Internal error: "+err.Error())
}

// --- streaming ---

// errCancelled marks a stream stopped by Cancel (or superseded by a newer stream with the
// same request id); it ends with {"cancelled": true}.
var errCancelled = errors.New("llm: stream cancelled")

type streamHandle struct {
	cancel context.CancelCauseFunc
}

// Stream starts a streamed completion. Checks that fail before generation (label not ready,
// images) return an error, so the HTTP layer can answer a real status (D8). After that,
// frames arrive on the channel: deltas, then exactly one of done, error or cancelled. The
// channel closes after the last frame, or early when ctx ends (client gone). Thinking, tools,
// the image check and the JSON instruction apply exactly as on Chat (D8); JSON repair can't,
// since the deltas are already out, and date keys are never emitted on a stream (frozen).
func (s *Service) Stream(ctx context.Context, req ChatRequest) (<-chan Frame, error) {
	label, ep, msgs, err := s.prepare(ctx, &req)
	if err != nil {
		return nil, err
	}
	s.capTokens(ctx, &req, label)
	p := s.payload(ctx, ep, label, &req, msgs, true)
	if ep.API == APIAnthropic {
		// Refuse untranslatable history (a tool message without its id) with a real status.
		if _, err := anthropicBody(p); err != nil {
			return nil, err
		}
	}
	rid := req.RequestID
	if rid == "" {
		rid = newHex(32)
	}
	sctx, cancel := context.WithCancelCause(ctx)
	h := &streamHandle{cancel: cancel}
	s.mu.Lock()
	if prior := s.streams[rid]; prior != nil {
		prior.cancel(errCancelled) // supersede: a retry with a stable id wins
	}
	s.streams[rid] = h
	s.mu.Unlock()

	ch := make(chan Frame, 64)
	go func() {
		defer close(ch)
		defer func() {
			s.mu.Lock()
			if s.streams[rid] == h {
				delete(s.streams, rid)
			}
			s.mu.Unlock()
			cancel(nil)
		}()
		send := func(f Frame) bool {
			select {
			case ch <- f:
				return true
			case <-ctx.Done():
				return false
			}
		}
		res, err := s.runStream(sctx, ep, label, req.Priority, p, func(d string) bool {
			select {
			case ch <- Frame{Delta: d}:
				return true
			case <-sctx.Done():
				return false
			}
		})
		switch {
		case errors.Is(context.Cause(sctx), errCancelled):
			send(Frame{Cancelled: true})
		case ctx.Err() != nil:
			// The caller is gone; nobody reads a terminal frame.
		case err != nil:
			send(Frame{Err: streamErrMsg(err)})
		default:
			send(Frame{Done: true, Content: res.Content, Usage: res.Usage, ToolCalls: res.ToolCalls, FinishReason: res.FinishReason})
		}
	}()
	return ch, nil
}

func (s *Service) runStream(ctx context.Context, ep Endpoint, label, priority string, p *chatPayload, onDelta func(string) bool) (streamResult, error) {
	release, err := s.acquire(ctx, label, ep, priority)
	if err != nil {
		return streamResult{}, err
	}
	defer release()
	idle, first := s.streamIdle(ctx)
	if idle <= 0 {
		return s.streamFrom(ctx, ep, p, func(r io.Reader) io.Reader { return r }, onDelta)
	}
	// The watchdog: an engine that goes quiet (before headers, before the first byte, or
	// mid-stream) cancels the request, so the parser returns and release frees the slot
	// instead of holding it until the caller leaves.
	ictx, icancel := context.WithCancelCause(ctx)
	defer icancel(nil)
	w := &idleWatch{idle: idle, quiet: first}
	w.t = time.AfterFunc(first, func() { icancel(errStreamIdle) })
	defer w.t.Stop()
	res, err := s.streamFrom(ictx, ep, p, w.reader, func(d string) bool {
		// A consumer slow to take the delta is not a quiet engine.
		w.t.Stop()
		ok := onDelta(d)
		w.t.Reset(idle)
		return ok
	})
	if err != nil && errors.Is(context.Cause(ictx), errStreamIdle) {
		s.log.Warn("llm stream idle, cancelled", "label", label, "endpoint", ep.BaseURL, "model", ep.Model, "after", w.quiet)
		return res, fmt.Errorf("%w: engine sent nothing for %s", errStreamIdle, w.quiet)
	}
	return res, err
}

// streamFrom posts the streamed request and parses the body, wrapped by wrap.
func (s *Service) streamFrom(ctx context.Context, ep Endpoint, p *chatPayload, wrap func(io.Reader) io.Reader, onDelta func(string) bool) (streamResult, error) {
	if ep.API == APIAnthropic {
		body, err := anthropicBody(p)
		if err != nil {
			return streamResult{}, err
		}
		resp, err := s.post(ctx, ep, "/messages", body)
		if err != nil {
			return streamResult{}, err
		}
		defer resp.Body.Close()
		return parseAnthropicStream(wrap(resp.Body), onDelta, s.log)
	}
	resp, err := s.post(ctx, ep, "/chat/completions", p)
	if err != nil {
		return streamResult{}, err
	}
	defer resp.Body.Close()
	return parseStream(wrap(resp.Body), onDelta)
}

// errStreamIdle marks a stream the watchdog stopped because the engine went quiet.
var errStreamIdle = errors.New("llm: stream idle")

// idleWatch re-arms its timer on every read that brings bytes. quiet is the window that was
// running (the first-byte allowance, then idle), for the error message. Only the parsing
// goroutine touches it; the timer's func only cancels.
type idleWatch struct {
	t           *time.Timer
	idle, quiet time.Duration
}

func (w *idleWatch) reader(r io.Reader) io.Reader { return idleReader{r, w} }

type idleReader struct {
	r io.Reader
	w *idleWatch
}

func (r idleReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if n > 0 {
		r.w.t.Reset(r.w.idle)
		r.w.quiet = r.w.idle
	}
	return n, err
}

func streamErrMsg(err error) string {
	var ae *APIError
	if errors.As(err, &ae) {
		return fmt.Sprintf("HTTP %d: %s", ae.Status, ae.Message)
	}
	return err.Error()
}

// Cancel stops the stream registered under requestID; false when none is active.
func (s *Service) Cancel(requestID string) bool {
	s.mu.Lock()
	h := s.streams[requestID]
	s.mu.Unlock()
	if h == nil {
		return false
	}
	h.cancel(errCancelled)
	return true
}

// --- embeddings ---

// Embeddings is the result of Embed.
type Embeddings struct {
	Vectors [][]float64
	// Model is the embedding model id; stored vectors are tagged with it (LD6).
	Model string
}

// Embed returns one L2-normalised vector per text, in order.
func (s *Service) Embed(ctx context.Context, texts []string) (Embeddings, error) {
	ep, err := s.endpoint(ctx, LabelEmbeddings)
	if err != nil {
		return Embeddings{}, err
	}
	if !ep.Embeddings {
		return Embeddings{}, notLoaded(LabelEmbeddings, &NotReadyError{State: StateNotConfigured, Reason: "no embeddings engine"})
	}
	if ep.API == APIAnthropic {
		// The resolver refuses this too (misconfigured); this guards any other Resolver.
		return Embeddings{}, notLoaded(LabelEmbeddings, &NotReadyError{State: StateFailed,
			Reason: "the Anthropic API has no embeddings endpoint; use a local engine or an OpenAI-compatible remote (remote_api=openai)"})
	}
	if len(texts) == 0 {
		return Embeddings{Vectors: [][]float64{}, Model: ep.Model}, nil
	}
	cctx, cancel := context.WithTimeout(ctx, s.requestTimeout(ctx))
	defer cancel()
	vecs, err := s.embed(cctx, ep, texts)
	if err != nil {
		return Embeddings{}, s.upstreamErr(err)
	}
	return Embeddings{Vectors: vecs, Model: ep.Model}, nil
}
