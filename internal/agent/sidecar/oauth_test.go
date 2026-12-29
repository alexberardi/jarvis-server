package sidecar

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/agent/node"
	"github.com/alexberardi/jarvis-server/internal/agent/sdkhost"
)

// A package's get_access_token_info("microsoft") is the token jarvisd hands the node for the
// person who asked (GET provider-token?user_id=), with whose it is; none without a user or a
// sign-in, and the token never reaches the log. The package's scopes are in its description.
func TestPackageGetsTheAskersProviderToken(t *testing.T) {
	py := python(t)
	ctx := context.Background()
	var mu sync.Mutex
	var asked []string
	status, account := http.StatusOK, "home"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, r.Method+" "+r.URL.RequestURI())
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"detail":"account_not_signed_in"}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"sekrit-token-123","expires_at":"2026-12-25T12:00:00Z","scopes":["x"],"account":"` + account + `"}`))
	}))
	defer srv.Close()
	host := &sdkhost.Host{}
	logs := &syncWriter{w: &strings.Builder{}}
	log := slog.New(slog.NewTextHandler(logs, nil))
	host.Log = log
	host.SetCC(node.NewCC(srv.URL, node.Creds{NodeID: "n1", NodeKey: "k"}))
	sc, err := StartWith(ctx, py, packagesFile(t, "tunes", "alpha"), log, Options{Host: host})
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()

	want := []string{"user-modify-playback-state", "user-read-playback-state"}
	if got := sc.ProviderScopes(); len(got) != 1 || strings.Join(got["tunes"]["microsoft"], ",") != strings.Join(want, ",") {
		t.Fatalf("scopes = %v", got)
	}

	play := func(uid *int64) map[string]any {
		t.Helper()
		out, ok := sc.Call(ctx, "tunes_play", nil, node.Request{UserID: uid})
		node.TakeSignals(out)
		if !ok {
			t.Fatalf("call = %v", out)
		}
		return out
	}
	seven := int64(7)
	out := play(&seven)
	info, _ := out["info"].(map[string]any)
	if info["token"] != "sekrit-token-123" || info["account"] != "home" || out["token"] != "sekrit-token-123" {
		t.Fatalf("home token = %v", out)
	}
	mu.Lock()
	if len(asked) != 2 || asked[0] != "GET /api/v0/node/provider-token/microsoft?user_id=7" {
		t.Fatalf("asked = %v", asked)
	}
	asked = nil
	mu.Unlock()

	// The person's own sign-in: the account is them, by user id.
	mu.Lock()
	account = "own"
	mu.Unlock()
	if info, _ := play(&seven)["info"].(map[string]any); info["account"] != "7" {
		t.Fatalf("own token = %v", info)
	}

	// No user: no request, no token.
	if out := play(nil); out["info"] != nil || out["token"] != nil {
		t.Fatalf("no user = %v", out)
	}
	// Not signed in: None.
	mu.Lock()
	status = http.StatusNotFound
	mu.Unlock()
	if out := play(&seven); out["info"] != nil || out["token"] != nil {
		t.Fatalf("not signed in = %v", out)
	}
	mu.Lock()
	if len(asked) != 4 {
		t.Fatalf("asked = %v", asked)
	}
	mu.Unlock()
	if strings.Contains(logs.String(), "sekrit") {
		t.Fatalf("the token is in the log:\n%s", logs.String())
	}
}

// A command that asks for two providers' tokens at once, from two threads: each request gets its
// own provider's token, and neither token reaches the log.
func TestTwoProviderTokensAtOnce(t *testing.T) {
	py := python(t)
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(30 * time.Millisecond) // the second request starts before the first is answered
		provider := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		_, _ = w.Write([]byte(`{"access_token":"sekrit-` + provider + `","account":"home"}`))
	}))
	defer srv.Close()
	logs := &syncWriter{w: &strings.Builder{}}
	log := slog.New(slog.NewTextHandler(logs, nil))
	host := &sdkhost.Host{Log: log}
	host.SetCC(node.NewCC(srv.URL, node.Creds{NodeID: "n1", NodeKey: "k"}))
	sc, err := StartWith(ctx, py, packagesFile(t, "tunes"), log, Options{Host: host})
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()

	seven := int64(7)
	for i := range 5 {
		out, ok := sc.Call(ctx, "tunes_play", map[string]any{"both": true}, node.Request{UserID: &seven})
		if !ok {
			t.Fatalf("call %d = %v", i, out)
		}
		for _, provider := range []string{"microsoft", "google"} {
			if info, _ := out[provider].(map[string]any); info["token"] != "sekrit-"+provider || info["account"] != "home" {
				t.Errorf("call %d: %s = %v", i, provider, out[provider])
			}
		}
	}
	if strings.Contains(logs.String(), "sekrit") {
		t.Errorf("a token is in the log:\n%s", logs.String())
	}
}

// An answer to some other request is an error that names the ids, never what the answer held.
func TestUnexpectedAnswerKeepsItsContentOut(t *testing.T) {
	py := python(t)
	cmd := exec.Command(py, "-B", "-c", "import jarvis_sidecar as s; s._ask('oauth.token', {})")
	cmd.Stdin = strings.NewReader(`{"to":"child","id":9,"result":{"token":"sekrit-token"}}` + "\n")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "unexpected answer to oauth.token: id 9, want 1") {
		t.Fatalf("err = %v, output:\n%s", err, out)
	}
	if strings.Contains(string(out), "sekrit") {
		t.Fatalf("the answer's content is in the error:\n%s", out)
	}
}
