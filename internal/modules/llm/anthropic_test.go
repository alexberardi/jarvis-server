package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// recorder is a canned upstream: it records each request and answers the next scripted reply.
type recorder struct {
	srv *httptest.Server

	mu      sync.Mutex
	paths   []string
	headers []http.Header
	bodies  []string
	replies []canned
}

type canned struct {
	status int
	ctype  string
	body   string
}

func newRecorder(t *testing.T, replies ...canned) *recorder {
	t.Helper()
	r := &recorder{replies: replies}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.paths = append(r.paths, req.URL.Path)
		r.headers = append(r.headers, req.Header.Clone())
		r.bodies = append(r.bodies, string(b))
		var c canned
		if len(r.replies) > 0 {
			c, r.replies = r.replies[0], r.replies[1:]
		}
		r.mu.Unlock()
		if c.ctype == "" {
			c.ctype = "application/json"
		}
		if c.status == 0 {
			c.status = 200
		}
		w.Header().Set("Content-Type", c.ctype)
		w.WriteHeader(c.status)
		io.WriteString(w, c.body)
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *recorder) last() (string, http.Header, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := len(r.paths) - 1
	return r.paths[n], r.headers[n], r.bodies[n]
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.paths)
}

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// anthropicService resolves the live label (and embeddings) to rec as an Anthropic remote.
func anthropicService(rec *recorder, base, model string) *Service {
	ep := Endpoint{BaseURL: rec.srv.URL + base, APIKey: "sk-ant-test", Model: model, Remote: true, API: APIAnthropic, Vision: true}
	emb := ep
	emb.Embeddings = true
	res := &fakeResolver{eps: map[string]Endpoint{LabelLive: ep, LabelEmbeddings: emb}, err: map[string]error{}}
	return NewService(ServiceConfig{Resolver: res, Log: quietLog()})
}

const messageOK = `{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"Hi."}],"stop_reason":"end_turn","usage":{"input_tokens":5,"output_tokens":2}}`

func ptr[T any](v T) *T { return &v }

func msg(role, text string) Message { return Message{Role: role, Content: TextContent(text)} }

