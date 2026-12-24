package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/llm/brainpresets"
)

func TestBrainProviders(t *testing.T) {
	e := newBFF(t)
	if w := send(e.mux, "GET", "/api/brain/providers", ""); w.Code != 401 {
		t.Fatalf("anonymous: %d", w.Code)
	}
	w := send(e.mux, "GET", "/api/brain/providers", "", root...)
	v := decode(t, w)
	ps, _ := v["providers"].([]any)
	if w.Code != 200 || len(ps) != len(brainpresets.Cloud) || v["prices_as_of"] != brainpresets.PricesAsOf {
		t.Fatalf("%d %v", w.Code, v)
	}
	first := ps[0].(map[string]any)
	if first["id"] != brainpresets.Claude || first["model"] != brainpresets.Cloud[0].Model || first["url"] == "" {
		t.Fatalf("first card %v", first)
	}
	if d := v["day"].(map[string]any); d["questions"] != 10.0 || d["errands"] != 1.0 || d["skills"] != 3.0 {
		t.Fatalf("day %v", d)
	}
}

func TestBrainCheck(t *testing.T) {
	e := newBFF(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			w.Write([]byte(`{"models":[{"name":"qwen3.5:9b"}]}`))
			return
		}
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	body := `{"provider":"other","url":"` + srv.URL + `","key":"secret-key"}`
	if w := send(e.mux, "POST", "/api/brain/check", body); w.Code != 401 {
		t.Fatalf("anonymous: %d", w.Code)
	}
	w := send(e.mux, "POST", "/api/brain/check", body, root...)
	v := decode(t, w)
	if w.Code != 200 || v["ok"] != true || v["server"] != "ollama" || v["model"] != "qwen3.5:9b" || v["url"] != srv.URL+"/v1" {
		t.Fatalf("%d %v", w.Code, v)
	}
	if strings.Contains(w.Body.String(), "secret-key") {
		t.Fatal("the answer echoes the key")
	}
	for _, bad := range []string{`{"provider":"mistral","key":"k"}`, `{"provider":"claude"}`, `{"provider":"other"}`, `not json`} {
		if w := send(e.mux, "POST", "/api/brain/check", bad, root...); w.Code != 422 {
			t.Errorf("%s: %d %s", bad, w.Code, w.Body)
		}
	}
}

func TestBrainEstimate(t *testing.T) {
	e := newBFF(t)
	if w := send(e.mux, "GET", "/api/brain/estimate?model=claude-sonnet-5-5", ""); w.Code != 401 {
		t.Fatalf("anonymous: %d", w.Code)
	}
	// The default day (the package's golden figure).
	w := send(e.mux, "GET", "/api/brain/estimate?model=claude-sonnet-5-5&background_model=claude-haiku-5-5", "", root...)
	if v := decode(t, w); w.Code != 200 || v["known"] != true || v["monthly_usd"] != 1.27 {
		t.Fatalf("%d %v", w.Code, v)
	}
	// An edited day; with no background model, chat's runs everything.
	w = send(e.mux, "GET", "/api/brain/estimate?model=claude-sonnet-5-5&questions=0&errands=1&skills=0", "", root...)
	if v := decode(t, w); v["monthly_usd"] != 1.03 || v["day"].(map[string]any)["questions"] != 0.0 {
		t.Fatalf("edited day %v", v)
	}
	w = send(e.mux, "GET", "/api/brain/estimate?model=llama-7b", "", root...)
	if v := decode(t, w); w.Code != 200 || v["known"] != false || v["monthly_usd"] != nil {
		t.Fatalf("unpriced %d %v", w.Code, v)
	}
	for _, q := range []string{"questions=-1", "errands=x", "skills=10001"} {
		if w := send(e.mux, "GET", "/api/brain/estimate?model=claude-sonnet-5-5&"+q, "", root...); w.Code != 422 {
			t.Errorf("%s: %d", q, w.Code)
		}
	}
}
