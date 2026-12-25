package main

import (
	"context"
	"log/slog"
	"net/http"
	"sync"

	"github.com/alexberardi/jarvis-server/internal/agent/node"
	"github.com/alexberardi/jarvis-server/internal/agent/sidecar"
)

// wireProviderScopes tells jarvisd which scopes the installed packages ask Google, Microsoft and
// Spotify for (PUT /api/v0/node/provider-scopes), so a person's sign-in grants them: on every
// connect and every sidecar swap (an install or a removal). jarvisd replaces the node's whole set
// on each PUT, so it is always the full set.
func wireProviderScopes(r *node.Runner, live *sidecar.Live, current func() *node.CC, log *slog.Logger) {
	var mu sync.Mutex // one PUT at a time; each reads the sidecar in service then, so the last one wins
	report := func(ctx context.Context, cc *node.CC) {
		if cc == nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		body := map[string]any{"packages": live.ProviderScopes()}
		if err := cc.Do(ctx, http.MethodPut, "/api/v0/node/provider-scopes", body, nil); err != nil {
			log.Warn("oauth: provider scopes not reported", "err", err)
		}
	}
	live.OnSwap(func() { go report(context.Background(), current()) })
	serve := r.OnConnected
	r.OnConnected = func(ctx context.Context, cc *node.CC) {
		go report(ctx, cc)
		if serve != nil {
			serve(ctx, cc)
		} else {
			<-ctx.Done()
		}
	}
}