// A one-off request marks only its system prompt: nothing would read an entry written at its
// end. A part's CachePrefix splits its text at the mark, and a retry (an assistant turn in
// the request) marks the end too.
func TestAnthropicCacheMarks(t *testing.T) {
	rec := newRecorder(t, canned{body: messageOK}, canned{body: messageOK})
	s := anthropicService(rec, "", "claude-sonnet-test")
	user := Message{Role: "user", Content: &Content{Parts: []Part{{Type: "text", Text: "task and source. screen now", CachePrefix: 17}}}}
	req := ChatRequest{Messages: []Message{msg("system", "sys"), user}}
	if _, err := s.Chat(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	_, _, body := rec.last()
	want := `"system":[{"type":"text","text":"sys","cache_control":{"type":"ephemeral"}}],"messages":[` +
		`{"role":"user","content":[{"type":"text","text":"task and source. ","cache_control":{"type":"ephemeral"}},` +
		`{"type":"text","text":"screen now"}]}],`
	if !strings.Contains(string(body), want) {
		t.Fatalf("one-off body\n got %s\nwant %s", body, want)
	}
	req.Messages = append(req.Messages, msg("assistant", "bad"), msg("user", "again"))
	if _, err := s.Chat(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	_, _, body = rec.last()
	if want := `{"type":"text","text":"again","cache_control":{"type":"ephemeral"}}]}],`; !strings.Contains(string(body), want) {
		t.Fatalf("retry body\n got %s\nwant %s", body, want)
	}
	if n := strings.Count(string(body), "cache_control"); n != 3 {
		t.Fatalf("retry body has %d marks, want 3: %s", n, body)
	}
}

// The request body golden: system hoisting, a leading assistant turn dropped, the tool round
// trip with parallel results merged into one user message, tools and tool_choice translated,
// no sampling knobs, max_tokens defaulted, thinking disabled.
func TestAnthropicRequestGolden(t *testing.T) {
	rec := newRecorder(t, canned{body: messageOK})
	s := anthropicService(rec, "", "claude-sonnet-test")
	req := ChatRequest{
		Messages: []Message{
			msg("assistant", "Hello! How can I help?"),
			msg("system", "You are Jarvis."),
			{Role: "user", Content: &Content{Parts: []Part{{Type: "text", Text: "weather in"}, {Type: "text", Text: ""}, {Type: "text", Text: " Paris and Rome?"}}}},
			msg("system", "Be brief."),
			{Role: "assistant", Content: TextContent("Checking."), ToolCalls: []ToolCall{
				{ID: "call_a", Type: "function", Function: FunctionCall{Name: "get_weather", Arguments: `{"city": "Paris"}`}},
				{ID: "call_b", Type: "function", Function: FunctionCall{Name: "get_weather", Arguments: `{"city":`}},
				{ID: "call_c", Type: "function", Function: FunctionCall{Name: "now", Arguments: ""}},
			}},
			{Role: "tool", ToolCallID: "call_a", Content: TextContent("sunny")},
			{Role: "tool", ToolCallID: "call_b", Content: TextContent("rain")},
			{Role: "tool", ToolCallID: "call_c", Content: nil},
			msg("user", ""),
			msg("user", "thanks"),
		},
		Temperature: ptr(0.2), TopP: ptr(0.9), Seed: ptr(int64(7)), ReasoningBudget: ptr(-1),
		Tools: []Tool{
			{Type: "function", Function: ToolFunction{Name: "get_weather", Description: "Weather for a city",
				Parameters: json.RawMessage(`{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}`)}},
			{Type: "function", Function: ToolFunction{Name: "now"}},
		},
		ToolChoice: json.RawMessage(`"required"`),
	}
	if _, err := s.Chat(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	_, _, body := rec.last()
	want := `{"model":"claude-sonnet-test","system":[{"type":"text","text":"You are Jarvis.","cache_control":{"type":"ephemeral"}},{"type":"text","text":"Be brief."}],"messages":[` +
		`{"role":"user","content":[{"type":"text","text":"weather in"},{"type":"text","text":" Paris and Rome?"}]},` +
		`{"role":"assistant","content":[{"type":"text","text":"Checking."},` +
		`{"type":"tool_use","id":"call_a","name":"get_weather","input":{"city":"Paris"}},` +
		`{"type":"tool_use","id":"call_b","name":"get_weather","input":{}},` +
		`{"type":"tool_use","id":"call_c","name":"now","input":{}}]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_a","content":"sunny"},` +
		`{"type":"tool_result","tool_use_id":"call_b","content":"rain"},` +
		`{"type":"tool_result","tool_use_id":"call_c","content":""},` +
		`{"type":"text","text":"thanks","cache_control":{"type":"ephemeral"}}]}],` +
		`"max_tokens":4096,"stream":false,"thinking":{"type":"disabled"},` +
		`"tools":[{"name":"get_weather","description":"Weather for a city","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}},` +
		`{"name":"now","input_schema":{"type":"object","properties":{}}}],` +
		`"tool_choice":{"type":"any"}}`
	if body != want {
		t.Fatalf("body\n got %s\nwant %s", body, want)
	}
}

func TestAnthropicMaxTokensAndThinking(t *testing.T) {
	for _, tc := range []struct {
		model    string
		max      *int
		thinking bool
		wantMax  float64
	}{
		{"claude-sonnet-test", ptr(300), true, 300},
		{"claude-sonnet-test", ptr(0), true, 4096},
		{"claude-fable-test", nil, false, 4096},
		{"Claude-Mythos-Test", nil, false, 4096},
	} {
		rec := newRecorder(t, canned{body: messageOK})
		s := anthropicService(rec, "", tc.model)
		if _, err := s.Chat(context.Background(), ChatRequest{Messages: []Message{msg("user", "hi")}, MaxTokens: tc.max}); err != nil {
			t.Fatal(err)
		}
		_, _, raw := rec.last()
		var b map[string]any
		json.Unmarshal([]byte(raw), &b)
		_, has := b["thinking"]
		if has != tc.thinking || b["max_tokens"] != tc.wantMax {
			t.Errorf("%s: thinking sent %v, max_tokens %v in %s", tc.model, has, b["max_tokens"], raw)
		}
		for _, k := range []string{"temperature", "top_p", "seed", "chat_template_kwargs", "reasoning_budget", "stream_options"} {
			if _, ok := b[k]; ok {
				t.Errorf("%s: %s sent", tc.model, k)
			}
		}
	}
}

func TestAnthropicHeadersAndPath(t *testing.T) {
	for _, base := range []string{"", "/", "/v1", "/v1/"} {
		rec := newRecorder(t, canned{body: messageOK})
		s := anthropicService(rec, base, "claude-sonnet-test")
		if _, err := s.Chat(context.Background(), ChatRequest{Messages: []Message{msg("user", "hi")}}); err != nil {
			t.Fatal(err)
		}
		path, h, _ := rec.last()
		if path != "/v1/messages" || h.Get("x-api-key") != "sk-ant-test" || h.Get("anthropic-version") != "2023-06-01" ||
			h.Get("Authorization") != "" || h.Get("Content-Type") != "application/json" {
			t.Errorf("base %q: path %s headers %v", base, path, h)
		}
	}
}

func TestAnthropicImages(t *testing.T) {
	rec := newRecorder(t, canned{body: messageOK})
	s := anthropicService(rec, "", "claude-sonnet-test")
	_, err := s.Chat(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: &Content{Parts: []Part{
		{Type: "text", Text: "what is this?"},
		{Type: "image_url", ImageURL: &ImageURL{URL: "data:image/png;base64,iVBORw0KGgo="}},
	}}}}})
	if err != nil {
		t.Fatal(err)
	}
	_, _, body := rec.last()
	if !strings.Contains(body, `{"type":"text","text":"what is this?"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}`) {
		t.Fatalf("image not translated: %s", body)
	}
}

