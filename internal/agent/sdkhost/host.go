// Package sdkhost is the Go side of the SDK backends the Pi's built-in commands reach through
// the sidecar (docs/agent/go-pi-node.md §5.2): it answers the child's llm.*, cc.*, timer.*,
// audio.*, alerts.*, inbox.* and signals.* requests. Command-center calls go out as this
// node, with the key the agent holds; the child never sees it.
package sdkhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/alexberardi/jarvis-server/internal/agent/music"
	"github.com/alexberardi/jarvis-server/internal/agent/node"
	"github.com/alexberardi/jarvis-server/internal/agent/timers"
)

// Host answers the backends. A nil part answers its methods with an error (the command gets
// the SDK's safe default).
type Host struct {
	Timers *timers.Service
	Alerts *Alerts
	Audio  *Audio
	// Say queues text for the speaker and returns at once (audio.speak, a timer's expiry): a
	// command may speak mid-turn, while the voice pipeline is waiting for it. False: not queued.
	Say func(text string) bool
	// Music, when set, takes the speaker over for a music command's "play" (BeforeCall).
	Music *music.Ducker
	Log   *slog.Logger
	// Only, when set, are the backend families this node serves (sidecar.Subset): a package's
	// other calls keep the SDK's defaults instead of failing here.
	Only []string
	// DirectDevices, when set, are the household's direct devices this node caches
	// (devices.Registry.Cached): devices.list, for the Python node's DirectDeviceService.
	DirectDevices func() any
	// TilesChanged, when set, hears a package's tiles_changed (tiles.changed): its command's
	// board tiles may show something new (docs/PACKAGE-TILES.md P9).
	TilesChanged func(command string)
	// DeviceChanged, when set, hears a package's device_state_changed (devices.changed): the
	// device's state changed, so a charted sensor is recorded at once (docs/CHART-TILES.md C3).
	DeviceChanged func(entityID string)

	cc   atomic.Pointer[node.CC]
	info nodeInfo // node.info's answer, per server
}

// DesktopBackends are the families a desktop node serves: what goes to command-center and the
// alert queue. It has no timers and no volume of its own.
var DesktopBackends = []string{"llm", "cc", "inbox", "signals", "alerts", "node", "devices", "tiles", "oauth"}

// Backends is sidecar.Subset.
func (h *Host) Backends() []string { return h.Only }

// BeforeCall is the sidecar's takeover hook (sidecar.Takeover): before a music command's
// "play" runs, the other players stop (N:utils/command_execution_service.py
// _maybe_take_over_music). It never fails the call.
func (h *Host) BeforeCall(ctx context.Context, command, declared string, args map[string]any) {
	if h.Music != nil {
		h.Music.BeforeCall(ctx, music.TakeoverBinary(command, declared), args)
	}
}

// SetCC is the node's command-center client, once the agent is connected.
func (h *Host) SetCC(cc *node.CC) { h.cc.Store(cc) }

