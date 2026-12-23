package nodesettings

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

var mailCmds = []Command{
	{Name: "desktop_open", Description: "Open a link or an app"},
	{Name: "email_read", AssociatedService: "Email", SetupGuide: json.RawMessage(`{"title":"Connect your email","steps":["Make an app password"]}`),
		Secrets: []SecretSpec{
			{Key: "EMAIL_PROVIDER", Scope: "integration", Description: "Provider", ValueType: "string", Required: true,
				EnumValues: []string{"gmail", "icloud", "other"},
				Presets:    map[string]map[string]string{"gmail": {"EMAIL_IMAP_HOST": "imap.gmail.com"}}},
			{Key: "EMAIL_IMAP_HOST", Scope: "integration", Description: "IMAP server", ValueType: "string",
				ShowWhen: map[string][]string{"EMAIL_PROVIDER": {"other"}}},
			{Key: "EMAIL_PASSWORD", Scope: "integration", Description: "App password", ValueType: "string", Required: true, IsSensitive: true},
			{Key: "EMAIL_SIGNATURE", Scope: "user", Description: "Your signature", ValueType: "string"},
		}},
	// A second command of the same package declares the same password: listed once.
	{Name: "email_send", AssociatedService: "Email", Secrets: []SecretSpec{
		{Key: "EMAIL_PASSWORD", Scope: "integration", Description: "App password", ValueType: "string", Required: true, IsSensitive: true},
		{Key: "EMAIL_PORT", Scope: "node", Description: "Port", ValueType: "int"},
		{Key: "EMAIL_TLS", Scope: "node", Description: "Use TLS", ValueType: "bool"},
	}},
}

func TestLocalSecretsListsByPackageAndNeverEchoesSensitiveValues(t *testing.T) {
	st, _ := OpenStore(t.TempDir(), "n1")
	_ = st.SetSecret("EMAIL_PASSWORD", "hunter2", "integration", "", nil)
	_ = st.SetSecret("EMAIL_IMAP_HOST", "imap.example.com", "integration", "", nil)
	pkgs := st.LocalSecrets(mailCmds)
	if len(pkgs) != 1 || pkgs[0].Name != "Email" || pkgs[0].Personal != 1 {
		t.Fatalf("packages = %+v", pkgs)
	}
	p := pkgs[0]
	if !strings.Contains(string(p.SetupGuide), "app password") {
		t.Errorf("setup guide = %s", p.SetupGuide)
	}
	var keys []string
	for _, s := range p.Secrets {
		keys = append(keys, s.Key)
	}
	if strings.Join(keys, ",") != "EMAIL_PROVIDER,EMAIL_IMAP_HOST,EMAIL_PASSWORD,EMAIL_PORT,EMAIL_TLS" {
		t.Fatalf("keys = %v", keys)
	}
	if s := p.Secrets[2]; !s.IsSet || s.Value != "" || !s.IsSensitive {
		t.Errorf("password = %+v", s)
	}
	if s := p.Secrets[1]; !s.IsSet || s.Value != "imap.example.com" || s.ShowWhen["EMAIL_PROVIDER"][0] != "other" {
		t.Errorf("host = %+v", s)
	}
	if s := p.Secrets[0]; s.IsSet || len(s.EnumValues) != 3 || s.Presets["gmail"]["EMAIL_IMAP_HOST"] != "imap.gmail.com" {
		t.Errorf("provider = %+v", s)
	}
	b, _ := json.Marshal(pkgs)
	if strings.Contains(string(b), "hunter2") {
		t.Fatalf("the sensitive value is in the answer: %s", b)
	}
}