func TestAnthropicToolChoice(t *testing.T) {
	for in, want := range map[string]string{
		`"auto"`:     `{"type":"auto"}`,
		`"none"`:     `{"type":"none"}`,
		`"required"`: `{"type":"any"}`,
		`"bogus"`:    `{"type":"auto"}`,
		`{"type":"function","function":{"name":"get_weather"}}`: `{"type":"tool","name":"get_weather"}`,
		`{"type":"function"}`:        `{"type":"any"}`,
		`{"type":"tool"}`:            `{"type":"any"}`,
		`{"type":"tool","name":"x"}`: `{"type":"tool","name":"x"}`,
		`{"type":"any"}`:             `{"type":"any"}`,
		`{"type":"unknown"}`:         `{"type":"auto"}`,
		`null`:                       ``,
		``:                           ``,
	} {
		if got := string(anthropicToolChoice(json.RawMessage(in))); got != want {
			t.Errorf("%s: got %s want %s", in, got, want)
		}
	}
}

func TestAnthropicToolAlreadyAnthropicShaped(t *testing.T) {
	var tools []Tool
	if err := json.Unmarshal([]byte(`[{"name":"x","description":"d","input_schema":{"type":"object"}},{"type":"function","function":{"name":"y","parameters":"bad"}},{"type":"function","function":{}}]`), &tools); err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(anthropicTools(tools))
	want := `[{"name":"x","description":"d","input_schema":{"type":"object"}},{"name":"y","input_schema":{"type":"object","properties":{}}}]`
	if string(got) != want {
		t.Fatalf("got %s", got)
	}
}