func (h *Host) log() *slog.Logger {
	if h.Log == nil {
		return slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return h.Log
}

// errNoCC: not connected to command-center yet.
var errNoCC = errors.New("not connected to command-center")

// llmTimeout bounds a command's LLM call, which holds up its voice turn.
const llmTimeout = 60 * time.Second

// channelTurnTimeout bounds a channel daemon's message, which jarvisd holds open for the whole
// chat turn (3 minutes there: docs/CHANNELS.md); the node client's own limit is 15 s.
const channelTurnTimeout = 3*time.Minute + 30*time.Second

// postTimeout is how long a cc.post to path may take (0: the node client's limit).
func postTimeout(path string) time.Duration {
	if strings.HasPrefix(path, "/api/v0/node/channels/") && strings.HasSuffix(path, "/message") {
		return channelTurnTimeout
	}
	return 0
}

type params struct {
	Prompt  string          `json:"prompt"`
	Path    string          `json:"path"`
	JSON    json.RawMessage `json:"json"`
	Seconds *float64        `json:"seconds"`
	Label   *string         `json:"label"`
	TimerID string          `json:"timer_id"`
	Percent *float64        `json:"percent"`
	Delta   *float64        `json:"delta"`
	Muted   bool            `json:"muted"`
	Text    string          `json:"text"`
	// oauth.token
	Provider string   `json:"provider"`
	IDs      []string `json:"ids"`
	// devices.changed
	EntityID string          `json:"entity_id"`
	Payload  json.RawMessage `json:"payload"`

	// inbox.post
	CommandName            string          `json:"command_name"`
	Title                  string          `json:"title"`
	Summary                string          `json:"summary"`
	Body                   string          `json:"body"`
	Category               string          `json:"category"`
	Metadata               json.RawMessage `json:"metadata"`
	UserID                 json.RawMessage `json:"user_id"`
	CreatePushNotification bool            `json:"create_push_notification"`
	TargetType             string          `json:"target_type"`
	// The files the sidecar wrote or the package named, uploaded before the item.
	Attachments []struct {
		Path     string `json:"path"`
		Mime     string `json:"mime"`
		Filename string `json:"filename"`
	} `json:"attachments"`
}

// rejection is the inbox tag for jarvisd refusing an attachment or an item that references
// them (N:services/inbox_backend.py): 413 too large, 415 a type it won't show, 422 bad ids.
// PostInbox is JarvisInbox.post for a Go command: one inbox item (title, summary, body,
// category, metadata, user_id, create_push_notification, target_type) to jarvisd, and N:'s
// result tag: "ok", "no_cc_url", "invalid" or "http_error".
func PostInbox(ctx context.Context, cc *node.CC, item map[string]any, command string, log *slog.Logger) string {
	if t, _ := item["title"].(string); strings.TrimSpace(t) == "" {
		return "invalid"
	}
	if cc == nil {
		return "no_cc_url"
	}
	return postInbox(ctx, cc, item, false, command, log)
}

func postInbox(ctx context.Context, cc *node.CC, body map[string]any, attachments bool, command string, log *slog.Logger) string {
	var resp struct {
		Sent bool `json:"sent"`
	}
	if err := cc.Do(ctx, http.MethodPost, "/api/v0/node/inbox-item", body, &resp); err != nil {
		log.Warn("sdkhost: inbox post failed", "command", command, "err", err)
		if attachments {
			return rejection(err)
		}
		return "http_error"
	}
	if !resp.Sent {
		log.Warn("sdkhost: inbox post accepted but not delivered", "command", command)
		return "http_error"
	}
	return "ok"
}

func rejection(err error) string {
	var he *node.HTTPError
	if errors.As(err, &he) {
		switch he.Status {
		case http.StatusRequestEntityTooLarge:
			return "attachment_too_large"
		case http.StatusUnsupportedMediaType:
			return "attachment_type"
		case http.StatusUnprocessableEntity:
			return "invalid"
		}
	}
	return "http_error"
}

// Answer serves one request (sidecar.Host).
func (h *Host) Answer(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	var p params
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
	}
	family, _, _ := strings.Cut(method, ".")
	switch family {
	case "llm", "cc", "inbox", "signals", "oauth":
		if method == "cc.request" {
			return h.ccRequest(ctx, raw)
		}
		return h.commandCenter(ctx, method, p)
	case "timer":
		if h.Timers == nil {
			return nil, errors.New("no timers on this node")
		}
		return h.timer(method, p)
	case "alerts":
		if h.Alerts == nil {
			return nil, errors.New("no alert queue on this node")
		}
		return h.alerts(method, p)
	case "audio":
		return h.audio(ctx, method, p)
	case "node":
		return h.node(ctx, method)
	case "devices":
		return h.devices(method, p)
	case "tiles":
		if method != "tiles.changed" || p.CommandName == "" {
			return nil, fmt.Errorf("unknown method %q", method)
		}
		if h.TilesChanged != nil {
			h.TilesChanged(p.CommandName)
		}
		return nil, nil
	}
	return nil, fmt.Errorf("unknown method %q", method)
}

