package node

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// HTTPError is a non-2xx answer from jarvisd. It carries the status and jarvisd's "detail",
// never request headers, so it is safe to print.
type HTTPError struct {
	Method, Path string
	Status       int
	Detail       string
}

func (e *HTTPError) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("%s %s: %d %s", e.Method, e.Path, e.Status, e.Detail)
	}
	return fmt.Sprintf("%s %s: %d", e.Method, e.Path, e.Status)
}

// rawBody is a request body sent as it is, with its content type.
type rawBody struct {
	data        []byte
	contentType string
}

// doJSON sends body (nil for none; a rawBody as it is, anything else as JSON) and decodes a
// JSON answer into out (nil to discard).
func doJSON(ctx context.Context, hc *http.Client, method, rawURL string, hdr map[string]string, body, out any) error {
	var rd io.Reader
	ctype := "application/json"
	switch b := body.(type) {
	case nil:
	case rawBody:
		rd, ctype = bytes.NewReader(b.data), b.contentType
	default:
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", ctype)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode/100 != 2 {
		he := &HTTPError{Method: method, Path: req.URL.Path, Status: resp.StatusCode}
		var d struct {
			Detail any `json:"detail"`
		}
		if json.Unmarshal(raw, &d) == nil && d.Detail != nil {
			he.Detail = fmt.Sprint(d.Detail)
		}
		return he
	}
	if out == nil || len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func joinURL(base, path string) string { return strings.TrimRight(base, "/") + path }

// --- discovery ---

// Services is jarvisd's registry as this node should see it: name -> base URL.
type Services map[string]string

const (
	SvcCommandCenter = "jarvis-command-center"
	SvcAuth          = "jarvis-auth"
	SvcMQTT          = "jarvis-mqtt-broker"
	SvcLogs          = "jarvis-logs"
)

// Discover reads GET {configURL}/services?style=remote&remote_host={host}: the LAN-side URLs,
// with jarvisd's "localhost" rows rewritten to the host the node reached config on. A service
// that isn't listed is an error at the call site, never a fabricated localhost.
func Discover(ctx context.Context, hc *http.Client, configURL string) (Services, error) {
	u, err := url.Parse(configURL)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("bad config URL %q", configURL)
	}
	q := url.Values{"style": {"remote"}, "remote_host": {u.Hostname()}}
	var resp struct {
		Services []struct {
			Name string `json:"name"`
			URL  string `json:"url"`
		} `json:"services"`
	}
	if err := doJSON(ctx, hc, http.MethodGet, joinURL(configURL, "/services?"+q.Encode()), nil, nil, &resp); err != nil {
		var syn *json.SyntaxError
		var typ *json.UnmarshalTypeError
		if errors.As(err, &syn) || errors.As(err, &typ) {
			// A web page (the web app's port) or some other server: say so, not the parse error.
			return nil, fmt.Errorf("discovery: %w", &NotJarvisError{Host: u.Host})
		}
		return nil, fmt.Errorf("discovery: %w", err)
	}
	out := Services{}
	for _, s := range resp.Services {
		if s.Name != "" && s.URL != "" {
			out[s.Name] = s.URL
		}
	}
	return out, nil
}

// Need returns a service URL or an error naming it.
func (s Services) Need(name string) (string, error) {
	if u := s[name]; u != "" {
		return u, nil
	}
	return "", fmt.Errorf("discovery: jarvisd lists no %s", name)
}

// --- node-authenticated command-center client ---

// CC is command-center as a node sees it: every call carries X-API-Key node_id:node_key.
type CC struct {
	BaseURL  string
	Creds    Creds
	HTTP     *http.Client
	Services Services // what discovery listed, when Runner.Run made it
}

func NewCC(baseURL string, c Creds) *CC {
	return &CC{BaseURL: baseURL, Creds: c, HTTP: &http.Client{Timeout: 15 * time.Second}}
}

func (c *CC) do(ctx context.Context, method, path string, body, out any) error {
	return doJSON(ctx, c.HTTP, method, joinURL(c.BaseURL, path), map[string]string{"X-API-Key": c.Creds.APIKey()}, body, out)
}

// WithTimeout is a copy of c whose calls may take up to d (a model's reply outlasts the
// client's 15 s).
func (c *CC) WithTimeout(d time.Duration) *CC {
	slow := *c
	hc := http.Client{}
	if c.HTTP != nil {
		hc = *c.HTTP
	}
	hc.Timeout = d
	slow.HTTP = &hc
	return &slow
}