// cc builds its tools as raw OpenAI JSON with Function unset (warmup.go); they were all
// dropped, so Claude saw no tools and wrote its calls out as text.
func TestAnthropicToolFromRawOnly(t *testing.T) {
	tools := []Tool{{Raw: json.RawMessage(`{"type":"function","function":{"name":"todo_list","description":"d","parameters":{"type":"object"}}}`), Type: "function"}}
	got, _ := json.Marshal(anthropicTools(tools))
	if want := `[{"name":"todo_list","description":"d","input_schema":{"type":"object"}}]`; string(got) != want {
		t.Fatalf("got %s", got)
	}
}

func TestAnthropicToolMessageNeedsID(t *testing.T) {
	rec := newRecorder(t)
	s := anthropicService(rec, "", "claude-sonnet-test")
	req := ChatRequest{Messages: []Message{msg("user", "hi"), {Role: "tool", Content: TextContent("x")}}}
	_, err := s.Chat(context.Background(), req)
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 400 || !strings.Contains(ae.Message, "tool_call_id") {
		t.Fatalf("chat: %v", err)
	}
	if _, err := s.Stream(context.Background(), req); !errors.As(err, &ae) || ae.Status != 400 {
		t.Fatalf("stream: %v", err)
	}
	if _, err := s.Chat(context.Background(), ChatRequest{Messages: []Message{msg("system", "only")}}); !errors.As(err, &ae) || ae.Status != 400 {
		t.Fatalf("system only: %v", err)
	}
	if rec.count() != 0 {
		t.Fatalf("sent %d requests", rec.count())
	}
}

func TestAnthropicNonStream(t *testing.T) {
	rec := newRecorder(t, canned{body: `{"type":"message","content":[` +
		`{"type":"thinking","thinking":"hmm","signature":"sig"},` +
		`{"type":"text","text":"Let me check "},` +
		`{"type":"tool_use","id":"toolu_1","name":"get_weather","input":{"city": "Paris"}},` +
		`{"type":"text","text":"both."},` +
		`{"type":"tool_use","id":"toolu_2","name":"now","input":{}}],` +
		`"stop_reason":"tool_use","usage":{"input_tokens":10,"cache_read_input_tokens":100,"cache_creation_input_tokens":20,"output_tokens":7}}`})
	s := anthropicService(rec, "", "claude-sonnet-test")
	resp, err := s.Chat(context.Background(), ChatRequest{Messages: []Message{msg("user", "hi")},
		Tools: []Tool{{Function: ToolFunction{Name: "get_weather"}}, {Function: ToolFunction{Name: "now"}}}})
	if err != nil {
		t.Fatal(err)
	}
	want := []ToolCall{
		{ID: "toolu_1", Type: "function", Function: FunctionCall{Name: "get_weather", Arguments: `{"city":"Paris"}`}},
		{ID: "toolu_2", Type: "function", Function: FunctionCall{Name: "now", Arguments: `{}`}},
	}
	if resp.Content != "Let me check both." || resp.FinishReason != "tool_calls" || !reflect.DeepEqual(resp.ToolCalls, want) {
		t.Fatalf("%+v", resp)
	}
	if resp.Usage != (Usage{PromptTokens: 130, CompletionTokens: 7, TotalTokens: 137}) {
		t.Fatalf("usage %+v", resp.Usage)
	}
}

func TestAnthropicFinishReason(t *testing.T) {
	for in, want := range map[string]string{"tool_use": "tool_calls", "max_tokens": "length",
		"model_context_window_exceeded": "length", "refusal": "content_filter", "end_turn": "stop",
		"stop_sequence": "stop", "pause_turn": "stop", "": "stop"} {
		if got := finishReason(in); got != want {
			t.Errorf("%q: %s", in, got)
		}
	}
}

