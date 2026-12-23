package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/agent/firstrun"
	"github.com/alexberardi/jarvis-server/internal/agent/nodesettings"
	"github.com/alexberardi/jarvis-server/internal/agent/voice"
	"github.com/alexberardi/jarvis-server/internal/nodeconfig"
)

// Opt-in browser integration: npm ci in e2e/web, then JARVIS_SETTINGS_BROWSER=1
// go test ./cmd/jarvis-agent -run '^TestLocalSettingsBrowser$'. No microphone,
// desktop session, server discovery or installed agent is used.
func TestLocalSettingsBrowser(t *testing.T) {
	if os.Getenv("JARVIS_SETTINGS_BROWSER") != "1" {
		t.Skip("opt-in Playwright integration")
	}
	if !voice.Supported {
		t.Skip("voice settings unavailable on this platform")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.json")
	// The Secrets section talks to the running agent's own handler and store.
	st, err := nodesettings.OpenStore(dir, "n1")
	if err != nil {
		t.Fatal(err)
	}
	ls := &localSecrets{store: st, log: slog.New(slog.DiscardHandler),
		commands: func(context.Context) []nodesettings.Command { return browserMailCmds }}
	srv, err := firstrun.New(firstrun.Deps{
		Secrets: func(ctx context.Context, patch map[string]any) (nodesettings.LocalSecretsView, error) {
			ans, err := ls.answer(ctx, patch)
			if err != nil {
				return nodesettings.LocalSecretsView{}, err
			}
			var v nodesettings.LocalSecretsView
			return v, json.Unmarshal([]byte(ans), &v)
		},
		Loopback: "http://127.0.0.1:1", ComputerName: "Settings test computer",
		Settings: func(ctx context.Context, patch map[string]any) (nodeconfig.View, error) {
			d, err := stoppedSettings(path, slog.New(slog.DiscardHandler))
			if err != nil {
				return nodeconfig.View{}, err
			}
			return d.edit(ctx, patch)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { srv.Serve(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	cfg, _ := json.Marshal(map[string]string{"url": srv.URL(), "settings": path, "secrets": filepath.Join(dir, nodesettings.SettingsFile),
		"output": os.Getenv("JARVIS_SETTINGS_SHOTS")})
	cmd := exec.CommandContext(t.Context(), "node", "../../tools/screenshots/local-settings.mjs")
	cmd.Stdin = strings.NewReader(string(cfg))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("browser check: %v\n%s", err, out)
	}
}

// browserMailCmds are an email and a calendar package as the sidecar declares them.
var browserMailCmds = []nodesettings.Command{
	{Name: "email_read", AssociatedService: "Email", SetupGuide: json.RawMessage(`{"title":"Connect your email",` +
		`"description":"Jarvis reads and sends mail with an app password, not your normal password.",` +
		`"steps":["Choose your provider: the server fills in by itself.","Make an app password at your provider.","Paste it here and save."]}`),
		Secrets: []nodesettings.SecretSpec{
			{Key: "EMAIL_PROVIDER", Scope: "integration", FriendlyName: "Provider", Description: "Who hosts your email", ValueType: "string",
				Required: true, EnumValues: []string{"gmail", "icloud", "other"},
				Presets: map[string]map[string]string{"gmail": {"EMAIL_IMAP_HOST": "imap.gmail.com"}, "icloud": {"EMAIL_IMAP_HOST": "imap.mail.me.com"}}},
			{Key: "EMAIL_IMAP_HOST", Scope: "integration", FriendlyName: "Mail server", Description: "The incoming mail server", ValueType: "string"},
			{Key: "EMAIL_PASSWORD", Scope: "integration", FriendlyName: "App password", Description: "An app password from your provider",
				ValueType: "string", Required: true, IsSensitive: true},
			{Key: "EMAIL_SIGNATURE", Scope: "user", Description: "Your signature", ValueType: "string"},
		}},
	{Name: "calendar_events", AssociatedService: "Calendar", Secrets: []nodesettings.SecretSpec{
		{Key: "CALDAV_URL", Scope: "integration", FriendlyName: "Calendar address", Description: "iCloud: https://caldav.icloud.com", ValueType: "string", Required: true},
		{Key: "CALENDAR_DAYS_AHEAD", Scope: "node", FriendlyName: "Days ahead", Description: "How far ahead to look", ValueType: "int"},
	}},
}
