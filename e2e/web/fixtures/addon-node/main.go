// addon-node is a disposable device with one add-on, "Email", for the browser suite. The part under
// test is real: the node key, the sealed writes, the settings store and the Secrets page's answers
// are the agent's own (internal/agent/nodesettings), over the real gateway and MQTT. Only the
// add-on is a stand-in: its mail server takes one password, "right-password".
package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"github.com/alexberardi/jarvis-server/internal/agent/nodesettings"
)

const addon = "email"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type api struct{ url, id, key string }

func (a api) Do(ctx context.Context, method, path string, body, out any) error {
	var b io.Reader
	if body != nil {
		j, err := json.Marshal(body)
		if err != nil {
			return err
		}
		b = bytes.NewReader(j)
	}
	r, err := http.NewRequestWithContext(ctx, method, a.url+path, b)
	if err != nil {
		return err
	}
	r.Header.Set("X-API-Key", a.id+":"+a.key)
	r.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("fixture %s %s: HTTP %d", method, path, resp.StatusCode)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// music is the add-on with its own OAuth provider (A15), when the config names one: the page's
// browser signs in and seals the tokens here; its check passes once the person's token is kept.
const music = "music"

// mailbox is the add-on: which fields it has follows the provider picked, as the Email package's do.
type mailbox struct {
	store *nodesettings.Store
	oauth string // the stub provider's base URL; "" for no Music add-on
}

func (m mailbox) PackageSetup(_ context.Context, pkg string, uid *int64, draft map[string]string, _ bool) (nodesettings.PackageSetup, error) {
	if pkg == music {
		id := nodesettings.SetupField{SecretSpec: nodesettings.SecretSpec{Key: "MUSIC_CLIENT_ID", Scope: "integration", FriendlyName: "Music Client ID", ValueType: "string"}}
		return nodesettings.PackageSetup{Fields: []nodesettings.SetupField{id}, Example: "play some music",
			OwnSignIns: []map[string]any{{"type": "oauth", "provider": music, "friendly_name": "Music", "client_id": "e2e-client",
				"keys": []string{"access_token", "refresh_token"}, "authorize_url": m.oauth + "/authorize", "exchange_url": m.oauth + "/token",
				"scopes": []string{"play"}, "supports_pkce": true, "browser": true,
				"signed_in": m.store.Secret("MUSIC_REFRESH_TOKEN", "user", uid) != ""}}}, nil
	}
	f := func(key, name, help string) nodesettings.SetupField {
		return nodesettings.SetupField{SecretSpec: nodesettings.SecretSpec{Key: key, Scope: "user", FriendlyName: name, Description: help, ValueType: "string"}}
	}
	provider := f("EMAIL_PROVIDER", "Provider", "Where your mail is")
	provider.EnumValues = []string{"gmail", "imap"}
	d := nodesettings.PackageSetup{Fields: []nodesettings.SetupField{provider}, Example: "check my email",
		SetupGuide: json.RawMessage(`"Make an **app password** in your account's security settings."`)}
	picked, drafted := draft["EMAIL_PROVIDER"]
	if !drafted {
		picked = m.store.Secret("EMAIL_PROVIDER", "user", uid)
	}
	if picked == "imap" {
		password := f("IMAP_PASSWORD", "Mail password", "An app password, not your usual one")
		password.IsSensitive, password.Required = true, true
		folder := f("MAIL_FOLDER", "Folder", "Which folder Jarvis reads")
		folder.Options = []nodesettings.Option{{Value: "INBOX", Label: "Inbox"}, {Value: "f7", Label: "Family"}}
		d.Fields = append(d.Fields, f("IMAP_USERNAME", "Email address", ""), f("IMAP_HOST", "Mail server", ""), password, folder)
	}
	return d, nil
}

func (m mailbox) PackageCheck(_ context.Context, pkg string, uid *int64) (nodesettings.CheckResult, error) {
	if pkg == music {
		if m.store.Secret("MUSIC_REFRESH_TOKEN", "user", uid) == "e2e-refresh-token" {
			return nodesettings.CheckResult{State: nodesettings.CheckReady}, nil
		}
		return nodesettings.CheckResult{State: nodesettings.CheckFailed, Message: "Sign in to Music first."}, nil
	}
	if m.store.Secret("EMAIL_PROVIDER", "user", uid) == "imap" && m.store.Secret("IMAP_PASSWORD", "user", uid) == "right-password" {
		return nodesettings.CheckResult{State: nodesettings.CheckReady}, nil
	}
	return nodesettings.CheckResult{State: nodesettings.CheckFailed, Message: "The mail server refused the sign-in. Check the address and the app password."}, nil
}

func run() error {
	var cfg struct {
		URL, Broker, ID, Key, Dir string
		Installed                 bool
		// Gmail is what the add-on asks of Google once Gmail is picked; none unless given.
		Gmail []string
		// OAuth is a stub provider's base URL: with it, the Music add-on is installed too.
		OAuth string
	}
	if err := json.Unmarshal([]byte(os.Getenv("ADDON_NODE_CONFIG")), &cfg); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cc := api{cfg.URL, cfg.ID, cfg.Key}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	store, err := nodesettings.OpenStore(cfg.Dir, cfg.ID)
	if err != nil {
		return err
	}
	if err := cc.Do(ctx, "PUT", "/api/v0/node/public-key", map[string]any{"public_key": base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())}, nil); err != nil {
		return err
	}
	var installed atomic.Bool
	installed.Store(cfg.Installed)
	box := mailbox{store, cfg.OAuth}
	h := &nodesettings.Handler{NodeID: cfg.ID, API: cc, Store: store, NodeKey: key, Log: log}
	// The agent's sidecar exchanges a sealed sign-in's code at the package's own token URL and hands
	// the tokens to its store_auth_values; Music keeps them per person.
	h.SignIn = func(ctx context.Context, pkg, provider string, values map[string]string, uid int64) error {
		if pkg != music || provider != music || cfg.OAuth == "" {
			return fmt.Errorf("nothing in %s signs in with %s", pkg, provider)
		}
		form := url.Values{"grant_type": {"authorization_code"}, "client_id": {"e2e-client"}, "code": {values["code"]},
			"code_verifier": {values["code_verifier"]}, "redirect_uri": {values["redirect_uri"]}}
		r, err := http.NewRequestWithContext(ctx, "POST", cfg.OAuth+"/token", strings.NewReader(form.Encode()))
		if err != nil {
			return err
		}
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		var tok struct {
			RefreshToken string `json:"refresh_token"`
		}
		if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&tok) != nil || tok.RefreshToken == "" {
			return fmt.Errorf("Music refused the sign-in (%d)", resp.StatusCode)
		}
		return store.SetSecret("MUSIC_REFRESH_TOKEN", tok.RefreshToken, "user", "string", &uid)
	}
	h.PackageFields = func(ctx context.Context, pkg string, uid *int64, draft map[string]string) ([]nodesettings.SecretSpec, error) {
		d, err := box.PackageSetup(ctx, pkg, uid, draft, true)
		var out []nodesettings.SecretSpec
		for _, f := range d.Fields {
			out = append(out, f.SecretSpec)
		}
		return out, err
	}
	h.SecretsChanged = func() {
		if len(cfg.Gmail) > 0 {
			if err := cc.Do(ctx, "PUT", "/api/v0/node/provider-scopes", map[string]any{"packages": map[string]any{addon: map[string]any{"google": cfg.Gmail}}}, nil); err != nil {
				log.Error("scopes not reported", "err", err)
			}
		}
	}
	setup := &nodesettings.Setup{Handler: h, Source: box, Log: log, Manifest: func(pkg string) (string, []nodesettings.SignIn, bool) {
		if pkg == music {
			return "Music", nil, cfg.OAuth != ""
		}
		return "Email", []nodesettings.SignIn{{Provider: "google", Setting: &nodesettings.SignInSetting{Key: "EMAIL_PROVIDER", Value: "gmail"}}}, pkg == addon && installed.Load()
	}}

	var creds struct{ Username, Password string }
	if err := cc.Do(ctx, "GET", "/api/v0/node/mqtt-credentials", nil, &creds); err != nil {
		return err
	}
	c := mqtt.NewClient(mqtt.NewClientOptions().AddBroker("tcp://" + cfg.Broker).SetClientID("jarvis-node-" + cfg.ID).
		SetUsername(creds.Username).SetPassword(creds.Password).SetCleanSession(true).SetConnectTimeout(10 * time.Second))
	if t := c.Connect(); !t.WaitTimeout(10*time.Second) || t.Error() != nil {
		return fmt.Errorf("fixture MQTT connect: %v", t.Error())
	}
	defer c.Disconnect(100)
	prefix := "jarvis/nodes/" + cfg.ID + "/"
	// packages plays the agent's install and uninstall: jarvisd verifies the request, then hears how it went.
	packages := func(op string, payload []byte) error {
		var p struct {
			RequestID string `json:"request_id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return err
		}
		if err := cc.Do(ctx, "GET", "/api/v0/nodes/"+cfg.ID+"/package-install/"+p.RequestID+"/verify", nil, nil); err != nil {
			return err
		}
		if op == "package-uninstall" {
			for _, k := range []string{"EMAIL_PROVIDER", "IMAP_USERNAME", "IMAP_HOST", "IMAP_PASSWORD", "MAIL_FOLDER"} {
				if err := store.ForgetSecret(k); err != nil {
					return err
				}
			}
		}
		installed.Store(op == "package-install")
		return cc.Do(ctx, "POST", "/api/v0/nodes/"+cfg.ID+"/package-install/"+p.RequestID+"/results", map[string]any{"success": true}, nil)
	}
	tools := func(payload []byte) error {
		var commands []struct {
			Command string `json:"command"`
			Details struct {
				ReplyTo string `json:"reply_request_id"`
			} `json:"details"`
		}
		if json.Unmarshal(payload, &commands) != nil || len(commands) != 1 || commands[0].Details.ReplyTo == "" {
			return nil
		}
		list := []any{}
		if installed.Load() {
			list = append(list, map[string]any{"name": addon, "title": "Email", "version": "1.0.0", "health": "ok"})
		}
		if cfg.OAuth != "" {
			list = append(list, map[string]any{"name": music, "title": "Music", "version": "1.0.0", "health": "ok"})
		}
		return cc.Do(ctx, "POST", "/api/v0/mobile/node-tool-reports/"+commands[0].Details.ReplyTo,
			map[string]any{"client_tools": []any{}, "available_commands": []any{}, "installed_packages": list}, nil)
	}
	t := c.Subscribe(prefix+"#", 1, func(c mqtt.Client, msg mqtt.Message) {
		topic, payload := msg.Topic(), msg.Payload()
		go func() { // paho delivers one at a time, and these call jarvisd
			var err error
			switch sub := strings.TrimPrefix(topic, prefix); sub {
			case "setup/describe", "setup/check":
				if to, body := setup.Handle(ctx, topic, payload); to != "" {
					c.Publish(to, 1, false, body)
				}
			case "config/push":
				h.ConfigPush(ctx)
			case "package-install", "package-uninstall":
				err = packages(sub, payload)
			case "commands":
				err = tools(payload)
			}
			if err != nil {
				log.Error("not answered", "topic", topic, "err", err)
			}
		}()
	})
	if !t.WaitTimeout(10*time.Second) || t.Error() != nil {
		return fmt.Errorf("fixture MQTT subscribe: %v", t.Error())
	}
	beat := func() error {
		return cc.Do(ctx, "POST", "/api/v0/admin/nodes/heartbeat", map[string]any{"node_kind": "desktop"}, nil)
	}
	if err := beat(); err != nil {
		return err
	}
	fmt.Println("ready")
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := beat(); err != nil {
				return err
			}
		}
	}
}
