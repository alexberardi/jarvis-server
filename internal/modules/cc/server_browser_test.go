package cc

import (
	"context"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// A household admin turning Jarvis's own browser on starts the Chromium download; turning it off,
// or a member trying, doesn't. The no-sandbox override is install-wide, not a household's.
func TestServerBrowserSwitch(t *testing.T) {
	e := newEnv(t)
	fetches := 0
	e.m.FetchChromium = func(context.Context) error { fetches++; return nil }
	admin := e.auth.addUser(5, "hh1", authn.RoleAdmin)
	member := e.auth.addUser(6, "hh1", authn.RoleMember)
	put := func(tok, key string, v any) *resp {
		return e.do("PUT", "/api/v0/mobile/household/hh1/settings/"+key, map[string]any{"value": v}, bearer(tok))
	}

	put(member, settingServerBrowser, true).detail(403, "User has member role, requires admin or higher")
	put(admin, settingServerBrowser, false).want(200)
	if fetches != 0 {
		t.Fatalf("switched off or refused, %d downloads started", fetches)
	}
	put(admin, settingServerBrowser, true).want(200)
	if fetches != 1 {
		t.Fatalf("switched on: %d downloads started, want 1", fetches)
	}
	if !e.m.Settings().Bool(context.Background(), settingServerBrowser, settings.Scope{HouseholdID: "hh1"}) {
		t.Fatal("the household's switch isn't on")
	}
	put(admin, settingBrowserNoSandbox, true).detail(404, "Setting is not household-controllable: "+settingBrowserNoSandbox)

	// The pool is up with the module, and refuses a browser while Chromium isn't installed.
	if e.m.browsers == nil {
		t.Fatal("no browser pool")
	}
}
