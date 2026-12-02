package finetune

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeRunPod answers the GraphQL calls RunPod makes, by the operation in the query.
func fakeRunPod(t *testing.T, answer func(query string, vars map[string]any) string) RunPod {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var in struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		_, _ = io.WriteString(w, answer(in.Query, in.Variables))
	}))
	t.Cleanup(srv.Close)
	return RunPod{Token: "tok", URL: srv.URL}
}

func TestRunPod(t *testing.T) {
	ctx := context.Background()
	var created map[string]any
	rp := fakeRunPod(t, func(q string, v map[string]any) string {
		switch {
		case strings.Contains(q, "gpuTypes"):
			return `{"data":{"gpuTypes":[{"securePrice":0.59}]}}`
		case strings.Contains(q, "podFindAndDeployOnDemand"):
			created = v["in"].(map[string]any)
			return `{"data":{"podFindAndDeployOnDemand":{"id":"p1","costPerHr":0.6}}}`
		case strings.Contains(q, "podTerminate"):
			return `{"data":{"podTerminate":null}}`
		case v["id"] == "p1":
			return `{"data":{"pod":{"id":"p1","costPerHr":0.6,"desiredStatus":"RUNNING","runtime":{"uptimeInSeconds":42}}}}`
		case v["id"] == "term":
			return `{"data":{"pod":{"id":"term","desiredStatus":"TERMINATED"}}}`
		case v["id"] == "busy":
			return `{"errors":[{"message":"There are no longer any instances available"}]}`
		}
		return `{"data":{"pod":null}}`
	})
	if p, err := rp.GPUPrice(ctx, "NVIDIA A40"); err != nil || p != 0.59 {
		t.Fatalf("price %v %v", p, err)
	}
	pod, err := rp.Create(ctx, PodSpec{Name: "n", Image: "img", GPU: "NVIDIA A40", DiskGB: 120, Env: map[string]string{"JOB_TOKEN": "s"}})
	if err != nil || pod.ID != "p1" || pod.CostPerHr != 0.6 {
		t.Fatalf("create %+v %v", pod, err)
	}
	if created["ports"] != "8000/http" || created["imageName"] != "img" || created["cloudType"] != "SECURE" {
		t.Fatalf("create input %v", created)
	}
	if env := created["env"].([]any); len(env) != 1 || env[0].(map[string]any)["key"] != "JOB_TOKEN" {
		t.Fatalf("env %v", created["env"])
	}
	if s, err := rp.Status(ctx, "p1"); err != nil || s.Gone || s.Uptime != 42 {
		t.Fatalf("status %+v %v", s, err)
	}
	if s, err := rp.Status(ctx, "gone"); err != nil || !s.Gone {
		t.Fatalf("a missing pod is gone: %+v %v", s, err)
	}
	if s, err := rp.Status(ctx, "term"); err != nil || !s.Gone {
		t.Fatalf("a terminated pod is gone: %+v %v", s, err)
	}
	if _, err := rp.Status(ctx, "busy"); err == nil || !strings.Contains(err.Error(), "no longer any instances") {
		t.Fatalf("a GraphQL error is returned: %v", err)
	}
	if err := rp.Terminate(ctx, "p1"); err != nil {
		t.Fatal(err)
	}
	rp.Token = "wrong"
	if _, err := rp.GPUPrice(ctx, "x"); err == nil || !strings.Contains(err.Error(), "token was refused") {
		t.Fatalf("a refused token: %v", err)
	}
}

func TestAgent(t *testing.T) {
	ctx := context.Background()
	got := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer jt" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		b, _ := io.ReadAll(r.Body)
		switch r.Method + " " + r.URL.Path {
		case "PUT /in/job.json":
			got["job"] = string(b)
			w.WriteHeader(http.StatusNoContent)
		case "POST /start":
			w.WriteHeader(http.StatusConflict) // already started counts as started
		case "GET /status":
			_, _ = io.WriteString(w, `{"status":"running train","log":["== train"]}`)
		case "GET /out/report.json":
			_, _ = io.WriteString(w, `{"scenarios":1}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	a := Agent{URL: srv.URL, Token: "jt"}
	if err := a.Put(ctx, "job.json", NewJob("qwen3-4b", Students["qwen3-4b"])); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got["job"], `"hf_base":"Qwen/Qwen3-4B"`) || !strings.Contains(got["job"], `"repeats":3`) {
		t.Fatalf("job.json %s", got["job"])
	}
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if s, err := a.Status(ctx); err != nil || s.Status != "running train" || len(s.Log) != 1 {
		t.Fatalf("status %+v %v", s, err)
	}
	if b, err := a.File(ctx, "report.json"); err != nil || string(b) != `{"scenarios":1}` {
		t.Fatalf("file %q %v", b, err)
	}
	if _, err := a.File(ctx, "adapter.gguf"); err == nil {
		t.Fatal("a missing output is an error")
	}
	if _, err := (Agent{URL: srv.URL, Token: "no"}).Status(ctx); err == nil {
		t.Fatal("a wrong token is an error")
	}
	if AgentURL("abc") != "https://abc-8000.proxy.runpod.net" {
		t.Fatal(AgentURL("abc"))
	}
}

func TestEstimate(t *testing.T) {
	e := Estimated(Students["qwen3-4b"], 20, 0.59)
	// 15 + 2.8*20 = 71 min; 71/60*0.59 = 0.698 → 0.70; cap 1.047 → 1.05.
	if e.Minutes != 71 || e.USD != 0.70 || e.CapUSD != 1.05 || e.GPU != "NVIDIA A40" {
		t.Fatalf("%+v", e)
	}
	if s := MaxSeconds(1.05, 0.6); s != 6300 {
		t.Fatalf("1.05 USD at 0.60/h is 105 min: %d", s)
	}
	if MaxSeconds(1, 0) != 0 {
		t.Fatal("no price, no limit")
	}
}
