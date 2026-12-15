package cc

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// fakePods is RunPod's API and the job pods' agents in one: pods by id, each with the
// status its agent reports.
type fakePods struct {
	mu         sync.Mutex
	next       int
	created    []map[string]any
	terminated []string
	gone       map[string]bool
	agent      map[string]string // pod id -> its agent's status ("" = not up yet)
	inputs     map[string]map[string]string
}

func newFakePods(t *testing.T) (*fakePods, *httptest.Server) {
	f := &fakePods{gone: map[string]bool{}, agent: map[string]string{}, inputs: map[string]map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if strings.HasPrefix(r.URL.Path, "/pod/") { // an agent: /pod/<id>/<path>
			parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/pod/"), "/", 2)
			f.serveAgent(w, r, parts[0], "/"+parts[1])
			return
		}
		if r.Header.Get("Authorization") != "Bearer rp-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var in struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		switch q := in.Query; {
		case strings.Contains(q, "gpuTypes"):
			_, _ = io.WriteString(w, `{"data":{"gpuTypes":[{"securePrice":0.6}]}}`)
		case strings.Contains(q, "podFindAndDeployOnDemand"):
			f.next++
			id := "pod" + string(rune('0'+f.next))
			f.created = append(f.created, in.Variables["in"].(map[string]any))
			_, _ = io.WriteString(w, `{"data":{"podFindAndDeployOnDemand":{"id":"`+id+`","costPerHr":0.6}}}`)
		case strings.Contains(q, "podTerminate"):
			id := in.Variables["id"].(string)
			f.terminated = append(f.terminated, id)
			f.gone[id] = true
			_, _ = io.WriteString(w, `{"data":{"podTerminate":null}}`)
		default:
			if id := in.Variables["id"].(string); !f.gone[id] {
				_, _ = io.WriteString(w, `{"data":{"pod":{"id":"`+id+`","costPerHr":0.6,"desiredStatus":"RUNNING"}}}`)
				return
			}
			_, _ = io.WriteString(w, `{"data":{"pod":null}}`)
		}
	}))
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakePods) serveAgent(w http.ResponseWriter, r *http.Request, pod, path string) {
	status := f.agent[pod]
	if status == "" {
		w.WriteHeader(http.StatusBadGateway) // the proxy before the pod is up
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+f.tokenOf(pod) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	b, _ := io.ReadAll(r.Body)
	switch r.Method + " " + path {
	case "PUT /in/job.json", "PUT /in/tools.json":
		if f.inputs[pod] == nil {
			f.inputs[pod] = map[string]string{}
		}
		f.inputs[pod][strings.TrimPrefix(path, "/in/")] = string(b)
		w.WriteHeader(http.StatusNoContent)
	case "POST /start":
		f.agent[pod] = "starting"
		w.WriteHeader(http.StatusAccepted)
	case "GET /status":
		_ = json.NewEncoder(w).Encode(map[string]any{"status": status, "log": []string{"== train", "boom"}})
	case "GET /out/report.json":
		_, _ = io.WriteString(w, `{"scenarios":80,"base":{"passed":189,"runs":240},"adapter":{"passed":224,"runs":240}}`)
	case "GET /out/adapter.gguf":
		_, _ = io.WriteString(w, "GGUF-LORA")
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// tokenOf is the JOB_TOKEN the pod was created with.
func (f *fakePods) tokenOf(pod string) string {
	i := int(pod[len(pod)-1]-'0') - 1
	for _, e := range f.created[i]["env"].([]any) {
		if kv := e.(map[string]any); kv["key"] == "JOB_TOKEN" {
			return kv["value"].(string)
		}
	}
	return ""
}

func (f *fakePods) set(pod, status string) { f.mu.Lock(); f.agent[pod] = status; f.mu.Unlock() }

const jobsHH = "hh-jobs"

func adapterEnv(t *testing.T) (*env, *fakePods, hdr, string) {
	t.Helper()
	pods, srv := newFakePods(t)
	live := "sha-live"
	e := newEnv(t, envOpts{noMQTT: true, configure: func(m *Module) {
		m.LiveModel = func(context.Context) (string, string) { return "qwen3-4b", live }
		// manual: the runner's own ticks would step the jobs beside the test's (a pod terminated twice).
		m.jobs = adapterJobs{manual: true, runpodURL: srv.URL, agentURL: func(id string) string { return srv.URL + "/pod/" + id },
			dir: t.TempDir(), nodeTools: func(context.Context, string) ([]any, bool) {
				return []any{map[string]any{"type": "function", "function": map[string]any{"name": "set_timer"}},
					map[string]any{"type": "function", "function": map[string]any{"name": "get_weather"}}}, true
			}}
	}})
	e.createNode("node-k", jobsHH)
	admin := bearer(e.auth.addUser(31, jobsHH, authn.RoleAdmin))
	if err := e.m.settings.Set(context.Background(), settingRunPodToken, "rp-token", settings.Scope{HouseholdID: jobsHH}); err != nil {
		t.Fatal(err)
	}
	return e, pods, admin, "/api/v0/households/" + jobsHH + "/nodes/node-k/adapter"
}

func (e *env) jobRow(id string) (status, step, errMsg, podID, path string) {
	e.t.Helper()
	if err := e.d.Read.QueryRow(`SELECT status, step, error, pod_id, adapter_path FROM cc_adapter_jobs WHERE id = ?`, id).
		Scan(&status, &step, &errMsg, &podID, &path); err != nil {
		e.t.Fatal(err)
	}
	return
}

func TestAdapterJobRunsToAnAdapter(t *testing.T) {
	e, pods, admin, base := adapterEnv(t)
	ctx := context.Background()

	got := e.do("GET", base, nil, admin).want(200).json()
	if got["token_set"] != true || got["live"].(map[string]any)["trainable"] != true || got["active"] != nil {
		t.Fatalf("GET: %v", got)
	}
	est := e.do("POST", base+"/estimate", nil, admin).want(200).json()
	// 15 + 2.8*2 = 20.6 min at 0.60/h: 0.206 → 0.21; cap 0.309 → 0.31.
	if x := est["estimate"].(map[string]any); x["minutes"] != 21.0 || x["usd"] != 0.21 || x["cap_usd"] != 0.31 || est["tools"] != 2.0 {
		t.Fatalf("estimate: %v", est)
	}
	e.do("POST", base+"/jobs", map[string]any{"cap_usd": 0.1}, admin).want(422) // below the estimate
	e.do("POST", base+"/jobs", map[string]any{"cap_usd": 51}, admin).want(422)  // over the most a job may cap
	id := e.do("POST", base+"/jobs", map[string]any{"cap_usd": 0.6}, admin).want(202).json()["id"].(string)
	e.do("POST", base+"/jobs", map[string]any{"cap_usd": 0.6}, admin).want(409) // one at a time per node

	c := pods.created[0]
	env := map[string]string{}
	for _, kv := range c["env"].([]any) {
		env[kv.(map[string]any)["key"].(string)] = kv.(map[string]any)["value"].(string)
	}
	// The pod's own limit is the cap's time at its price: 0.6 USD at 0.6/h = 1 h.
	if env["JOB_MAX_SECONDS"] != "3600" || env["JOB_TOKEN"] == "" || c["gpuTypeId"] != "NVIDIA A40" ||
		!strings.HasPrefix(c["imageName"].(string), "ghcr.io/alexberardi/jarvis-finetune:") {
		t.Fatalf("pod: %v", c)
	}

	e.m.tickAdapterJobs(ctx) // the pod is still pulling its image
	if s, _, _, _, _ := e.jobRow(id); s != jobStarting {
		t.Fatalf("before the agent is up: %s", s)
	}
	pods.set("pod1", "waiting")
	e.m.tickAdapterJobs(ctx)
	if s, step, _, _, _ := e.jobRow(id); s != jobRunning || step != "start" {
		t.Fatalf("started: %s %s", s, step)
	}
	if in := pods.inputs["pod1"]; !strings.Contains(in["job.json"], `"hf_base":"Qwen/Qwen3-4B"`) || !strings.Contains(in["tools.json"], "set_timer") {
		t.Fatalf("inputs: %v", in)
	}
	pods.set("pod1", "running train")
	e.m.tickAdapterJobs(ctx)
	if _, step, _, _, _ := e.jobRow(id); step != "train" {
		t.Fatalf("step: %s", step)
	}
	pods.set("pod1", "done")
	e.m.tickAdapterJobs(ctx)
	s, _, _, podID, path := e.jobRow(id)
	if s != jobDone || podID != "" || len(pods.terminated) != 1 {
		t.Fatalf("done: %s pod=%q terminated=%v", s, podID, pods.terminated)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "GGUF-LORA" {
		t.Fatalf("adapter %s: %q %v", path, b, err)
	}
	job := e.do("GET", base, nil, admin).want(200).json()["jobs"].([]any)[0].(map[string]any)
	if job["has_adapter"] != true || job["active"] != false || job["report"].(map[string]any)["scenarios"] != 80.0 {
		t.Fatalf("job view: %v", job)
	}

	// The admin switches the node to it (TM7); it is the node's adapter on the live model.
	e.do("POST", base+"/jobs/"+id+"/activate", nil, admin).want(204)
	if a := e.m.NodeAdapters(ctx, "sha-live"); len(a) != 1 || a[0].NodeID != "node-k" || a[0].Path != path {
		t.Fatalf("node adapters: %v", a)
	}
	got = e.do("GET", base, nil, admin).want(200).json()
	if act := got["active"].(map[string]any); act["needs_retraining"] != false {
		t.Fatalf("active: %v", act)
	}
	if job := got["jobs"].([]any)[0].(map[string]any); job["active"] != true {
		t.Fatalf("the activated job is marked: %v", job)
	}
	e.do("DELETE", base, nil, admin).want(204)
	if a := e.m.NodeAdapters(ctx, "sha-live"); len(a) != 0 {
		t.Fatalf("removed: %v", a)
	}
}

func TestAdapterJobStops(t *testing.T) {
	e, pods, admin, base := adapterEnv(t)
	ctx := context.Background()
	start := func() string {
		return e.do("POST", base+"/jobs", map[string]any{"cap_usd": 0.6}, admin).want(202).json()["id"].(string)
	}

	// The spend cap (TM5): 0.6 USD at 0.6/h is an hour.
	id := start()
	pods.set("pod1", "running train")
	e.m.tickAdapterJobs(ctx)
	e.advance(61 * time.Minute)
	e.m.tickAdapterJobs(ctx)
	if s, _, msg, podID, _ := e.jobRow(id); s != jobFailed || !strings.Contains(msg, "spend cap") || !strings.Contains(msg, "train") || podID != "" {
		t.Fatalf("cap: %s %q pod=%q", s, msg, podID)
	}
	if pods.terminated[0] != "pod1" {
		t.Fatalf("terminated: %v", pods.terminated)
	}

	// The job fails on the pod: its log's last lines are the error, and the pod goes.
	id = start()
	pods.set("pod2", "failed train")
	e.m.tickAdapterJobs(ctx)
	if s, step, msg, podID, _ := e.jobRow(id); s != jobFailed || step != "train" || !strings.Contains(msg, "boom") || podID != "" {
		t.Fatalf("failed: %s %s %q %q", s, step, msg, podID)
	}

	// The pod removed itself (its own limit) or was removed in RunPod.
	id = start()
	pods.mu.Lock()
	pods.gone["pod3"] = true
	pods.mu.Unlock()
	e.m.tickAdapterJobs(ctx)
	if s, _, msg, podID, _ := e.jobRow(id); s != jobFailed || !strings.Contains(msg, "pod stopped") || podID != "" {
		t.Fatalf("gone: %s %q %q", s, msg, podID)
	}

	// Cancelled: the runner terminates the pod.
	id = start()
	e.do("POST", base+"/jobs/"+id+"/cancel", nil, admin).want(204)
	e.do("POST", base+"/jobs/"+id+"/cancel", nil, admin).want(409)
	e.m.tickAdapterJobs(ctx)
	if s, _, _, podID, _ := e.jobRow(id); s != jobCancelled || podID != "" || pods.terminated[len(pods.terminated)-1] != "pod4" {
		t.Fatalf("cancel: %s %q %v", s, podID, pods.terminated)
	}
	e.do("POST", base+"/jobs/"+id+"/activate", nil, admin).want(409) // no adapter
}

func TestAdapterJobNeedsRetraining(t *testing.T) {
	e, pods, admin, base := adapterEnv(t)
	ctx := context.Background()
	id := e.do("POST", base+"/jobs", map[string]any{"cap_usd": 0.6}, admin).want(202).json()["id"].(string)
	pods.set("pod1", "done")
	e.m.tickAdapterJobs(ctx)
	e.do("POST", base+"/jobs/"+id+"/activate", nil, admin).want(204)
	// The live model changes: the adapter is bound to the old file (TM6).
	e.m.LiveModel = func(context.Context) (string, string) { return "qwen3-4b", "sha-new" }
	if act := e.do("GET", base, nil, admin).want(200).json()["active"].(map[string]any); act["needs_retraining"] != true {
		t.Fatalf("active: %v", act)
	}
	if r := e.do("POST", base+"/jobs/"+id+"/activate", nil, admin).want(409).json(); r["code"] != "needs_retraining" {
		t.Fatalf("activate: %v", r)
	}
	// A model not on the proven list can't be trained for.
	e.m.LiveModel = func(context.Context) (string, string) { return "gemma-4-26b-a4b", "sha-g" }
	if r := e.do("POST", base+"/estimate", nil, admin).want(409).json(); r["code"] != "not_trainable" {
		t.Fatalf("estimate: %v", r)
	}
}

func TestAdapterJobAccess(t *testing.T) {
	e, _, admin, base := adapterEnv(t)
	member := bearer(e.auth.addUser(32, jobsHH, authn.RoleMember))
	outsider := bearer(e.auth.addUser(33, "hh-other", authn.RoleAdmin))
	e.do("GET", base, nil, member).want(403)
	e.do("POST", base+"/jobs", map[string]any{"cap_usd": 1}, member).want(403)
	e.do("GET", base, nil, outsider).want(403)
	// An admin of another household can't reach this node through their own household.
	e.createNode("node-o", "hh-other")
	e.do("GET", "/api/v0/households/hh-other/nodes/node-k/adapter", nil, outsider).want(404)
	e.do("GET", "/api/v0/households/"+jobsHH+"/nodes/node-o/adapter", nil, admin).want(404)
	// No token: nothing starts.
	if err := e.m.settings.Set(context.Background(), settingRunPodToken, "", settings.Scope{HouseholdID: jobsHH}); err != nil {
		t.Fatal(err)
	}
	if r := e.do("POST", base+"/estimate", nil, admin).want(409).json(); r["code"] != "no_runpod_token" {
		t.Fatalf("no token: %v", r)
	}
}
