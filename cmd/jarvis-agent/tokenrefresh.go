package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/alexberardi/jarvis-server/internal/agent/sidecar"
)

// The Python node's token refresh agent ran at startup and every 5 minutes (N:
// agents/token_refresh_agent.py). Here the first run is as soon as the packages' sidecar is up:
// a token stored before a restart may already have expired, and a camera asked for in the
// meantime would get a 401.
const (
	tokenRefreshEvery = 5 * time.Minute
	tokenRefreshRetry = 5 * time.Second // until the sidecar is up
)

// tokenRefresher is sidecar.Live's TokenRefresh.
type tokenRefresher interface {
	TokenRefresh(ctx context.Context) (map[string]string, error)
}

// startTokenRefresh renews the packages' OAuth tokens (requires_background_refresh) until ctx
// ends: without it a Google token (Nest, calendars) expires an hour after sign-in.
func startTokenRefresh(ctx context.Context, r tokenRefresher, log *slog.Logger) {
	go runTokenRefresh(ctx, r, time.After, log)
}

// runTokenRefresh refreshes now, then after each wait: tokenRefreshRetry while no sidecar runs,
// else tokenRefreshEvery. Outcomes other than "fresh" are logged (never a token).
func runTokenRefresh(ctx context.Context, r tokenRefresher, wait func(time.Duration) <-chan time.Time, log *slog.Logger) {
	for {
		next := tokenRefreshEvery
		res, err := r.TokenRefresh(ctx)
		switch {
		case errors.Is(err, sidecar.ErrNoPackages):
			next = tokenRefreshRetry
		case err != nil:
			log.Warn("oauth: token refresh did not run", "err", err)
		}
		for provider, outcome := range res {
			if outcome != "fresh" {
				log.Info("oauth: token refresh", "provider", provider, "result", outcome)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-wait(next):
		}
	}
}