func TestAnthropicErrorBody(t *testing.T) {
	rec := newRecorder(t, canned{status: 400,
		body: `{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: Field required"},"request_id":"req_1"}`})
	s := anthropicService(rec, "", "claude-sonnet-test")
	_, err := s.Chat(context.Background(), ChatRequest{Messages: []Message{msg("user", "hi")}})
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 400 || ae.Message != "invalid_request_error: max_tokens: Field required" {
		t.Fatalf("%v", err)
	}
	if got := anthropicErrorMessage([]byte("upstream timeout")); got != "upstream timeout" {
		t.Fatalf("non-JSON body: %q", got)
	}
}

// sse renders events as the Messages API streams them: an event line and a data line each.
func sse(events ...string) string {
	var sb strings.Builder
	for _, e := range events {
		var typ struct {
			Type string `json:"type"`
		}
		json.Unmarshal([]byte(e), &typ)
		sb.WriteString("event: " + typ.Type + "\ndata: " + e + "\n\n")
	}
	return sb.String()
}

// Interleaved text and two tool calls whose input arrives in fragments; a thinking block and
// pings in between; message_delta repeats input_tokens without the cache counters.
var interleavedStream = sse(
	`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[],"usage":{"input_tokens":12,"cache_read_input_tokens":200,"cache_creation_input_tokens":30,"output_tokens":1}}}`,
	`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
	`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"secret plan"}}`,
	`{"type":"content_block_stop","index":0}`,
	`{"type":"ping"}`,
	`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
	`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Checking "}}`,
	`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"both."}}`,
	`{"type":"content_block_stop","index":1}`,
	`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_a","name":"get_weather","input":{}}}`,
	`{"type":"content_block_start","index":3,"content_block":{"type":"tool_use","id":"toolu_b","name":"get_weather","input":{}}}`,
	`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":""}}`,
	`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"ci"}}`,
	`{"type":"content_block_delta","index":3,"delta":{"type":"input_json_delta","partial_json":"{\"city\": \"Ro"}}`,
	`{"type":"ping"}`,
	`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"ty\": \"Paris\"}"}}`,
	`{"type":"content_block_delta","index":3,"delta":{"type":"input_json_delta","partial_json":"me\"}"}}`,
	`{"type":"content_block_stop","index":2}`,
	`{"type":"content_block_stop","index":3}`,
	`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"input_tokens":12,"output_tokens":41}}`,
	`{"type":"message_stop"}`,
)

func TestAnthropicStreamInterleaved(t *testing.T) {
	var deltas []string
	res, err := parseAnthropicStream(strings.NewReader(interleavedStream), func(d string) bool {
		deltas = append(deltas, d)
		return true
	}, quietLog())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(deltas, "|") != "Checking |both." || res.Content != "Checking both." || res.FinishReason != "tool_calls" {
		t.Fatalf("deltas %q, %+v", deltas, res)
	}
	if len(res.ToolCalls) != 2 {
		t.Fatalf("tool calls %+v", res.ToolCalls)
	}
	for i, want := range []struct{ id, args string }{{"toolu_a", `{"city":"Paris"}`}, {"toolu_b", `{"city":"Rome"}`}} {
		tc := res.ToolCalls[i]
		if *tc.ID != want.id || *tc.Name != "get_weather" || tc.Type != "function" || tc.Arguments != want.args {
			t.Errorf("call %d: %s %s %q", i, *tc.ID, *tc.Name, tc.Arguments)
		}
	}
	// The cache counters from message_start survive a message_delta that repeats only
	// input_tokens (#75 replaced the prompt count with the uncached 12).
	if res.Usage != (Usage{PromptTokens: 242, CompletionTokens: 41, TotalTokens: 283}) {
		t.Fatalf("usage %+v", res.Usage)
	}
}

