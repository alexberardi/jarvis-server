package main

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/agent/sidecar"
)

type fakeRefresher struct {
	mu    sync.Mutex
	calls int
	res   []map[string]string
	errs  []error
	ran   chan struct{}
}

func (f *fakeRefresher) TokenRefresh(context.Context) (map[string]string, error) {
	f.mu.Lock()
	i := f.calls
	f.calls++
	f.mu.Unlock()
	defer func() { f.ran <- struct{}{} }()
	return f.res[i], f.errs[i]
}

// One refresh per tick; no packages yet is quiet, "fresh" is quiet, anything else is logged
// (provider and outcome only).
func TestTokenRefreshRunsOnEveryTick(t *testing.T) {
	f := &fakeRefresher{ran: make(chan struct{}),
		res:  []map[string]string{nil, {"nest": "fresh"}, {"nest": "failed", "google": "u7:ok"}},
		errs: []error{sidecar.ErrNoPackages, nil, nil}}
	var buf bytes.Buffer
	var mu sync.Mutex
	log := slog.New(slog.NewTextHandler(writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		return buf.Write(p)
	}), nil))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tick := make(chan time.Time)
	done := make(chan struct{})
	go func() { runTokenRefresh(ctx, f, tick, log); close(done) }()
	for range 3 {
		tick <- time.Time{}
		<-f.ran
	}
	cancel()
	<-done
	mu.Lock()
	out := buf.String()
	mu.Unlock()
	for _, bad := range []string{"did not run", "result=fresh"} {
		if strings.Contains(out, bad) {
			t.Fatalf("logged %q:\n%s", bad, out)
		}
	}
	if f.calls != 3 || !strings.Contains(out, "provider=nest result=failed") || !strings.Contains(out, "provider=google result=u7:ok") {
		t.Fatalf("calls %d, log:\n%s", f.calls, out)
	}
}

type writerFunc func([]byte) (int, error)

func (w writerFunc) Write(p []byte) (int, error) { return w(p) }
