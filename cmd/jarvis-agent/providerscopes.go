package main

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/alexberardi/jarvis-server/internal/agent/node"
	"github.com/alexberardi/jarvis-server/internal/agent/sidecar"
)

// wireProviderScopes tells jarvisd which scopes the installed packages ask Google, Microsoft and
// Spotify for (PUT /api/v0/node/provider-scopes), so a person's sign-in grants them: on every
// connect and every sidecar swap (an install or a removal). jarvisd replaces the node's whole set
// on each PUT, so it is always the full set, and nothing is sent while packages are installed but
// no sidecar serves them (a Pi still loading them, or a failed load): an empty set would erase
// what they asked for. The swap that puts them in service reports them. The func it returns
// reports again, for a settings push: a package's sign-in can follow a user's setting
// (calendar's CALENDAR_TYPE), so its scopes change with it.
func wireProviderScopes(r *node.Runner, live *sidecar.Live, installed func() bool, log *slog.Logger) func() {
	// Set before the connect report reads live, so a swap at that moment is seen by one of the two.
	var conn atomic.Pointer[node.CC]
	var mu sync.Mutex // one PUT at a time; each reads the sidecar in service then, so the last one wins
	report := func(ctx context.Context, cc *node.CC) {
		if cc == nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		scopes, loaded := live.ProviderScopes()
		if !loaded && installed() {
			log.Debug("oauth: provider scopes not reported: the packages aren't loaded")
			return
		}
		body := map[string]any{"packages": scopes}
		if err := cc.Do(ctx, http.MethodPut, "/api/v0/node/provider-scopes", body, nil); err != nil {
			log.Warn("oauth: provider scopes not reported", "err", err)
		}
	}
	again := func() { go report(context.Background(), conn.Load()) }
	live.OnSwap(again)
	serve := r.OnConnected
	r.OnConnected = func(ctx context.Context, cc *node.CC) {
		conn.Store(cc)
		defer conn.CompareAndSwap(cc, nil)
		go report(ctx, cc)
		if serve != nil {
			serve(ctx, cc)
		} else {
			<-ctx.Done()
		}
	}
	return again
}