func TestAnthropicStreamUsageCumulativeDelta(t *testing.T) {
	stream := sse(
		`{"type":"message_start","message":{"usage":{"input_tokens":0,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"Hi"}}`,
		`{"type":"message_delta","delta":{"stop_reason":"max_tokens"},"usage":{"input_tokens":15,"cache_read_input_tokens":50,"cache_creation_input_tokens":5,"output_tokens":9}}`,
		`{"type":"message_stop"}`,
	)
	var deltas []string
	res, err := parseAnthropicStream(strings.NewReader(stream), func(d string) bool { deltas = append(deltas, d); return true }, quietLog())
	if err != nil {
		t.Fatal(err)
	}
	if res.Usage != (Usage{PromptTokens: 70, CompletionTokens: 9, TotalTokens: 79}) || res.FinishReason != "length" ||
		res.Content != "Hi" || len(deltas) != 1 || res.ToolCalls != nil {
		t.Fatalf("%+v %q", res, deltas)
	}
}

func TestAnthropicStreamErrors(t *testing.T) {
	midError := sse(
		`{"type":"message_start","message":{"usage":{"input_tokens":3}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hel"}}`,
		`{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`,
	)
	if _, err := parseAnthropicStream(strings.NewReader(midError), func(string) bool { return true }, quietLog()); err == nil ||
		err.Error() != "Anthropic stream error (overloaded_error): Overloaded" {
		t.Fatalf("error event: %v", err)
	}
	cut := sse(
		`{"type":"message_start","message":{"usage":{"input_tokens":3}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hel"}}`,
	)
	if _, err := parseAnthropicStream(strings.NewReader(cut), func(string) bool { return true }, quietLog()); !errors.Is(err, errNoMessageStop) {
		t.Fatalf("cut stream: %v", err)
	}
	if _, err := parseAnthropicStream(strings.NewReader(interleavedStream), func(string) bool { return false }, quietLog()); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped reader: %v", err)
	}
}

// collect drains a stream's frames, with a hang guard.
func collect(t *testing.T, ch <-chan Frame) []Frame {
	t.Helper()
	var out []Frame
	guard := time.After(30 * time.Second)
	for {
		select {
		case f, ok := <-ch:
			if !ok {
				return out
			}
			out = append(out, f)
		case <-guard:
			t.Fatal("stream hung")
		}
	}
}

func TestAnthropicServiceStream(t *testing.T) {
	rec := newRecorder(t,
		canned{ctype: "text/event-stream", body: interleavedStream},
		canned{ctype: "text/event-stream", body: sse(
			`{"type":"message_start","message":{"usage":{"input_tokens":3}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hel"}}`,
			`{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`)},
	)
	s := anthropicService(rec, "/v1", "claude-sonnet-test")
	ch, err := s.Stream(context.Background(), ChatRequest{Messages: []Message{msg("user", "hi")}, Temperature: ptr(0.3)})
	if err != nil {
		t.Fatal(err)
	}
	frames := collect(t, ch)
	last := frames[len(frames)-1]
	if len(frames) != 3 || frames[0].Delta != "Checking " || !last.Done || last.Content != "Checking both." ||
		len(last.ToolCalls) != 2 || last.FinishReason != "tool_calls" || last.Usage.PromptTokens != 242 {
		t.Fatalf("frames %+v", frames)
	}
	path, h, body := rec.last()
	var b map[string]any
	json.Unmarshal([]byte(body), &b)
	if path != "/v1/messages" || h.Get("x-api-key") != "sk-ant-test" || b["stream"] != true || b["temperature"] != nil {
		t.Fatalf("%s %v %s", path, h, body)
	}

	ch, err = s.Stream(context.Background(), ChatRequest{Messages: []Message{msg("user", "hi")}})
	if err != nil {
		t.Fatal(err)
	}
	frames = collect(t, ch)
	last = frames[len(frames)-1]
	if len(frames) != 2 || frames[0].Delta != "Hel" || last.Done || last.Err != "Anthropic stream error (overloaded_error): Overloaded" {
		t.Fatalf("error frames %+v", frames)
	}
}

