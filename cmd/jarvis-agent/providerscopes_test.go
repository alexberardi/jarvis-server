package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/agent/node"
	"github.com/alexberardi/jarvis-server/internal/agent/sidecar"
)

// The packages' provider scopes go to jarvisd, the full set, on connect and on every swap.
func TestProviderScopesReportedOnConnectAndSwap(t *testing.T) {
	got := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- r.Method + " " + r.URL.Path + " " + string(b)
	}))
	defer srv.Close()
	cc := node.NewCC(srv.URL, node.Creds{NodeID: "n1", NodeKey: "k"})
	r := &node.Runner{}
	live := &sidecar.Live{}
	wireProviderScopes(r, live, func() *node.CC { return cc }, slog.New(slog.NewTextHandler(io.Discard, nil)))

	want := `PUT /api/v0/node/provider-scopes {"packages":{}}`
	next := func(what string) {
		t.Helper()
		select {
		case g := <-got:
			if g != want {
				t.Fatalf("%s: %s", what, g)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: nothing reported", what)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.OnConnected(ctx, cc); close(done) }()
	next("connect")
	live.Swap(nil)
	next("swap")
	cancel()
	<-done
}
