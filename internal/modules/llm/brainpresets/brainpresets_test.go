package brainpresets

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPresetsArePriced(t *testing.T) {
	for _, p := range Cloud {
		for _, m := range []string{p.Model, p.BackgroundModel} {
			if _, ok := Prices[m]; !ok {
				t.Errorf("%s: %s has no price, so its card shows no estimate", p.ID, m)
			}
		}
		if p.midTier == nil || !p.midTier.MatchString(p.Model) {
			t.Errorf("%s: the mid-tier family doesn't match its own model %s", p.ID, p.Model)
		}
		if p.URL == "" || p.API == "" || p.Context == 0 {
			t.Errorf("%s: incomplete preset %+v", p.ID, p)
		}
	}
	for id, pr := range Prices {
		if pr.CachedInput <= 0 || pr.CachedInput >= pr.Input || pr.Output <= 0 || pr.Context == 0 {
			t.Errorf("%s: implausible price %+v", id, pr)
		}
	}
}

func TestMonthly(t *testing.T) {
	// Claude's defaults: questions on Sonnet 5.5, errands and skills on Haiku 5.5.
	// question 9300×0.10 + 1100×2 + 80×10 = 3930 µ$; errand 24000×0.01 + 6000×0.10 + 2000×0.50
	// = 1840 µ$; skill 9300×0.01 + 1500×0.10 + 300×0.50 = 393 µ$; a day of 10, 1, 3 = 42,319 µ$;
	// 30 days = $1.27.
	if got, ok := Monthly("claude-sonnet-5-5", "claude-haiku-5-5", DefaultDay); !ok || got != 1.27 {
		t.Fatalf("Claude default day = %v, %v; want 1.27", got, ok)
	}
	// One errand a day on Sonnet: (2400 + 12000 + 20000) µ$ × 30 = $1.03.
	if got, _ := Monthly("claude-sonnet-5-5", "claude-sonnet-5-5", Day{Errands: 1}); got != 1.03 {
		t.Fatalf("one Sonnet errand a day = %v, want 1.03", got)
	}
	if got, ok := Monthly("claude-sonnet-5-5", "claude-haiku-5-5", Day{}); !ok || got != 0 {
		t.Fatalf("an empty day = %v, %v", got, ok)
	}
	if _, ok := Monthly("llama-7b", "claude-haiku-5-5", DefaultDay); ok {
		t.Fatal("an unpriced model has an estimate")
	}
	for _, p := range Cloud {
		if got, ok := Monthly(p.Model, p.BackgroundModel, DefaultDay); !ok || got <= 0 || got > 20 {
			t.Errorf("%s default day = $%v, %v", p.ID, got, ok)
		}
	}
}