func TestAnthropicEmbeddingsRejected(t *testing.T) {
	rec := newRecorder(t)
	s := anthropicService(rec, "", "claude-sonnet-test")
	_, err := s.Embed(context.Background(), []string{"hello"})
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusServiceUnavailable || !strings.Contains(ae.Message, "Anthropic API has no embeddings") {
		t.Fatalf("%v", err)
	}
	if rec.count() != 0 {
		t.Fatal("embeddings request sent to Anthropic")
	}
}

// The OpenAI path is untouched: same body, bearer auth, no Anthropic headers.
func TestOpenAIPathUnchanged(t *testing.T) {
	rec := newRecorder(t, canned{body: `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`})
	ep := Endpoint{BaseURL: rec.srv.URL, APIKey: "sk-openai", Model: "gpt-test", Remote: true}
	s := NewService(ServiceConfig{Resolver: &fakeResolver{eps: map[string]Endpoint{LabelLive: ep}, err: map[string]error{}}, Log: quietLog()})
	_, err := s.Chat(context.Background(), ChatRequest{
		Messages:    []Message{msg("system", "sys"), msg("user", "hi")},
		Temperature: ptr(0.2), MaxTokens: ptr(50), ReasoningBudget: ptr(0),
		Tools:      []Tool{{Type: "function", Function: ToolFunction{Name: "now"}}},
		ToolChoice: json.RawMessage(`"auto"`),
	})
	if err != nil {
		t.Fatal(err)
	}
	path, h, body := rec.last()
	want := `{"model":"gpt-test","messages":[{"role":"system","content":"sys"},{"role":"user","content":"hi"}],` +
		`"temperature":0.2,"stream":false,"max_completion_tokens":50,"tools":[{"type":"function","function":{"name":"now"}}],` +
		`"tool_choice":"auto"}` // no max_tokens or llama-server thinking fields: OpenAI refuses them
	if path != "/v1/chat/completions" || body != want {
		t.Fatalf("%s\n got %s\nwant %s", path, body, want)
	}
	if h.Get("Authorization") != "Bearer sk-openai" || h.Get("x-api-key") != "" || h.Get("anthropic-version") != "" {
		t.Fatalf("headers %v", h)
	}
}

// How thinking is turned off per model: Sonnet 5.5 rejects {"type":"disabled"} with a 400 and
// takes {"type":"between_tools"} instead; always-thinking models get no key; the rest disabled.
func TestAnthropicThinkingOffPerModel(t *testing.T) {
	for model, want := range map[string]string{
		"claude-sonnet-test": "disabled",
		"claude-haiku-5-5":   "disabled",
		"claude-sonnet-5":    "disabled",
		"claude-sonnet-5-5":  "between_tools",
		"Claude-Sonnet-5-5":  "between_tools",
		"claude-fable-5-2":   "",
		"claude-mythos-5-2":  "",
		"claude-opus-5-5":    "",
	} {
		rec := newRecorder(t, canned{body: messageOK})
		s := anthropicService(rec, "", model)
		if _, err := s.Chat(context.Background(), ChatRequest{Messages: []Message{msg("user", "hi")}}); err != nil {
			t.Fatal(err)
		}
		_, _, raw := rec.last()
		var b struct {
			Thinking *struct {
				Type string `json:"type"`
			} `json:"thinking"`
		}
		if err := json.Unmarshal([]byte(raw), &b); err != nil {
			t.Fatal(err)
		}
		got := ""
		if b.Thinking != nil {
			got = b.Thinking.Type
		}
		if got != want {
			t.Errorf("%s: thinking %q, want %q (%s)", model, got, want, raw)
		}
	}
}

