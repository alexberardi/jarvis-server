package packages

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/agent/nodesettings"
	"github.com/alexberardi/jarvis-server/internal/agent/sidecar"
)

// Uninstalling a package deletes its settings, its own OAuth tokens and its saved data, in every
// scope and for every user, so a reinstall starts empty (item 244: "we can't leave around stale
// secrets"). A key another installed package declares too stays.
func TestUninstallForgetsItsSettings(t *testing.T) {
	r := newRepos(t)
	repo := r.add(t, "alexberardi/jarvis-cmd-meteo-weather", "HEAD", weather("1.0.0"))
	other := map[string]string{}
	for f, c := range weather("1.0.0") {
		f = strings.ReplaceAll(f, "weather_context", "other_context")
		other[f] = strings.NewReplacer("get_weather_meteo", "get_other", "weather_context", "other_context").Replace(c)
	}
	otherRepo := r.add(t, "alexberardi/jarvis-cmd-other", "HEAD", other)
	m, _, sc := newTestManager(t, r)
	st, err := nodesettings.OpenStore(t.TempDir(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	m.Secrets = st
	shared := sidecar.SecretKey{Key: "MQTT_HOST", Scope: "integration"}
	sc.secrets = map[string][]sidecar.SecretKey{
		"get_weather_meteo": {{Key: "WEATHER_UNITS", Scope: "user"}, {Key: "WEATHER_API_KEY", Scope: "integration"},
			{Key: "TOKEN_EXPIRES_AT_METEO", Scope: "integration"}, shared},
		"get_other": {shared},
	}
	ctx := context.Background()
	install := func(repo string) {
		t.Helper()
		if _, err := m.Install(ctx, repo, ""); err != nil {
			t.Fatal(err)
		}
	}
	install(repo)
	install(otherRepo)
	u1, u2 := int64(1), int64(2)
	set := func(key, scope string, uid *int64) {
		t.Helper()
		if err := st.SetSecret(key, "v", scope, "", uid); err != nil {
			t.Fatal(err)
		}
	}
	set("WEATHER_UNITS", "user", &u1)
	set("WEATHER_UNITS", "user", &u2)
	set("WEATHER_UNITS", "household", nil) // stored under another scope than declared: gone too
	set("WEATHER_API_KEY", "integration", nil)
	set("TOKEN_EXPIRES_AT_METEO", "integration", nil)
	set("MQTT_HOST", "integration", nil)
	if err := st.SaveData("weather_context", "k", nodesettings.Object{}, nil); err != nil {
		t.Fatal(err)
	}

	if _, err := m.Uninstall(ctx, "get_weather_meteo"); err != nil {
		t.Fatal(err)
	}
	install(repo)

	for _, s := range []struct {
		key, scope string
		uid        *int64
	}{{"WEATHER_UNITS", "user", &u1}, {"WEATHER_UNITS", "user", &u2}, {"WEATHER_UNITS", "household", nil},
		{"WEATHER_API_KEY", "integration", nil}, {"TOKEN_EXPIRES_AT_METEO", "integration", nil}} {
		if v := st.Secret(s.key, s.scope, s.uid); v != "" {
			t.Errorf("after uninstall and reinstall %s (%s) = %q, want empty", s.key, s.scope, v)
		}
	}
	if st.Secret("MQTT_HOST", "integration", nil) != "v" {
		t.Error("MQTT_HOST was forgotten, but get_other still declares it")
	}
	if recs := st.Records("weather_context", time.Now()); len(recs) != 0 {
		t.Errorf("weather_context's saved data = %v, want none", recs)
	}
}