func TestSetLocalSecretsChecksEveryValueFirst(t *testing.T) {
	for _, tc := range []struct {
		name  string
		patch map[string]string
		err   string // "" stored
	}{
		{name: "set several", patch: map[string]string{"EMAIL_PROVIDER": "gmail", "EMAIL_PASSWORD": "pw", "EMAIL_PORT": "993", "EMAIL_TLS": "true"}},
		{name: "clear", patch: map[string]string{"EMAIL_PASSWORD": ""}},
		{name: "empty patch", patch: map[string]string{}, err: "at least one"},
		{name: "undeclared key", patch: map[string]string{"AWS_SECRET": "x"}, err: "no package"},
		{name: "per-person key", patch: map[string]string{"EMAIL_SIGNATURE": "x"}, err: "no package"},
		{name: "not in the enum", patch: map[string]string{"EMAIL_PROVIDER": "aol", "EMAIL_PASSWORD": "pw"}, err: "listed values"},
		{name: "not an int", patch: map[string]string{"EMAIL_PORT": "nine"}, err: "whole number"},
		{name: "not a bool", patch: map[string]string{"EMAIL_TLS": "maybe"}, err: "true or false"},
		{name: "too long", patch: map[string]string{"EMAIL_PASSWORD": strings.Repeat("x", MaxLocalSecret+1)}, err: "too long"},
		{name: "NUL", patch: map[string]string{"EMAIL_PASSWORD": "a\x00b"}, err: "character"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, _ := OpenStore(t.TempDir(), "n1")
			_ = st.SetSecret("EMAIL_PASSWORD", "old", "integration", "", nil)
			err := st.SetLocalSecrets(mailCmds, tc.patch)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("err = %v, want %q", err, tc.err)
				}
				if st.Secret("EMAIL_PASSWORD", "integration", nil) != "old" {
					t.Fatal("a refused patch stored something")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for k, v := range tc.patch {
				s, _ := declared(mailCmds, k)
				if got := st.Secret(k, s.Scope, nil); got != v {
					t.Errorf("%s = %q, want %q", k, got, v)
				}
			}
		})
	}
}

// What the computer's page sets, the phone reads: the K2-sealed snapshot of the next settings
// request carries it (sealed with the node's K2, opened as the phone does), and what the phone
// pushes the page lists.
func TestPhoneSeesLocalSecretsAndBack(t *testing.T) {
	h, f, _ := newHandler(t, "n1")
	h.Commands = func(context.Context) []Command { return mailCmds }
	if err := h.Store.SaveK2(testKey, "kid", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Store.SetLocalSecrets(mailCmds, map[string]string{"EMAIL_PROVIDER": "gmail", "EMAIL_PASSWORD": "pw", "EMAIL_PORT": "993"}); err != nil {
		t.Fatal(err)
	}
	h.Handle(context.Background(), TopicSettingsRequest, []byte(`{"request_id":"r1","node_id":"n1"}`))
	snap := decryptUpload(t, f, h, "r1")
	read, send := secretsOf(snap, "email_read"), secretsOf(snap, "email_send")
	if read["EMAIL_PROVIDER"]["is_set"] != true || read["EMAIL_PROVIDER"]["value"] != "gmail" {
		t.Errorf("provider = %v", read["EMAIL_PROVIDER"])
	}
	if read["EMAIL_PASSWORD"]["is_set"] != true || read["EMAIL_PASSWORD"]["value"] != nil {
		t.Errorf("password = %v", read["EMAIL_PASSWORD"])
	}
	if send["EMAIL_PORT"]["is_set"] != true || send["EMAIL_PORT"]["value"] != "993" {
		t.Errorf("port (scope node) = %v", send["EMAIL_PORT"])
	}

	// The phone changes the host (a settings push sealed with K2): the page shows it.
	plain, _ := json.Marshal(map[string]any{"EMAIL_IMAP_HOST": "imap.mail.me.com"})
	sealed, err := Seal(h.Store.Key(), "n1", "settings:secrets", plain, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.pending = []map[string]any{{"id": "p1", "config_type": "settings:secrets",
		"ciphertext": sealed.Ciphertext, "nonce": sealed.Nonce, "tag": sealed.Tag}}
	h.Handle(context.Background(), TopicConfigPush, nil)
	host := ""
	for _, s := range h.Store.LocalSecrets(mailCmds)[0].Secrets {
		if s.Key == "EMAIL_IMAP_HOST" {
			host = s.Value
		}
	}
	if host != "imap.mail.me.com" {
		t.Fatalf("host after the phone's push = %q, want imap.mail.me.com", host)
	}
}
