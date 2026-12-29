package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/agent/node"
	"github.com/alexberardi/jarvis-server/internal/agent/sidecar"
)

const noScopes = `PUT /api/v0/node/provider-scopes {"packages":{}}`

// scopesNode is a node wired to a fake jarvisd: the reports it got, and each time a report asked
// whether packages are installed (only one without a sidecar does).
type scopesNode struct {
	t         *testing.T
	live      *sidecar.Live
	installed atomic.Bool
	got       chan string
	asked     chan struct{}
	connect   func()
	rescope   func() // what a settings push runs
}

func newScopesNode(t *testing.T) *scopesNode {
	n := &scopesNode{t: t, live: &sidecar.Live{}, got: make(chan string, 8), asked: make(chan struct{}, 8)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		n.got <- r.Method + " " + r.URL.Path + " " + string(b)
	}))
	t.Cleanup(srv.Close)
	r := &node.Runner{}
	n.rescope = wireProviderScopes(r, n.live, func() bool {
		n.asked <- struct{}{}
		return n.installed.Load()
	}, slog.New(slog.DiscardHandler))
	n.connect = func() {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			r.OnConnected(ctx, node.NewCC(srv.URL, node.Creds{NodeID: "n1", NodeKey: "k"}))
			close(done)
		}()
		t.Cleanup(func() { cancel(); <-done })
	}
	return n
}

// next is the next report, which must be want. Reports are sent one at a time, in order, so one
// that should not have been sent shows up here too.
func (n *scopesNode) next(what, want string) {
	n.t.Helper()
	select {
	case g := <-n.got:
		if g != want {
			n.t.Fatalf("%s: got %s, want %s", what, g, want)
		}
	case <-time.After(5 * time.Second):
		n.t.Fatalf("%s: nothing reported", what)
	}
}

// decided waits until a report without a sidecar has asked whether packages are installed.
func (n *scopesNode) decided(what string) {
	n.t.Helper()
	select {
	case <-n.asked:
	case <-time.After(5 * time.Second):
		n.t.Fatalf("%s: no report considered", what)
	}
}

// Nothing installed: the empty set, on connect and on a swap (the last package removed).
func TestProviderScopesNothingInstalled(t *testing.T) {
	n := newScopesNode(t)
	n.connect()
	n.next("connect", noScopes)
	n.live.Swap(nil)
	n.next("swap", noScopes)
}

// Packages installed but not in service (still loading, or they failed to): nothing is sent, so
// jarvisd keeps what they asked for. Removing the last one then clears it.
func TestProviderScopesNotErasedWhilePackagesArentLoaded(t *testing.T) {
	n := newScopesNode(t)
	n.installed.Store(true)
	n.connect()
	n.decided("connect")
	n.live.Swap(nil) // a removal whose other packages didn't restart
	n.decided("swap")
	time.Sleep(100 * time.Millisecond) // a wrong PUT would be on its way
	if len(n.got) != 0 {
		t.Fatalf("reported %s", <-n.got)
	}
	n.rescope() // a settings push
	n.decided("settings push")
	time.Sleep(100 * time.Millisecond)
	if len(n.got) != 0 {
		t.Fatalf("reported %s", <-n.got)
	}
	n.installed.Store(false)
	n.live.Swap(nil)
	n.next("last package removed", noScopes)
}

// A Pi that connects before its packages load reports nothing, then the full set once they do,
// and again on the next connect.
func TestProviderScopesReportedOnceLoaded(t *testing.T) {
	py := os.Getenv("JARVIS_SIDECAR_PYTHON")
	if py == "" {
		py = "python3"
	}
	if err := exec.Command(py, "-c", "import jarvis_command_sdk").Run(); err != nil {
		t.Skipf("%s cannot import jarvis_command_sdk: %v", py, err)
	}
	root, err := filepath.Abs("../../internal/agent/sidecar/testdata/packages/tunes")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"packages": []any{map[string]any{
		"name": "tunes", "root": root, "commands": []string{"commands/play/command.py"}}}})
	listing := filepath.Join(t.TempDir(), "commands.json")
	if err := os.WriteFile(listing, b, 0o600); err != nil {
		t.Fatal(err)
	}

	n := newScopesNode(t)
	n.installed.Store(true)
	n.connect()
	n.decided("connect")
	sc, err := sidecar.Start(context.Background(), py, listing, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sc.Close() })
	n.live.Swap(sc)
	want := `PUT /api/v0/node/provider-scopes {"packages":{"tunes":{"microsoft":["user-modify-playback-state","user-read-playback-state"]}}}`
	n.next("loaded", want)
	n.connect()
	n.next("connected again", want)
	n.rescope() // a settings push: read and reported again
	n.next("settings push", want)
}
