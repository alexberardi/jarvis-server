package sidecar

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/agent/nodesettings"
)

// startScopes starts a sidecar over packages of testdata/packages, each with its component files,
// and returns what it logged.
func startScopes(t *testing.T, pkgs ...map[string]any) (*Sidecar, *syncWriter) {
	t.Helper()
	return startScopesWith(t, nil, pkgs...)
}

// startScopesWith is startScopes with st as the agent's settings store.
func startScopesWith(t *testing.T, st Storage, pkgs ...map[string]any) (*Sidecar, *syncWriter) {
	t.Helper()
	py := python(t)
	for _, p := range pkgs {
		root, err := filepath.Abs(filepath.Join("testdata", "packages", p["name"].(string)))
		if err != nil {
			t.Fatal(err)
		}
		p["root"] = root
	}
	b, _ := json.Marshal(map[string]any{"packages": pkgs})
	listing := filepath.Join(t.TempDir(), "commands.json")
	if err := os.WriteFile(listing, b, 0o600); err != nil {
		t.Fatal(err)
	}
	logs := &syncWriter{w: &strings.Builder{}}
	sc, err := Start(context.Background(), py, listing, slog.New(slog.NewTextHandler(logs, nil)), st)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sc.Close() })
	if f := sc.Failed(); len(f) != 0 {
		t.Fatalf("failed = %v", f)
	}
	return sc, logs
}

// Device families and managers count too, each for its own provider; one naming a provider
// jarvisd has no sign-in for (lights' cloudy) is left out, or jarvisd refuses the report.
func TestProviderScopesOfFamiliesAndManagers(t *testing.T) {
	sc, _ := startScopes(t,
		map[string]any{"name": "signin", "families": []string{"device_families/meet/protocol.py"},
			"managers": []string{"device_managers/office/manager.py"}},
		map[string]any{"name": "lights", "families": []string{"device_families/cloudy/protocol.py"},
			"managers": []string{"device_managers/fakemgr/manager.py"}})
	want := map[string]map[string][]string{"signin": {"google": {"sdm.service"}, "microsoft": {"Device.Read"}}}
	if got := sc.ProviderScopes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("scopes = %v, want %v", got, want)
	}
}

// One package's malformed scopes cost only those scopes: the sidecar starts, the other package's
// are intact, and what is left is what jarvisd accepts (no spaces, 1-512 bytes, up to 100 per
// provider), so the node's report isn't refused.
func TestMalformedScopesDontBreakTheOtherPackages(t *testing.T) {
	sc, logs := startScopes(t,
		map[string]any{"name": "badscopes", "commands": []string{"commands/mixed/command.py"},
			"families": []string{"device_families/worded/protocol.py"},
			"managers": []string{"device_managers/numbered/manager.py"}},
		map[string]any{"name": "tunes", "commands": []string{"commands/play/command.py"}})
	got := sc.ProviderScopes()
	if want := map[string][]string{"spotify": {"user-modify-playback-state", "user-read-playback-state"}}; !reflect.DeepEqual(got["tunes"], want) {
		t.Fatalf("the good package's scopes = %v, want %v", got["tunes"], want)
	}
	bad := got["badscopes"]
	if want := []string{"openid", "email"}; !reflect.DeepEqual(bad["google"], want) {
		t.Fatalf("a string's scopes = %q, want %q", bad["google"], want)
	}
	if _, ok := bad["microsoft"]; ok {
		t.Fatalf("scopes that are no list = %q", bad["microsoft"])
	}
	sp := bad["spotify"]
	if len(sp) != 100 || !reflect.DeepEqual(sp[:3], []string{"streaming", "user-top-read", "extra-0"}) || sp[99] != "extra-97" {
		t.Fatalf("%d scopes = %q", len(sp), sp)
	}
	// The package is named on stderr, which reaches the log a moment later.
	want := []string{"package badscopes: spotify scopes dropped", "not a string (int)", "not a string (NoneType)", "empty",
		"longer than 512 bytes", "22 over the limit of 100", "package badscopes: microsoft scopes dropped: not a list (int)"}
	deadline := time.Now().Add(5 * time.Second)
	for _, w := range want {
		for !strings.Contains(logs.String(), w) {
			if time.Now().After(deadline) {
				t.Fatalf("no %q in the log:\n%s", w, logs.String())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if strings.Contains(logs.String(), "package tunes") {
		t.Fatalf("the good package is blamed:\n%s", logs.String())
	}
}

// A package whose sign-in follows a user-scoped setting (calendar's CALENDAR_TYPE) asks for its
// scopes once a user picks a provider: read for every user with settings, merged per provider,
// and read again after a settings change, not only at start with no user.
func TestProviderScopesFollowTheUsersSettings(t *testing.T) {
	st, err := nodesettings.OpenStore(t.TempDir(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	seven, eight := int64(7), int64(8)
	_ = st.SetSecret("AGENDA_TYPE", "google", "user", "", &seven)
	sc, _ := startScopesWith(t, st, map[string]any{"name": "agenda", "commands": []string{"commands/events/command.py"}})
	google := []string{"https://www.googleapis.com/auth/calendar.readonly"}
	if got, want := sc.ProviderScopes(), map[string]map[string][]string{"agenda": {"google": google}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("user 7 on google: scopes = %v, want %v", got, want)
	}
	_ = st.SetSecret("AGENDA_TYPE", "microsoft", "user", "", &eight)
	want := map[string]map[string][]string{"agenda": {"google": google, "microsoft": {"Calendars.Read"}}}
	if got := sc.ProviderScopes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("user 8 on microsoft too: scopes = %v, want %v", got, want)
	}
	_ = st.DeleteSecret("AGENDA_TYPE", "user", &seven)
	_ = st.DeleteSecret("AGENDA_TYPE", "user", &eight)
	if got := sc.ProviderScopes(); len(got) != 0 {
		t.Fatalf("no user on a provider: scopes = %v", got)
	}
}
