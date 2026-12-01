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

// The first refresh runs at once; no packages yet is quiet and retried soon, then every 5
// minutes; "fresh" is quiet, anything else is logged (provider and outcome only).
func TestTokenRefreshRunsAtOnceThenOnSchedule(t *testing.T) {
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
	waits := make(chan time.Duration)
	fire := make(chan time.Time)
	wait := func(d time.Duration) <-chan time.Time { waits <- d; return fire }
	done := make(chan struct{})
	go func() { runTokenRefresh(ctx, f, wait, log); close(done) }()
	var got []time.Duration
	for i := range 3 {
		<-f.ran // the first one without any wait
		got = append(got, <-waits)
		if i < 2 {
			fire <- time.Time{}
		}
	}
	cancel()
	<-done
	want := []time.Duration{tokenRefreshRetry, tokenRefreshEvery, tokenRefreshEvery}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("waits %v, want %v", got, want)
		}
	}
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