// Do is one node-authenticated call to command-center: body (nil for none) as JSON, the JSON
// answer into out (nil to discard), a non-2xx as *HTTPError.
func (c *CC) Do(ctx context.Context, method, path string, body, out any) error {
	return c.do(ctx, method, path, body, out)
}

// Runtime is version_info.runtime in every heartbeat from this node core.
const Runtime = "go"

// MQTTCreds is the broker credential CC hands this node. Both empty: connect anonymously
// (jarvisd running without a broker).
type MQTTCreds struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (c *CC) MQTTCredentials(ctx context.Context) (MQTTCreds, error) {
	var m struct {
		Username *string `json:"username"`
		Password *string `json:"password"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v0/node/mqtt-credentials", nil, &m); err != nil {
		return MQTTCreds{}, err
	}
	var out MQTTCreds
	if m.Username != nil {
		out.Username = *m.Username
	}
	if m.Password != nil {
		out.Password = *m.Password
	}
	return out, nil
}

// Beat is what a heartbeat reports about this node.
type Beat struct {
	Version     string
	InstallMode string // version_info.install_mode, e.g. "desktop-agent"
	// NodeKind is "desktop" for the desktop agent (DESIGN §9 Q1); empty leaves it out, as a Pi
	// reports nothing.
	NodeKind string
	// DeviceID is the computer's stable identity (internal/agent/deviceid), so a node enrolled
	// before registration carried it gets it on file. "" leaves it out.
	DeviceID string
	// Name is the node's name from node.json, so a renamed computer's label follows it (#62).
	// "" leaves it out and the registered name stays.
	Name string
	// Capabilities is reported as is, e.g. {"browser_extension": "connected"}. Nil leaves it out.
	Capabilities map[string]any
	// NeedsK2 asks the app to provision the settings key (K2, DESIGN §16): the mobile app then
	// offers "Generate Encryption Key" and relays it through command-center.
	NeedsK2 bool
	// Protocols are the device families this node runs (a Pi's sidecar), so jarvisd picks it for
	// their devices' state and removal. Nil leaves it out; empty reports none.
	Protocols []string
	// Managers are the device managers this node runs, so jarvisd picks it for a manager's
	// devices (their source). Nil leaves it out; empty reports none.
	Managers []string
	// Busy reports is_busy: true, so jarvisd hands this heartbeat no work (pending_update).
	// `jarvis-agent status` sends one: it isn't the running agent and couldn't act on it.
	Busy bool
}

// PendingUpdate is an update a household member asked jarvisd to send this node (the heartbeat
// answer is the dispatch channel). TargetVersion is "" when jarvisd named none.
type PendingUpdate struct {
	TaskID        string
	TargetVersion string
}

// BeatReply is jarvisd's answer to a heartbeat.
type BeatReply struct {
	// PendingUpdate is set once per queued update task.
	PendingUpdate *PendingUpdate
	// ServerVersion is jarvisd's own version, sent to desktop agents (01-no-cli-plan 1.7):
	// they update themselves to it. "" from a jarvisd that predates it.
	ServerVersion string
}

// Heartbeat stamps last_seen and reports what this node is. version_info.install_mode is how
// the app can tell a desktop agent from a Pi, and jarvisd only offers remote updates to
// "tarball" installs (cc/updates.go), so the desktop agent must not claim it.
// version_info.runtime tells a Go node from the Python one (go-pi-node.md §8 Q6). node_kind and
// capabilities (and name) are newer: a jarvisd that predates them ignores them.
func (c *CC) Heartbeat(ctx context.Context, b Beat) error {
	_, err := c.Beat(ctx, b)
	return err
}

// Beat is Heartbeat, returning jarvisd's answer.
func (c *CC) Beat(ctx context.Context, b Beat) (BeatReply, error) {
	body := map[string]any{
		"version_info": map[string]any{"version": b.Version, "install_mode": b.InstallMode, "runtime": Runtime},
		"is_busy":      b.Busy,
		"needs_k2":     b.NeedsK2,
	}
	if b.NodeKind != "" {
		body["node_kind"] = b.NodeKind
	}
	if b.DeviceID != "" {
		body["device_id"] = b.DeviceID
	}
	if b.Name != "" {
		body["name"] = b.Name
	}
	if b.Capabilities != nil {
		body["capabilities"] = b.Capabilities
	}
	if b.Protocols != nil {
		body["protocols"] = b.Protocols
	}
	if b.Managers != nil {
		body["managers"] = b.Managers
	}
	var resp struct {
		PendingUpdate *struct {
			TaskID        string  `json:"task_id"`
			TargetVersion *string `json:"target_version"`
		} `json:"pending_update"`
		ServerVersion string `json:"server_version"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/v0/admin/nodes/heartbeat", body, &resp); err != nil {
		return BeatReply{}, err
	}
	out := BeatReply{ServerVersion: resp.ServerVersion}
	if p := resp.PendingUpdate; p != nil && p.TaskID != "" {
		out.PendingUpdate = &PendingUpdate{TaskID: p.TaskID}
		if p.TargetVersion != nil {
			out.PendingUpdate.TargetVersion = *p.TargetVersion
		}
	}
	return out, nil
}