func (h *Host) timer(method string, p params) (any, error) {
	t := h.Timers
	switch method {
	case "timer.set":
		if p.Seconds == nil {
			return nil, errors.New("timer.set without seconds")
		}
		return t.Set(int(*p.Seconds), p.Label)
	case "timer.cancel":
		return t.Cancel(p.TimerID), nil
	case "timer.list_active":
		return t.Active(), nil
	case "timer.get":
		if g := t.Get(p.TimerID); g != nil {
			return g, nil
		}
		return nil, nil
	case "timer.find_by_label":
		if p.Label == nil {
			return nil, nil
		}
		if id := t.FindByLabel(*p.Label); id != "" {
			return id, nil
		}
		return nil, nil
	case "timer.clear_all":
		return t.ClearAll(), nil
	}
	return nil, fmt.Errorf("unknown method %q", method)
}

func wire(list []Alert) []map[string]any {
	out := []map[string]any{}
	for _, a := range list {
		out = append(out, a.wire())
	}
	return out
}

func (h *Host) alerts(method string, p params) (any, error) {
	q := h.Alerts
	switch method {
	case "alerts.pending":
		return wire(q.Pending()), nil
	case "alerts.flush":
		return wire(q.Flush()), nil
	case "alerts.remove":
		return q.Remove(p.IDs), nil
	case "alerts.count":
		return q.Count(), nil
	}
	return nil, fmt.Errorf("unknown method %q", method)
}

func (h *Host) audio(ctx context.Context, method string, p params) (any, error) {
	if method == "audio.speak" {
		if h.Say == nil || strings.TrimSpace(p.Text) == "" {
			return false, nil
		}
		return h.Say(p.Text), nil
	}
	a := h.Audio
	if a == nil {
		return nil, errors.New("no volume control on this node")
	}
	switch method {
	case "audio.set_volume_percent":
		if p.Percent == nil {
			return nil, errors.New("set_volume_percent without a percent")
		}
		return a.SetVolume(ctx, int(*p.Percent)), nil
	case "audio.adjust_volume_percent":
		if p.Delta == nil {
			return nil, errors.New("adjust_volume_percent without a delta")
		}
		pct, err := a.Adjust(ctx, int(*p.Delta))
		if err != nil {
			return nil, err
		}
		return pct, nil
	case "audio.set_muted":
		return a.SetMuted(ctx, p.Muted), nil
	}
	return nil, fmt.Errorf("unknown method %q", method)
}

var providerName = regexp.MustCompile(`^[a-z]+$`)

// providerToken is get_access_token_info for a package: the provider's access token for user
// (theirs, or the household's shared sign-in) from jarvisd, as {"token", "account"}; nil when
// not signed in, expired, not shared with them, or no user. The token is never logged.
func (h *Host) providerToken(ctx context.Context, cc *node.CC, p params) (any, error) {
	uid, err := strconv.ParseInt(string(p.UserID), 10, 64)
	if !providerName.MatchString(p.Provider) || err != nil || uid <= 0 {
		return nil, nil
	}
	if cc == nil {
		return nil, errNoCC
	}
	var out struct {
		AccessToken string `json:"access_token"`
		Account     string `json:"account"`
	}
	if err := cc.Do(ctx, http.MethodGet, "/api/v0/node/provider-token/"+p.Provider+"?user_id="+strconv.FormatInt(uid, 10), nil, &out); err != nil {
		var he *node.HTTPError
		if errors.As(err, &he) && (he.Status == http.StatusNotFound || he.Status == http.StatusConflict || he.Status == http.StatusForbidden) {
			h.log().Info("sdkhost: no provider token", "provider", p.Provider, "status", he.Status)
			return nil, nil
		}
		return nil, err
	}
	if out.AccessToken == "" {
		return nil, nil
	}
	h.log().Info("sdkhost: provider token", "provider", p.Provider, "account", out.Account)
	return map[string]string{"token": out.AccessToken, "account": out.Account}, nil
}

