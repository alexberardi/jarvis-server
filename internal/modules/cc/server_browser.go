package cc

import (
	"context"
	"path/filepath"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/computer"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/serverbrowser"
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
)

func serverBrowserDefinitions() []settings.Definition {
	return []settings.Definition{
		{Key: settingServerBrowser, Category: "browser", Type: settings.Bool, Default: false,
			Description: "Let Jarvis browse on the server for members' errands when none of their computers can (needs about 300 MB of memory per member while it runs)."},
		{Key: settingBrowserNoSandbox, Category: "browser", Type: settings.Bool, Default: false,
			Description: "Run Jarvis's own browser without Chromium's sandbox where the server can't provide it (containers). A web page that exploits Chromium could then reach Jarvis's data: only for a server that browses nothing you don't trust."},
	}
}

// startServerBrowser makes the pool of members' browsers and stops them when ctx ends.
func (m *Module) startServerBrowser(ctx context.Context) {
	m.browsers = serverbrowser.NewPool(serverbrowser.Config{
		Chromium: m.Chromium,
		Dir:      filepath.Join(m.deps.Config.Home, "browser", "profiles"),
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
// switched on, and Chromium downloaded.
func (m *Module) serverBrowserOn(ctx context.Context, hh string) bool {
	if m.browserExec == nil || m.Chromium == nil || !m.settings.Bool(ctx, settingServerBrowser, settings.Scope{HouseholdID: hh}) {
		return false
	}
	_, ok := m.Chromium()
	return ok
}

// fetchChromium starts the chrome-headless-shell download, when a household turns the browser on.
func (m *Module) fetchChromium(ctx context.Context) {
	if m.FetchChromium == nil {
		return
	}
	if err := m.FetchChromium(ctx); err != nil {
		m.deps.Log.Warn("cc: couldn't start the browser download", "err", err)
	}
}
