package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/agent/nodesettings"
)

// The running agent's answer to the Secrets section: it stores through the node settings store,
// runs what a phone push runs afterwards, and logs the keys, never a value.
func TestLocalSecretsAnswer(t *testing.T) {
	st, err := nodesettings.OpenStore(t.TempDir(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	cmds := []nodesettings.Command{{Name: "calendar_events", AssociatedService: "Calendar", Secrets: []nodesettings.SecretSpec{
		{Key: "CALDAV_PASSWORD", Scope: "integration", ValueType: "string", IsSensitive: true},
		{Key: "CALDAV_URL", Scope: "integration", ValueType: "string"},
	}}}
	var logs bytes.Buffer
	changed := 0
	ls := &localSecrets{store: st, commands: func(context.Context) []nodesettings.Command { return cmds },
		changed: func() { changed++ }, log: slog.New(slog.NewTextHandler(&logs, nil))}
	ans, err := ls.answer(context.Background(), map[string]any{"CALDAV_PASSWORD": "app-pw-123", "CALDAV_URL": "https://caldav.icloud.com"})
	if err != nil {
		t.Fatal(err)
	}
	var v nodesettings.LocalSecretsView
	if err := json.Unmarshal([]byte(ans), &v); err != nil || !v.Running || v.HasK2 || len(v.Packages) != 1 {
		t.Fatalf("%v %+v", err, v)
	}
	if changed != 1 || st.Secret("CALDAV_PASSWORD", "integration", nil) != "app-pw-123" {
		t.Fatalf("changed %d", changed)
	}
	if strings.Contains(ans, "app-pw-123") || strings.Contains(logs.String(), "app-pw-123") || !strings.Contains(logs.String(), "CALDAV_PASSWORD") {
		t.Fatalf("answer %s\nlog %s", ans, logs.String())
	}
	// A refused value changes nothing and runs nothing.
	if _, err := ls.answer(context.Background(), map[string]any{"CALDAV_URL": 7}); err == nil || changed != 1 {
		t.Fatalf("non-text value: %v, changed %d", err, changed)
	}
	if _, err := ls.answer(context.Background(), map[string]any{"OTHER": "x"}); err == nil || changed != 1 {
		t.Fatalf("undeclared key: %v, changed %d", err, changed)
	}
	// A list changes nothing.
	if _, err := ls.answer(context.Background(), nil); err != nil || changed != 1 {
		t.Fatal(err, changed)
	}
}
