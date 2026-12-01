package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/alexberardi/jarvis-server/internal/agent/sidecar"
)

// The Python node's token refresh agent ran every 5 minutes and at startup (N:
// agents/token_refresh_agent.py); the first run here waits for the packages to load.
const (
	tokenRefreshEvery = 5 * time.Minute
	tokenRefreshFirst = 30 * time.Second
)

// tokenRefresher is sidecar.Live's TokenRefresh.
type tokenRefresher interface {
	TokenRefresh(ctx context.Context) (map[string]string, error)
}

// startTokenRefresh renews the packages' OAuth tokens (requires_background_refresh) on the
// Python node's schedule until ctx ends: without it a Google token (Nest, calendars) expires
// an hour after sign-in.
func startTokenRefresh(ctx context.Context, r tokenRefresher, log *slog.Logger) {
	tick := make(chan time.Time)
	go func() {
		t := time.NewTimer(tokenRefreshFirst)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				select {
				case tick <- now:
				case <-ctx.Done():
					return
				}
				t.Reset(tokenRefreshEvery)
			}
		}
	}()
	go runTokenRefresh(ctx, r, tick, log)
}

// runTokenRefresh refreshes once per tick; outcomes other than "fresh" are logged (never a token).
func runTokenRefresh(ctx context.Context, r tokenRefresher, tick <-chan time.Time, log *slog.Logger) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick:
		}
		res, err := r.TokenRefresh(ctx)
		if err != nil {
			if !errors.Is(err, sidecar.ErrNoPackages) {
				log.Warn("oauth: token refresh did not run", "err", err)
			}
			continue
		}
		for provider, outcome := range res {
			if outcome != "fresh" {
				log.Info("oauth: token refresh", "provider", provider, "result", outcome)
			}
		}
	}
}