// ReportUpdateFailed tells jarvisd this node's update task failed (success is confirmed by the
// next heartbeat's version, never reported).
func (c *CC) ReportUpdateFailed(ctx context.Context, taskID, msg string) error {
	return c.do(ctx, http.MethodPost, "/api/v0/nodes/tasks/"+url.PathEscape(taskID)+"/status",
		map[string]any{"state": "failed", "error_message": msg}, nil)
}

// Verify asks CC whether it really issued request id rid to this node (single use).
func (c *CC) Verify(ctx context.Context, rid string) (bool, error) {
	var v struct {
		Valid bool `json:"valid"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/v0/commands/"+url.PathEscape(rid)+"/verify", map[string]any{}, &v); err != nil {
		return false, err
	}
	return v.Valid, nil
}

// VerifyApproval asks CC whether token is a live approval it minted for this node's computer task,
// for the actions digest stands for (single use: a valid answer spends it).
func (c *CC) VerifyApproval(ctx context.Context, token, digest string) (bool, error) {
	var v struct {
		Valid bool `json:"valid"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/v0/computer/approvals/"+url.PathEscape(token)+"/verify", map[string]any{"digest": digest}, &v); err != nil {
		return false, err
	}
	return v.Valid, nil
}

// UploadRecording sends a recording the user stopped on this computer (the status icon, the
// CLI, voice "stop", its 30 minutes) to jarvisd, which keeps it for its owner and learns a
// workflow from it. out is computer_record_stop's output (computer.TraceOutput).
func (c *CC) UploadRecording(ctx context.Context, out map[string]any) error {
	return c.do(ctx, http.MethodPost, "/api/v0/computer/recordings", out, nil)
}

// UploadPlaybackCover sends the cover of the track the node plays, named key, before the
// playback report that names it (docs/agent/PLAYBACK.md P19).
func (c *CC) UploadPlaybackCover(ctx context.Context, key, mime string, data []byte) error {
	return c.do(ctx, http.MethodPut, "/api/v0/node/playback/cover?key="+url.QueryEscape(key), rawBody{data, mime}, nil)
}

// UploadKeyframe sends one click keyframe (crop: its crop) of a recording jarvisd has, a JPEG.
func (c *CC) UploadKeyframe(ctx context.Context, recordingID string, seq int, crop bool, jpeg []byte) error {
	path := "/api/v0/computer/recordings/" + url.PathEscape(recordingID) + "/keyframes/" + strconv.Itoa(seq)
	if crop {
		path += "/crop"
	}
	return c.do(ctx, http.MethodPut, path, rawBody{jpeg, "image/jpeg"}, nil)
}

// uploadTimeout bounds one inbox attachment upload: a 25 MB video over a Pi's Wi-Fi outlasts
// the client's 15 s.
const uploadTimeout = 2 * time.Minute

// UploadInboxAttachment uploads one image or video for an inbox item the node posts next
// (POST /node/inbox-attachment, the raw bytes with their type) and returns its id.
func (c *CC) UploadInboxAttachment(ctx context.Context, mime string, data []byte) (string, error) {
	hc := &http.Client{}
	if c.HTTP != nil {
		copied := *c.HTTP
		hc = &copied
	}
	hc.Timeout = uploadTimeout
	var out struct {
		ID string `json:"id"`
	}
	err := doJSON(ctx, hc, http.MethodPost, joinURL(c.BaseURL, "/api/v0/node/inbox-attachment"),
		map[string]string{"X-API-Key": c.Creds.APIKey()}, rawBody{data, mime}, &out)
	if err == nil && out.ID == "" {
		err = errors.New("inbox attachment: no id in the answer")
	}
	return out.ID, err
}

