package brainpresets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/llm/engine"
)

// CheckTimeout bounds one "Key works" check, every request it makes included.
const CheckTimeout = 10 * time.Second

// CheckRequest is what a card sends: a cloud card's id and key, or Other's address (and a key
// if that server wants one).
type CheckRequest struct {
	Provider string `json:"provider"`
	Key      string `json:"key"`
	URL      string `json:"url"`
}

// Model is one model the key can use; Context is 0 when neither the provider nor Prices knows.
type Model struct {
	ID      string `json:"id"`
	Context int    `json:"context,omitempty"`
}

// Result is the check's answer. When OK, URL and API are what remote_url and remote_api get,
// Models the chat models the key lists (newest first), and Model and BackgroundModel the ones
// chosen (any listed model can be picked instead). When not, Reason says why in plain words.
type Result struct {
	OK              bool    `json:"ok"`
	Reason          string  `json:"reason,omitempty"`
	URL             string  `json:"url,omitempty"`
	API             string  `json:"api,omitempty"`
	Server          string  `json:"server,omitempty"` // Other only: "ollama" or "openai" (OpenAI-compatible)
	Models          []Model `json:"models"`
	Model           string  `json:"model,omitempty"`
	BackgroundModel string  `json:"background_model,omitempty"`
}

// ErrBadRequest is a request the check can't run: an unknown card, a missing key or address.
var ErrBadRequest = errors.New("bad check request")

// listURL is where each cloud provider lists the models a key can use; tests point it at a fake.
var listURL = map[string]string{
	Claude:  "https://api.anthropic.com/v1/models?limit=1000",
	ChatGPT: "https://api.openai.com/v1/models",
	// Gemini's own API, not its OpenAI layer: it reports each model's inputTokenLimit.
	Gemini: "https://generativelanguage.googleapis.com/v1beta/models?pageSize=1000",
}

// maxBody bounds a provider's answer.
const maxBody = 8 << 20

// Check lists the models the key (or the address, for Other) can use. A provider's refusal is a
// Result with OK false; only a request the check can't run is an error (ErrBadRequest). The key
// is sent to the provider and nowhere else: it is never logged or echoed back.
func Check(ctx context.Context, c *http.Client, req CheckRequest) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, CheckTimeout)
	defer cancel()
	key := strings.TrimSpace(req.Key)
	if req.Provider == Other {
		base, err := otherBase(req.URL)
		if err != nil {
			return Result{}, err
		}
		return checkOther(ctx, c, base, key), nil
	}
	p, ok := Find(req.Provider)
	if !ok {
		return Result{}, fmt.Errorf("%w: unknown provider %q", ErrBadRequest, req.Provider)
	}
	if key == "" {
		return Result{}, fmt.Errorf("%w: no key", ErrBadRequest)
	}
	return checkCloud(ctx, c, p, key), nil
}

func checkCloud(ctx context.Context, c *http.Client, p Preset, key string) Result {
	h := http.Header{}
	switch p.ID {
	case Claude:
		h.Set("x-api-key", key)
		h.Set("anthropic-version", "2023-06-01") // llm's anthropicVersion
	case Gemini:
		h.Set("x-goog-api-key", key)
	default:
		h.Set("Authorization", "Bearer "+key)
	}
	var body struct {
		Data []struct {
			ID             string `json:"id"`
			MaxInputTokens int    `json:"max_input_tokens"`
		} `json:"data"`
		Models []struct {
			Name             string   `json:"name"`
			InputTokenLimit  int      `json:"inputTokenLimit"`
			GenerationMethod []string `json:"supportedGenerationMethods"`
		} `json:"models"`
	}
	status, err := do(ctx, c, http.MethodGet, listURL[p.ID], h, nil, &body)
	if p.ID == Gemini && status == http.StatusBadRequest {
		status = http.StatusUnauthorized // Gemini answers a bad key with 400 API_KEY_INVALID
	}
	if r, failed := refused(ctx, p.Name, status, err); failed {
		return r
	}
	var models []Model
	add := func(id string, context int) {
		if !chatModel(id) {
			return
		}
		if context == 0 {
			context = Prices[id].Context
		}
		if context == 0 {
			context = p.Context
		}
		models = append(models, Model{ID: id, Context: context})
	}
	for _, m := range body.Data {
		add(m.ID, m.MaxInputTokens)
	}
	for _, m := range body.Models {
		if slices.Contains(m.GenerationMethod, "generateContent") {
			add(strings.TrimPrefix(m.Name, "models/"), m.InputTokenLimit)
		}
	}
	if len(models) == 0 {
		return Result{Reason: p.Name + " accepted the key but offers it no models to chat with.", Models: []Model{}}
	}
	sortNewestFirst(models)
	r := Result{OK: true, URL: p.URL, API: p.API, Models: models}
	r.Model = choose(models, p)
	r.BackgroundModel = r.Model
	if listed(models, p.BackgroundModel) {
		r.BackgroundModel = p.BackgroundModel
	}
	return r
}

// choose picks the preset's model if listed, else the newest of its mid-tier family, else the
// newest listed model.
func choose(models []Model, p Preset) string {
	if listed(models, p.Model) {
		return p.Model
	}
	for _, m := range models {
		if p.midTier != nil && p.midTier.MatchString(m.ID) {
			return m.ID
		}
	}
	return models[0].ID
}

func listed(models []Model, id string) bool {
	return slices.ContainsFunc(models, func(m Model) bool { return m.ID == id })
}