// fakeCloud serves one provider's model list at /list, checking the key arrives as it should.
func fakeCloud(t *testing.T, provider, wantHeader, wantValue, body string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(wantHeader) != wantValue {
			if provider == Gemini {
				w.WriteHeader(http.StatusBadRequest) // Gemini's API_KEY_INVALID
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if provider == Claude && r.Header.Get("anthropic-version") == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if body == "slow" {
			<-r.Context().Done()
			return
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	old := listURL[provider]
	listURL[provider] = srv.URL + "/list"
	t.Cleanup(func() { listURL[provider] = old })
}

func TestCheckCloud(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		provider, header, value, body string
		wantModel, wantBackground     string
		wantIDs                       []string
		wantContext                   map[string]int
	}{
		{Claude, "x-api-key", "sk-ant-good",
			`{"data":[{"id":"claude-haiku-5-5"},{"id":"claude-sonnet-5-5","max_input_tokens":500000},{"id":"claude-opus-5-5"}]}`,
			"claude-sonnet-5-5", "claude-haiku-5-5",
			[]string{"claude-sonnet-5-5", "claude-opus-5-5", "claude-haiku-5-5"},
			map[string]int{"claude-sonnet-5-5": 500000, "claude-opus-5-5": 1_000_000}},
		// The preset's model is gone: the newest of the mid-tier family is chosen; embeddings and
		// speech are left out; with no background model listed, chat's is used for both.
		{ChatGPT, "Authorization", "Bearer sk-good",
			`{"data":[{"id":"gpt-6-sol"},{"id":"gpt-6.4-sol"},{"id":"gpt-6.3-astra"},{"id":"text-embedding-3-small"},{"id":"gpt-6-tts"},{"id":"gpt-6.3-sol-mini"}]}`,
			"gpt-6.4-sol", "gpt-6.4-sol",
			[]string{"gpt-6.4-sol", "gpt-6.3-sol-mini", "gpt-6.3-astra", "gpt-6-sol"},
			map[string]int{"gpt-6.3-astra": 922_000, "gpt-6.4-sol": 922_000}},
		{Gemini, "x-goog-api-key", "AIza-good",
			`{"models":[{"name":"models/gemini-3.8-flash","inputTokenLimit":1048576,"supportedGenerationMethods":["generateContent","countTokens"]},` +
				`{"name":"models/gemini-3.1-flash-lite","inputTokenLimit":500000,"supportedGenerationMethods":["generateContent"]},` +
				`{"name":"models/text-embedding-005","supportedGenerationMethods":["embedContent"]}]}`,
			"gemini-3.8-flash", "gemini-3.1-flash-lite",
			[]string{"gemini-3.8-flash", "gemini-3.1-flash-lite"},
			map[string]int{"gemini-3.1-flash-lite": 500000}},
	}
	for _, c := range cases {
		t.Run(c.provider, func(t *testing.T) {
			fakeCloud(t, c.provider, c.header, c.value, c.body)
			key := strings.TrimPrefix(c.value, "Bearer ")
			r, err := Check(ctx, http.DefaultClient, CheckRequest{Provider: c.provider, Key: " " + key + "\n"})
			if err != nil || !r.OK {
				t.Fatalf("good key: %+v, %v", r, err)
			}
			p, _ := Find(c.provider)
			if r.Model != c.wantModel || r.BackgroundModel != c.wantBackground || r.URL != p.URL || r.API != p.API {
				t.Fatalf("result %+v", r)
			}
			var ids []string
			for _, m := range r.Models {
				ids = append(ids, m.ID)
				if want, ok := c.wantContext[m.ID]; ok && m.Context != want {
					t.Errorf("%s context %d, want %d", m.ID, m.Context, want)
				}
			}
			if strings.Join(ids, ",") != strings.Join(c.wantIDs, ",") {
				t.Fatalf("models %v, want %v", ids, c.wantIDs)
			}

			r, err = Check(ctx, http.DefaultClient, CheckRequest{Provider: c.provider, Key: "wrong-key"})
			if err != nil || r.OK || !strings.Contains(r.Reason, "didn't accept that key") || r.Models == nil {
				t.Fatalf("bad key: %+v, %v", r, err)
			}
			if strings.Contains(r.Reason, "wrong-key") {
				t.Fatal("the reason echoes the key")
			}
		})
	}
}

func TestCheckCloudFailures(t *testing.T) {
	fakeCloud(t, Claude, "x-api-key", "k", "slow")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	r, err := Check(ctx, http.DefaultClient, CheckRequest{Provider: Claude, Key: "k"})
	if err != nil || r.OK || !strings.Contains(r.Reason, "didn't answer in time") {
		t.Fatalf("timeout: %+v, %v", r, err)
	}

	for status, want := range map[int]string{429: "out of credit", 402: "out of credit", 500: "had a problem"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		listURL[ChatGPT] = srv.URL
		r, _ := Check(context.Background(), http.DefaultClient, CheckRequest{Provider: ChatGPT, Key: "k"})
		srv.Close()
		if r.OK || !strings.Contains(r.Reason, want) {
			t.Errorf("%d: %+v", status, r)
		}
	}
	listURL[ChatGPT] = "http://127.0.0.1:1/models" // nothing listens
	r, _ = Check(context.Background(), http.DefaultClient, CheckRequest{Provider: ChatGPT, Key: "k"})
	if r.OK || !strings.Contains(r.Reason, "Couldn't reach ChatGPT") {
		t.Errorf("unreachable: %+v", r)
	}
	listURL[ChatGPT] = "https://api.openai.com/v1/models"

	for _, req := range []CheckRequest{{Provider: "mistral", Key: "k"}, {Provider: Claude}, {Provider: Other}, {Provider: Other, URL: "ftp://x"}} {
		if _, err := Check(context.Background(), http.DefaultClient, req); !errors.Is(err, ErrBadRequest) {
			t.Errorf("%+v: %v, want ErrBadRequest", req, err)
		}
	}
}

func TestCheckOtherOllama(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			w.Write([]byte(`{"models":[{"name":"qwen3.5:9b"},{"name":"llama3.2:3b"}]}`))
		case "/api/show":
			if strings.Contains(r.URL.RawQuery+readAll(r), "qwen") {
				w.Write([]byte(`{"model_info":{"general.architecture":"qwen3","qwen3.context_length":262144}}`))
				return
			}
			w.Write([]byte(`{"model_info":{}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	// The address as a person types it: no scheme, the /v1 a guide told them to add.
	r, err := Check(context.Background(), http.DefaultClient, CheckRequest{Provider: Other, URL: strings.TrimPrefix(srv.URL, "http://") + "/v1/"})
	if err != nil || !r.OK || r.Server != "ollama" || r.URL != srv.URL+"/v1" || r.API != "openai" || r.Model != "qwen3.5:9b" {
		t.Fatalf("%+v, %v", r, err)
	}
	if len(r.Models) != 2 || r.Models[0].Context != 262144 || r.Models[1].Context != 0 {
		t.Fatalf("models %+v", r.Models)
	}
}

func TestCheckOtherOpenAICompatible(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		if gotAuth == "Bearer nope" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"object":"list","data":[{"id":"Qwen/Qwen3-32B","max_model_len":32768}]}`))
	}))
	defer srv.Close()
	r, err := Check(context.Background(), http.DefaultClient, CheckRequest{Provider: Other, URL: srv.URL, Key: "lan-key"})
	if err != nil || !r.OK || r.Server != "openai" || r.URL != srv.URL+"/v1" || r.Model != "Qwen/Qwen3-32B" ||
		r.Models[0].Context != 32768 || gotAuth != "Bearer lan-key" {
		t.Fatalf("%+v, %v (auth %q)", r, err, gotAuth)
	}
	r, _ = Check(context.Background(), http.DefaultClient, CheckRequest{Provider: Other, URL: srv.URL, Key: "nope"})
	if r.OK || !strings.Contains(r.Reason, "didn't accept that key") {
		t.Fatalf("bad key: %+v", r)
	}

	empty := httptest.NewServer(http.NotFoundHandler())
	defer empty.Close()
	r, _ = Check(context.Background(), http.DefaultClient, CheckRequest{Provider: Other, URL: empty.URL})
	if r.OK || !strings.Contains(r.Reason, "No Ollama or OpenAI-compatible server") {
		t.Fatalf("nothing there: %+v", r)
	}
	r, _ = Check(context.Background(), http.DefaultClient, CheckRequest{Provider: Other, URL: "127.0.0.1:1"})
	if r.OK || !strings.Contains(r.Reason, "Couldn't reach that computer") {
		t.Fatalf("unreachable: %+v", r)
	}
}

func readAll(r *http.Request) string {
	b, _ := io.ReadAll(r.Body)
	return string(b)
}
