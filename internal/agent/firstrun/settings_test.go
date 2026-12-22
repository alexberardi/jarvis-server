package firstrun

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/agent/nodesettings"
	"github.com/alexberardi/jarvis-server/internal/nodeconfig"
)

func TestSettingsRoutesKeepLocalBoundary(t *testing.T) {
	calls := 0
	s := testServer(t, Deps{Settings: func(_ context.Context, p map[string]any) (nodeconfig.View, error) {
		calls++
		return nodeconfig.ViewOf(map[string]any{"wake_ack_audio_enabled": true}, "desktop"), nil
	}})
	r := req(s, "POST", "api/settings", map[string]any{"settings": map[string]any{"wake_ack_audio_enabled": false}})
	r.Header.Set("Origin", "https://evil.example")
	if w := send(s, r); w.Code != http.StatusForbidden {
		t.Fatal(w.Code)
	}
	if calls != 0 {
		t.Fatal("cross-origin edit")
	}
	if w := send(s, req(s, "GET", "api/settings", nil)); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if w := send(s, req(s, "POST", "api/settings", map[string]any{"settings": map[string]any{"wake_ack_audio_enabled": false}})); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if calls != 2 {
		t.Fatal(calls)
	}
}

// The Secrets section's routes: same-origin and the per-launch token as every write; values
// must be text; the agent's answer goes back as is.
func TestSecretsRoutesKeepLocalBoundary(t *testing.T) {
	var got []map[string]any
	s := testServer(t, Deps{Secrets: func(_ context.Context, p map[string]any) (nodesettings.LocalSecretsView, error) {
		got = append(got, p)
		return nodesettings.LocalSecretsView{Running: true, Packages: []nodesettings.LocalPackage{{Name: "Email",
			Secrets: []nodesettings.LocalSecret{{Key: "EMAIL_PASSWORD", IsSensitive: true, IsSet: true}}}}}, nil
	}})
	r := req(s, "POST", "api/secrets", map[string]any{"secrets": map[string]any{"EMAIL_PASSWORD": "pw"}})
	r.Header.Set("Origin", "https://evil.example")
	if w := send(s, r); w.Code != http.StatusForbidden {
		t.Fatal(w.Code)
	}
	if w := send(s, req(s, "POST", "api/secrets", map[string]any{"secrets": map[string]any{"EMAIL_PORT": 993}})); w.Code != 400 {
		t.Fatal("a number went through:", w.Code)
	}
	if w := send(s, req(s, "POST", "api/secrets", map[string]any{"secrets": map[string]any{}})); w.Code != 400 {
		t.Fatal("an empty patch went through:", w.Code)
	}
	if len(got) != 0 {
		t.Fatalf("refused requests reached the agent: %v", got)
	}
	w := send(s, req(s, "GET", "api/secrets", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"is_set":true`) || !strings.Contains(w.Body.String(), `"running":true`) {
		t.Fatal(w.Code, w.Body)
	}
	if w := send(s, req(s, "POST", "api/secrets", map[string]any{"secrets": map[string]any{"EMAIL_PASSWORD": ""}})); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if len(got) != 2 || got[0] != nil || got[1]["EMAIL_PASSWORD"] != "" {
		t.Fatalf("agent saw %v", got)
	}
}