// sortNewestFirst orders by id, highest first: providers number their versions so that a
// newer one sorts higher (claude-sonnet-5-6 > 5-5, gpt-6.2-sol > gpt-6-sol).
func sortNewestFirst(models []Model) {
	slices.SortFunc(models, func(a, b Model) int { return strings.Compare(b.ID, a.ID) })
}

// notChat are the words of model ids that don't chat (speech, pictures, embeddings and the like).
var notChat = []string{"embed", "tts", "whisper", "dall-e", "image", "imagen", "audio", "realtime", "transcribe",
	"moderation", "search", "babbage", "davinci", "sora", "veo", "computer-use", "aqa"}

func chatModel(id string) bool {
	id = strings.ToLower(id)
	if id == "" {
		return false
	}
	for _, w := range notChat {
		if strings.Contains(id, w) {
			return false
		}
	}
	return true
}

// otherBase is Other's address as a base URL: http:// when no scheme is given (a computer on
// the home network), with no trailing slash.
func otherBase(raw string) (string, error) {
	s := strings.TrimRight(strings.TrimSpace(raw), "/")
	if s == "" {
		return "", fmt.Errorf("%w: no address", ErrBadRequest)
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("%w: %q is not an address", ErrBadRequest, raw)
	}
	return engine.NormalizeBaseURL(s), nil
}

// otherName is Other's name in a reason.
const otherName = "That computer"

// checkOther detects Ollama (its /api/tags, then /api/show for each model's context size) or
// else an OpenAI-compatible server (/models, then /v1/models), and lists its models.
func checkOther(ctx context.Context, c *http.Client, base, key string) Result {
	const name = otherName
	h := http.Header{}
	if key != "" {
		h.Set("Authorization", "Bearer "+key)
	}
	root := strings.TrimSuffix(base, "/v1")
	var tags struct {
		Models *[]struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	status, err := do(ctx, c, http.MethodGet, root+"/api/tags", h, nil, &tags)
	if err != nil && status == 0 {
		r, _ := refused(ctx, name, 0, err)
		return r
	}
	if err == nil && status == http.StatusOK && tags.Models != nil {
		models := []Model{}
		for _, t := range *tags.Models {
			models = append(models, Model{ID: t.Name, Context: ollamaContext(ctx, c, root, h, t.Name)})
		}
		return otherResult(root+"/v1", "ollama", models)
	}
	var list struct {
		Data []struct {
			ID            string `json:"id"`
			ContextLength int    `json:"context_length"`
			MaxModelLen   int    `json:"max_model_len"`
		} `json:"data"`
	}
	bases := []string{base}
	if !strings.HasSuffix(base, "/v1") {
		bases = append(bases, base+"/v1")
	}
	for _, b := range bases {
		status, err = do(ctx, c, http.MethodGet, b+"/models", h, nil, &list)
		if status == http.StatusNotFound {
			continue
		}
		if r, failed := refused(ctx, name, status, err); failed {
			return r
		}
		models := []Model{}
		for _, m := range list.Data {
			models = append(models, Model{ID: m.ID, Context: max(m.ContextLength, m.MaxModelLen)})
		}
		return otherResult(b, engine.APIOpenAI, models)
	}
	return Result{Reason: "No Ollama or OpenAI-compatible server answered at that address. Check the address and the port.",
		Models: []Model{}}
}

func otherResult(base, server string, models []Model) Result {
	if len(models) == 0 {
		return Result{Reason: "That computer answered but has no models yet. Add one there, then try again.", Models: models}
	}
	return Result{OK: true, URL: base, API: engine.APIOpenAI, Server: server, Models: models,
		Model: models[0].ID, BackgroundModel: models[0].ID}
}

// ollamaContext is the model's context size from Ollama's /api/show ("<arch>.context_length"),
// 0 when it doesn't say.
func ollamaContext(ctx context.Context, c *http.Client, root string, h http.Header, model string) int {
	var show struct {
		ModelInfo map[string]any `json:"model_info"`
	}
	req, _ := json.Marshal(map[string]string{"model": model})
	if status, err := do(ctx, c, http.MethodPost, root+"/api/show", h, req, &show); err != nil || status != http.StatusOK {
		return 0
	}
	for k, v := range show.ModelInfo {
		if n, ok := v.(float64); ok && strings.HasSuffix(k, ".context_length") {
			return int(n)
		}
	}
	return 0
}

// refused turns a failed listing into a Result in plain words; failed is false when the
// listing succeeded.
func refused(ctx context.Context, name string, status int, err error) (r Result, failed bool) {
	r.Models = []Model{}
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		r.Reason = name + " didn't accept that key. Check you copied all of it."
	case status == http.StatusPaymentRequired || status == http.StatusTooManyRequests:
		r.Reason = name + " knows the key but is refusing requests for now: the account may be out of credit, or busy. Check the account's billing page."
	case status >= 300:
		r.Reason = name + " had a problem answering. Try again in a minute."
	case err != nil && ctx.Err() != nil:
		r.Reason = name + " didn't answer in time. Check this computer is online and try again."
	case err != nil && status == 0:
		r.Reason = "Couldn't reach " + name + ". Check this computer is online."
		if name == otherName {
			r.Reason = "Couldn't reach that computer. Check it is switched on, and the address and the port."
		}
	case err != nil:
		r.Reason = name + " answered with something Jarvis doesn't understand."
	default:
		return Result{}, false
	}
	return r, true
}

// do sends one request and decodes a 2xx JSON answer into out. status is 0 when no answer came.
func do(ctx context.Context, c *http.Client, method, u string, h http.Header, body []byte, out any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header = h.Clone()
	req.Header.Set("User-Agent", "jarvisd-llm")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
		return resp.StatusCode, nil
	}
	return resp.StatusCode, json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(out)
}