// A request's Effort goes as output_config.effort only with thinking off (budget 0), and only to
// the models that take one (dated and Bedrock-style ids too); Haiku 4.5 answers 400 to the key.
// No Effort (computer rounds, errand steps) leaves the model's default.
func TestAnthropicEffortPerModelAndBudget(t *testing.T) {
	off, on, capped := 0, -1, 1024
	for _, tc := range []struct {
		model, effort string
		budget        *int
		want          string
	}{
		{"claude-sonnet-5-5", "low", &off, "low"},
		{"claude-opus-5-5", "low", &off, "low"},
		{"claude-haiku-5-5", "low", &off, "low"},
		{"claude-fable-5-2", "low", &off, "low"},
		{"claude-sonnet-4-6", "low", &off, "low"},
		{"claude-opus-4-5-20251101", "low", &off, "low"},
		{"anthropic.claude-sonnet-5-5", "low", &off, "low"},
		{"us.anthropic.claude-opus-5-5", "low", &off, "low"},
		{"claude-haiku-4-5", "low", &off, ""},
		{"claude-sonnet-test", "low", &off, ""},
		{"claude-sonnet-5-5", "", &off, ""},
		{"claude-sonnet-5-5", "low", &on, ""},
		{"claude-sonnet-5-5", "low", &capped, ""},
	} {
		rec := newRecorder(t, canned{body: messageOK})
		s := anthropicService(rec, "", tc.model)
		req := ChatRequest{Messages: []Message{msg("user", "hi")}, ReasoningBudget: tc.budget, Effort: tc.effort}
		if _, err := s.Chat(context.Background(), req); err != nil {
			t.Fatal(err)
		}
		_, _, raw := rec.last()
		var b struct {
			OutputConfig *struct {
				Effort string `json:"effort"`
			} `json:"output_config"`
			ReasoningEffort *string `json:"reasoning_effort"`
		}
		if err := json.Unmarshal([]byte(raw), &b); err != nil {
			t.Fatal(err)
		}
		got := ""
		if b.OutputConfig != nil {
			got = b.OutputConfig.Effort
		}
		if got != tc.want || b.ReasoningEffort != nil {
			t.Errorf("%s effort %q budget %d: sent %q, want %q (%s)", tc.model, tc.effort, *tc.budget, got, tc.want, raw)
		}
	}
}

// Sonnet 5.5, Opus 5.5 and Fable/Mythos 5.1+ reject a forced tool_choice (any, or a named tool)
// with a 400: a forced choice goes to them as auto, and stays forced for every other model.
func TestAnthropicForcedToolChoicePerModel(t *testing.T) {
	tools := []Tool{{Type: "function", Function: ToolFunction{Name: "now"}}}
	for _, tc := range []struct{ model, choice, want string }{
		{"claude-sonnet-test", `"required"`, `{"type":"any"}`},
		{"claude-haiku-5-5", `"required"`, `{"type":"any"}`},
		{"claude-sonnet-5-5", `"required"`, `{"type":"auto"}`},
		{"claude-sonnet-5-5", `{"type":"function","function":{"name":"now"}}`, `{"type":"auto"}`},
		{"claude-sonnet-5-5", `"none"`, `{"type":"none"}`},
		{"claude-opus-5-5", `"required"`, `{"type":"auto"}`},
		{"claude-fable-5-2", `"required"`, `{"type":"auto"}`},
		{"claude-mythos-5-1", `"required"`, `{"type":"auto"}`},
		{"claude-fable-5", `"required"`, `{"type":"any"}`},
	} {
		rec := newRecorder(t, canned{body: messageOK})
		s := anthropicService(rec, "", tc.model)
		if _, err := s.Chat(context.Background(), ChatRequest{Messages: []Message{msg("user", "hi")},
			Tools: tools, ToolChoice: json.RawMessage(tc.choice)}); err != nil {
			t.Fatal(err)
		}
		_, _, raw := rec.last()
		var b struct {
			ToolChoice json.RawMessage `json:"tool_choice"`
		}
		if err := json.Unmarshal([]byte(raw), &b); err != nil {
			t.Fatal(err)
		}
		if string(b.ToolChoice) != tc.want {
			t.Errorf("%s %s: tool_choice %s, want %s", tc.model, tc.choice, b.ToolChoice, tc.want)
		}
	}
}