// PostToolReport answers report_tools.
func (c *CC) PostToolReport(ctx context.Context, rid string, report any) error {
	return c.do(ctx, http.MethodPost, "/api/v0/mobile/node-tool-reports/"+url.PathEscape(rid), report, nil)
}

// PostToolResult answers tool_call: {"output": {...}} on the device-control result sink.
func (c *CC) PostToolResult(ctx context.Context, rid string, output map[string]any) error {
	return c.do(ctx, http.MethodPost, "/api/v0/device-control-results/"+url.PathEscape(rid), map[string]any{"output": output}, nil)
}

// ErrSignedOut: jarvisd no longer accepts this node's key. The node was signed out (from the web
// app's Add-ons, the status icon, or removed by an admin), so its credentials are worthless
// (decision 2026-10-14).
var ErrSignedOut = errors.New("this computer was signed out of Jarvis Automation")

// PostAmbientResult answers measure_ambient_noise on this node's measurement sink.
func (c *CC) PostAmbientResult(ctx context.Context, rid string, payload map[string]any) error {
	return c.do(ctx, http.MethodPost, "/api/v0/nodes/"+url.PathEscape(c.Creds.NodeID)+"/ambient-noise-measurements/"+url.PathEscape(rid)+"/result", payload, nil)
}

// PostBluetoothScanResult answers a bluetooth-scan request: {"devices": [...]} or, failed,
// {"devices": [], "error": "..."}.
func (c *CC) PostBluetoothScanResult(ctx context.Context, rid string, body map[string]any) error {
	return c.do(ctx, http.MethodPost, "/api/v0/nodes/"+url.PathEscape(c.Creds.NodeID)+"/bluetooth-scan/"+url.PathEscape(rid)+"/results", body, nil)
}

// PostBluetoothPairResult answers a bluetooth-pair request: {"success", "device_name"|"error"}.
func (c *CC) PostBluetoothPairResult(ctx context.Context, rid string, body map[string]any) error {
	return c.do(ctx, http.MethodPost, "/api/v0/nodes/"+url.PathEscape(c.Creds.NodeID)+"/bluetooth/pair/"+url.PathEscape(rid)+"/results", body, nil)
}

// PostBluetoothScanProgress tells jarvisd a bluetooth-scan request is still running:
// {"progress": "scanning", "devices": [... found so far]}. A jarvisd older than the route 404s.
func (c *CC) PostBluetoothScanProgress(ctx context.Context, rid string, body map[string]any) error {
	return c.do(ctx, http.MethodPost, "/api/v0/nodes/"+url.PathEscape(c.Creds.NodeID)+"/bluetooth-scan/"+url.PathEscape(rid)+"/progress", body, nil)
}

// PostBluetoothPairProgress tells jarvisd what a bluetooth-pair request is doing:
// {"progress": "pairing" | "connecting" | "audio" ...}.
func (c *CC) PostBluetoothPairProgress(ctx context.Context, rid string, body map[string]any) error {
	return c.do(ctx, http.MethodPost, "/api/v0/nodes/"+url.PathEscape(c.Creds.NodeID)+"/bluetooth/pair/"+url.PathEscape(rid)+"/progress", body, nil)
}

// Revoked reports whether err is jarvisd refusing this node's key: 401 (an unknown, deactivated
// or deleted node) or 403. Not a network error and not a 5xx: those are retried, never a reason
// to drop credentials.
func Revoked(err error) bool {
	var he *HTTPError
	return errors.As(err, &he) && (he.Status == http.StatusUnauthorized || he.Status == http.StatusForbidden)
}

// PutPublicKey registers the node's X25519 public key (raw 32 bytes) with jarvisd, which pins
// it on first sight: the same key again is 200, a different one 409 until the node is enrolled
// again (docs/SETUP-PARITY.md, Q1 b).
func (c *CC) PutPublicKey(ctx context.Context, pub []byte) error {
	return c.do(ctx, http.MethodPut, "/api/v0/node/public-key", map[string]any{"public_key": base64.StdEncoding.EncodeToString(pub)}, nil)
}

// SignOut asks jarvisd to remove this node, with its own key. A key jarvisd already refuses
// counts as done.
func (c *CC) SignOut(ctx context.Context) error {
	if err := c.do(ctx, http.MethodPost, "/api/v0/node/sign-out", map[string]any{}, nil); err != nil && !Revoked(err) {
		return err
	}
	return nil
}