// nodePath is a cc.post path made absolute and clean; only the node plugin API
// (/api/v0/node/...) is reachable, as the commands use it.
func nodePath(p string) (string, error) {
	clean := path.Clean("/" + strings.TrimLeft(p, "/"))
	if !strings.HasPrefix(clean, "/api/v0/node/") || strings.ContainsAny(clean, "?#") {
		return "", fmt.Errorf("cc.post is limited to /api/v0/node/ paths, not %q", p)
	}
	return clean, nil
}

func (h *Host) commandCenter(ctx context.Context, method string, p params) (any, error) {
	cc := h.cc.Load()
	switch method {
	case "llm.chat_text":
		if cc == nil {
			return nil, errNoCC
		}
		slow := cc.WithTimeout(llmTimeout) // the node client's 15 s limit is short for a model's reply
		// As N:JarvisCommandCenterClient.chat_text: the prompt as one system message.
		var resp struct {
			Content *string `json:"content"`
		}
		body := map[string]any{"messages": []map[string]string{{"role": "system", "content": p.Prompt}},
			"model": "live", "temperature": 0}
		if err := slow.Do(ctx, http.MethodPost, "/api/v0/node/llm/chat", body, &resp); err != nil {
			return nil, err
		}
		if resp.Content == nil {
			return nil, nil
		}
		return *resp.Content, nil
	case "cc.post":
		pth, err := nodePath(p.Path)
		if err != nil {
			return nil, err
		}
		if cc == nil {
			return nil, errNoCC
		}
		var out any
		body := p.JSON
		if len(body) == 0 {
			body = json.RawMessage("{}")
		}
		if d := postTimeout(pth); d > 0 {
			cc = cc.WithTimeout(d)
		}
		if err := cc.Do(ctx, http.MethodPost, pth, body, &out); err != nil {
			return nil, err
		}
		return out, nil
	case "inbox.post":
		// The tags of N:services/inbox_backend.py.
		if strings.TrimSpace(p.Title) == "" {
			return "invalid", nil
		}
		if cc == nil {
			return "no_cc_url", nil
		}
		body := map[string]any{"title": p.Title, "summary": p.Summary, "body": p.Body, "category": p.Category,
			"metadata": p.Metadata, "user_id": p.UserID, "create_push_notification": p.CreatePushNotification,
			"target_type": p.TargetType}
		if len(p.Metadata) == 0 {
			body["metadata"] = nil
		}
		if len(p.UserID) == 0 {
			body["user_id"] = nil
		}
		if len(p.Attachments) > 0 {
			ids := []string{}
			for _, a := range p.Attachments {
				data, err := os.ReadFile(a.Path)
				if err != nil {
					h.log().Warn("sdkhost: inbox attachment unreadable", "command", p.CommandName, "file", a.Filename, "err", err)
					return "invalid", nil
				}
				id, err := cc.UploadInboxAttachment(ctx, a.Mime, data)
				if err != nil {
					h.log().Warn("sdkhost: inbox attachment not uploaded", "command", p.CommandName, "file", a.Filename, "err", err)
					return rejection(err), nil
				}
				ids = append(ids, id)
			}
			body["attachment_ids"] = ids
		}
		return postInbox(ctx, cc, body, len(p.Attachments) > 0, p.CommandName, h.log()), nil
	case "oauth.token":
		return h.providerToken(ctx, cc, p)
	case "signals.emit":
		if cc == nil {
			return "no_cc_url", nil
		}
		if len(p.Payload) == 0 {
			return "invalid", nil
		}
		if err := cc.Do(ctx, http.MethodPost, "/api/v0/signals", p.Payload, nil); err != nil {
			h.log().Warn("sdkhost: signal emit failed", "err", err)
			return "http_error", nil
		}
		return "ok", nil
	}
	return nil, fmt.Errorf("unknown method %q", method)
}
