package cc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/computer"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/serverbrowser"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
	"github.com/alexberardi/jarvis-server/internal/platform/ssrf"
)

// Jarvis's own browser (docs/autonomy/ALWAYS-ON.md G5, decisions/2026-12-14-server-browser.md):
// a headless Chromium per member that errands browse with when none of the member's computers
// can. A household admin turns it on (browser.enabled), which starts the chrome-headless-shell
// download; members' browsers start on demand and stop after 10 idle minutes.
const (
	settingServerBrowser    = "browser.enabled"
	settingBrowserNoSandbox = "browser.allow_no_sandbox"
	settingBrowserMine      = "browser.member_enabled" // per member (settings.Scope{UserID}): every household
)

func serverBrowserDefinitions() []settings.Definition {
	return []settings.Definition{
		{Key: settingServerBrowser, Category: "browser", Screen: settings.ScreenErrands, Type: settings.Bool, Default: false,
			Description: "Let Jarvis browse on the server for members' errands when none of their computers can (needs about 300 MB of memory per member while it runs)."},
		{Key: settingBrowserMine, Category: "browser", Screen: settings.ScreenErrands, Type: settings.Bool, Default: true,
			Description: "Per member: let this member's errands use Jarvis's own browser when the household has it on."},
		{Key: settingBrowserNoSandbox, Category: "browser", Screen: settings.ScreenErrands, Type: settings.Bool, Default: false,
			Description: "Run Jarvis's own browser without Chromium's sandbox where the server can't provide it (containers). A web page that exploits Chromium could then reach Jarvis's data: only for a server that browses nothing you don't trust."},
	}
}

// startServerBrowser makes the pool of members' browsers and stops them when ctx ends.
func (m *Module) startServerBrowser(ctx context.Context) {
	m.browsers = serverbrowser.NewPool(serverbrowser.Config{
		Chromium:      m.Chromium,
		AwaitChromium: m.awaitChromium,
		Dir:           filepath.Join(m.deps.Config.Home, "browser", "profiles"),
		NoSandbox: func() bool {
			return m.settings.Bool(context.Background(), settingBrowserNoSandbox, settings.Scope{})
		},
		Dial: (&ssrf.Fetcher{}).Dialer().DialContext, // public addresses only: never the LAN or this server
		Log:  m.deps.Log,
	})
	m.browserExec = &serverbrowser.Executor{Pool: m.browsers,
		Verify: func(ctx context.Context, hh, token, digest string) bool {
			ok, err := m.spendApproval(ctx, hh, computer.ServerBrowserNode, token, digest)
			if err != nil {
				m.deps.Log.Warn("cc: server browser approval", "err", err)
			}
			return ok
		}}
	go m.browsers.Run(ctx)
}

// serverBrowserOn reports whether household hh's errands may browse in Jarvis's own browser:
// switched on, and Chromium downloaded or downloading (the browser waits for it: awaitChromium).
func (m *Module) serverBrowserOn(ctx context.Context, hh string) bool {
	if m.browserExec == nil || m.Chromium == nil || !m.settings.Bool(ctx, settingServerBrowser, settings.Scope{HouseholdID: hh}) {
		return false
	}
	_, ok := m.Chromium()
	return ok || m.chromiumDue.Load()
}

// chromiumWait is how long a browser waits for a Chromium download before the errand is told
// there is none (it is 130 MB).
const chromiumWait = 5 * time.Minute

// awaitChromium waits while the Chromium download fetchChromium queued hasn't finished. One that
// doesn't arrive in chromiumWait is taken as failed: errands stop counting on it.
func (m *Module) awaitChromium(ctx context.Context) {
	if !m.chromiumDue.Load() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, chromiumWait)
	defer cancel()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		if _, ok := m.Chromium(); ok {
			m.chromiumDue.Store(false)
			return
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				m.chromiumDue.Store(false)
			}
			return
		case <-tick.C:
		}
	}
}

// serverBrowserFor is serverBrowserOn for member uid's errands: also not switched off by the
// member (decision 6). A nil uid is an errand nobody owns.
func (m *Module) serverBrowserFor(ctx context.Context, hh string, uid *int64) bool {
	return m.serverBrowserOn(ctx, hh) && (uid == nil || m.settings.Bool(ctx, settingBrowserMine, settings.Scope{UserID: *uid}))
}

func (m *Module) registerServerBrowser(mux *http.ServeMux) {
	const path = "/api/v0/mobile/household/{household_id}/server-browser"
	mux.HandleFunc("GET "+path, m.user(m.handleGetServerBrowser))
	mux.HandleFunc("PUT "+path, m.user(m.handlePutServerBrowser))
}

// GET …/server-browser: whether the household has Jarvis's own browser on, and whether the
// caller lets their errands use it.
func (m *Module) handleGetServerBrowser(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, ok := m.threadCaller(w, r, u)
	if !ok {
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"household_on": m.settings.Bool(r.Context(), settingServerBrowser, settings.Scope{HouseholdID: hh}),
		"use":          m.settings.Bool(r.Context(), settingBrowserMine, settings.Scope{UserID: u.ID}),
	})
}

// PUT …/server-browser {"use": bool}: the caller switches it on or off for their own errands,
// in every household.
func (m *Module) handlePutServerBrowser(w http.ResponseWriter, r *http.Request, u authn.User) {
	if _, ok := m.threadCaller(w, r, u); !ok {
		return
	}
	var body struct {
		Use *bool `json:"use"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&body); err != nil || body.Use == nil {
		detail(w, http.StatusBadRequest, "use: required")
		return
	}
	if err := m.settings.Set(r.Context(), settingBrowserMine, *body.Use, settings.Scope{UserID: u.ID}); err != nil {
		m.internalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"use": *body.Use})
}

// fetchChromium starts the chrome-headless-shell download, when a household turns the browser on.
func (m *Module) fetchChromium(ctx context.Context) {
	if m.FetchChromium == nil {
		return
	}
	if err := m.FetchChromium(ctx); err != nil {
		m.deps.Log.Warn("cc: couldn't start the browser download", "err", err)
		return
	}
	if m.Chromium == nil {
		return
	}
	if _, ok := m.Chromium(); !ok {
		m.chromiumDue.Store(true)
	}
}
