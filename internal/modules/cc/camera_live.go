package cc

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera"
	"github.com/alexberardi/jarvis-server/internal/platform/db"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// Live camera view (docs/cc/camera-link.md, door D25): the mobile app's existing camera routes
// (jarvis-node-mobile cameraApi.ts) start an RTSP → HLS stream on demand. Nothing runs until a
// member opens a camera, and a stream closes on stop or after liveIdle with no HLS request
// (camera-link D1: dormant unless used).

const liveIdle = 30 * time.Second

type liveEntry struct {
	household, device string
	live              *camera.Live

	mu     sync.Mutex
	extend *time.Timer // a package camera's next keep-alive (camera-link task 10)
	ended  bool
}

// end is the stream's onEnd: no more keep-alives.
func (e *liveEntry) end() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ended = true
	if e.extend != nil {
		e.extend.Stop()
	}
}

// camLives is the set of streams being watched; the zero value is ready.
type camLives struct {
	mu       sync.Mutex
	byName   map[string]*liveEntry
	byDevice map[string]string
	peers    map[string]*peerEntry // WebRTC sessions, by WHEP session id
	webrtc   map[string]bool       // devices found to stream only over WebRTC
	gates    map[string]*camGate
}

// gate is the device's camGate.
func (c *camLives) gate(dev string) *camGate {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gates == nil {
		c.gates = map[string]*camGate{}
	}
	if c.gates[dev] == nil {
		c.gates[dev] = &camGate{kick: make(chan struct{}, 1)}
	}
	return c.gates[dev]
}

func (c *camLives) isWebRTCOnly(dev string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.webrtc[dev]
}

func (c *camLives) markWebRTCOnly(dev string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.webrtc == nil {
		c.webrtc = map[string]bool{}
	}
	c.webrtc[dev] = true
}

// peerEntry is one WHEP session: whose it is and the peer.
type peerEntry struct {
	household string
	peer      *camera.Peer
}

func (c *camLives) streaming(device string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.byDevice[device]
	return ok
}

func (c *camLives) get(name string) *liveEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.byName[name]
}

func (c *camLives) remove(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.byName[name]; e != nil {
		delete(c.byName, name)
		if c.byDevice[e.device] == name {
			delete(c.byDevice, e.device)
		}
	}
}

// Package cameras (camera-link task 10): a camera with no stored stream asks the node that owns
// it, whose device family returns a short-lived URL (SDK get_live_stream). The URL is kept in
// memory only, never stored or logged, and extended before it expires while someone watches.
var (
	cameraStreamWait = 20 * time.Second // the family calls its cloud (Nest: GenerateRtspStream)
	cameraExtendLead = time.Minute      // extend this long before expires_at
)

// liveSource is where a stream comes from: its URL and, for a package camera, how to keep it.
type liveSource struct {
	url       string // RTSP; empty for a WebRTC-only camera
	sub       string // the camera's low-resolution RTSP stream, when the family gives one (porch watch)
	webrtc    bool   // the camera streams only over WebRTC (camera-webrtc W5): jarvisd offers, the node answers
	expires   time.Time
	extension map[string]any
	node      string
	dev       *deviceRow
}

// errNoCameraStream is a WebRTC-only camera whose family returned no answer; errCameraNodeTimeout,
// a node that didn't answer the offer in time.
var (
	errNoCameraStream    = errors.New("no stream")
	errCameraNodeTimeout = errors.New(errNodeTimeout)
)

func (m *Module) handleStartCameraStream(w http.ResponseWriter, r *http.Request, a provAuth) {
	if name, ok := m.openLive(w, r, a); ok {
		writeStreamStarted(w, name)
	}
}

// openLive is the camera's running stream, started if none is: the stream name, or false with
// the error answer written. Viewers of either kind (HLS, WebRTC) share it.
func (m *Module) openLive(w http.ResponseWriter, r *http.Request, a provAuth) (string, bool) {
	ctx := r.Context()
	hh, dev := r.PathValue("household_id"), r.PathValue("device_id")
	if err := m.householdAccess(ctx, a, hh); err != nil {
		m.writeErr(w, err)
		return "", false
	}
	name, err := m.startLive(ctx, hh, dev)
	if err != nil {
		m.writeErr(w, err)
		return "", false
	}
	return name, true
}

// startLive is the household camera's running stream, started if none is: its name, or an
// error (a fail() answer for the app, else an internal error). Live view and porch-feed share it;
// ctx bounds only the start.
func (m *Module) startLive(ctx context.Context, hh, dev string) (string, error) {
	var enc sql.NullString
	err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT s.rtsp_url_enc FROM cc_devices d
		LEFT JOIN cc_camera_streams s ON s.device_id = d.id
		WHERE d.id = ? AND d.household_id = ? AND d.domain = 'camera'`, dev, hh).Scan(&enc)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fail(http.StatusNotFound, "Camera not found")
	}
	if err != nil {
		return "", err
	}

	c := &m.cams
	g := c.gate(dev)
	g.opening.Lock()
	defer g.opening.Unlock()
	c.mu.Lock()
	if name, ok := c.byDevice[dev]; ok { // a second viewer shares the stream
		c.mu.Unlock()
		return name, nil
	}
	c.mu.Unlock()

	// A watched camera (porch watch): its sub-stream connection closes before this one opens,
	// and may reopen when this stream ends.
	resume := g.stepAside() // once only: onEnd's call and this one are the same
	started := false
	defer func() {
		if !started {
			resume()
		}
	}()
	w := m.porch.watcher(dev)

	var src liveSource
	if enc.Valid {
		if src.url, err = m.smart.cipher.decrypt(enc.String); err != nil {
			return "", err
		}
	} else if held, ok := w.mainURL(); ok { // the watch holds it: no node lookup (~2.6 s)
		src = held
	} else if src, err = m.packageStream(ctx, hh, dev); err != nil {
		return "", err
	}

	name := randomStreamName()
	e := &liveEntry{household: hh, device: dev}
	onEnd := func() { e.end(); c.remove(name); resume() }
	var live *camera.Live
	if src.webrtc {
		live, err = camera.StartLiveWebRTC(func(offer string) (string, error) {
			res, ok := m.askCameraStream(ctx, src.node, src.dev, map[string]any{"offer_sdp": offer})
			if !ok {
				return "", errCameraNodeTimeout
			}
			if e, _ := res["error"].(string); e != "" {
				return "", errors.New(e)
			}
			answer, next := parseWebRTCStream(res)
			if answer == "" {
				return "", errNoCameraStream
			}
			src.expires, src.extension = next.expires, next.extension
			return answer, nil
		}, liveIdle, m.deps.Log, onEnd)
		if errors.Is(err, errNoCameraStream) {
			return "", fail(http.StatusNotImplemented, "This camera has no local stream")
		}
		if errors.Is(err, errCameraNodeTimeout) {
			return "", fail(http.StatusGatewayTimeout, errNodeTimeout)
		}
	} else {
		live, err = camera.StartLive(src.url, liveIdle, m.deps.Log, onEnd)
	}
	if errors.Is(err, camera.ErrUnreachable) {
		return "", fail(http.StatusGatewayTimeout, "The camera didn't answer. Check that it's on and connected to the network.")
	}
	if err != nil {
		m.deps.Log.Warn("camera: stream did not start", "device", dev, "webrtc", src.webrtc, "err", redactURL(err, src.url))
		return "", fail(http.StatusBadGateway, "The camera's stream could not be opened")
	}
	e.live = live
	c.mu.Lock()
	if c.byName == nil {
		c.byName, c.byDevice = map[string]*liveEntry{}, map[string]string{}
	}
	c.byName[name] = e
	c.byDevice[dev] = name
	c.mu.Unlock()
	started = true
	if !src.expires.IsZero() {
		m.keepAlive(e, src)
	}
	return name, nil
}

// packageStream asks the camera's node for a URL; its errors are fail() answers for the app.
func (m *Module) packageStream(ctx context.Context, hh, dev string) (liveSource, error) {
	d, err := m.device(ctx, hh, dev)
	if err != nil {
		return liveSource{}, err
	}
	if d.protocol.String == "" { // e.g. a Home Assistant camera: no family to ask
		return liveSource{}, fail(http.StatusNotImplemented, "This camera has no local stream")
	}
	node, err := m.pickDeviceNode(ctx, hh, d)
	if err != nil {
		return liveSource{}, err
	}
	if !m.bus.Available() {
		return liveSource{}, fail(http.StatusServiceUnavailable, "MQTT not available")
	}
	if m.cams.isWebRTCOnly(dev) { // known from an earlier try: skip the RTSP request
		return liveSource{webrtc: true, node: node.nodeID, dev: d}, nil
	}
	res, ok := m.askCameraStream(ctx, node.nodeID, d, nil)
	if !ok {
		return liveSource{}, fail(http.StatusGatewayTimeout, errNodeTimeout)
	}
	if e, _ := res["error"].(string); e != "" {
		m.deps.Log.Warn("camera: the node could not get a stream", "device", dev, "node", node.nodeID, "err", e)
		return liveSource{}, fail(http.StatusBadGateway, "The camera's node could not get its stream")
	}
	src, ok := parseLiveStream(res)
	if !ok { // no RTSP stream: a WebRTC-only camera (newer Nest doorbells) is offered WebRTC next
		m.cams.markWebRTCOnly(dev)
		return liveSource{webrtc: true, node: node.nodeID, dev: d}, nil
	}
	src.node, src.dev = node.nodeID, d
	return src, nil
}

// parseWebRTCStream reads a WebRTC answer from the node ({"webrtc": WebRtcStream.to_dict() | null}):
// the SDP answer ("" for none; also "" on an extension) and its expiry and extension.
func parseWebRTCStream(res map[string]any) (string, liveSource) {
	st, _ := res["webrtc"].(map[string]any)
	answer, _ := st["answer_sdp"].(string)
	var src liveSource
	if s, _ := st["expires_at"].(string); s != "" {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			src.expires = t
		}
	}
	src.extension, _ = st["extension"].(map[string]any)
	return answer, src
}

// askCameraStream publishes camera-stream to the node and waits for its answer. extra adds to
// the request: "extension" (extend that stream instead of starting one), "offer_sdp" (a
// WebRTC-only camera: answer jarvisd's offer) and "kind": "webrtc" (with an extension).
func (m *Module) askCameraStream(ctx context.Context, nodeID string, d *deviceRow, extra map[string]any) (map[string]any, bool) {
	rid := uuid4()
	req := map[string]any{
		"request_id": rid, "entity_id": d.entityID, "domain": "camera", "name": d.name,
		"protocol": nullable(d.protocol), "source": d.sourceOr(), "cloud_id": nullable(d.cloudID),
		"model": nullable(d.model), "local_ip": nullable(d.localIP), "mac_address": nullable(d.mac),
	}
	for k, v := range extra {
		req[k] = v
	}
	return m.awaitNode(ctx, nodeID, rid, cameraStreamWait, func() error {
		return m.bus.Publish(nodeID, "camera-stream", req)
	})
}

// parseLiveStream reads the node's answer ({"stream": LiveStream.to_dict() | null}); ok=false
// when there is no stream or its URL isn't RTSP.
func parseLiveStream(res map[string]any) (liveSource, bool) {
	st, _ := res["stream"].(map[string]any)
	url, _ := st["url"].(string)
	if !strings.HasPrefix(url, "rtsp://") && !strings.HasPrefix(url, "rtsps://") {
		return liveSource{}, false
	}
	src := liveSource{url: url}
	if sub, _ := st["sub_url"].(string); strings.HasPrefix(sub, "rtsp://") || strings.HasPrefix(sub, "rtsps://") {
		src.sub = sub // SDK 0.23 (LiveStream.sub_url)
	}
	if s, _ := st["expires_at"].(string); s != "" {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			src.expires = t
		}
	}
	src.extension, _ = st["extension"].(map[string]any)
	return src, true
}

// keepAlive extends a package camera's stream cameraExtendLead before it expires, while it is
// watched; if the node can't, the stream ends (the app's retry starts a new one).
func (m *Module) keepAlive(e *liveEntry, src liveSource) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ended {
		return
	}
	e.extend = time.AfterFunc(max(time.Until(src.expires)-cameraExtendLead, 0), func() {
		ctx, cancel := context.WithTimeout(context.Background(), cameraStreamWait+5*time.Second)
		defer cancel()
		var ok bool
		var next liveSource
		var good bool
		if src.webrtc {
			res, answered := m.askCameraStream(ctx, src.node, src.dev, map[string]any{"extension": src.extension, "kind": "webrtc"})
			_, next = parseWebRTCStream(res)
			ok, good, next.webrtc = answered, next.extension != nil, true
		} else {
			var res map[string]any
			res, ok = m.askCameraStream(ctx, src.node, src.dev, map[string]any{"extension": src.extension})
			next, good = parseLiveStream(res)
		}
		if !ok || !good || next.expires.IsZero() {
			m.deps.Log.Info("camera: stream could not be extended; ending it", "device", e.device, "answered", ok)
			e.live.Close()
			return
		}
		next.node, next.dev = src.node, src.dev
		m.keepAlive(e, next)
	})
}

// redactURL keeps a stream URL (credentials, stream tokens) out of a logged error.
func redactURL(err error, url string) string {
	if url == "" {
		return err.Error()
	}
	return strings.ReplaceAll(err.Error(), url, "<stream url>")
}

func writeStreamStarted(w http.ResponseWriter, name string) {
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"stream_name": name,
		"hls_url":     "/api/v0/cameras/stream/" + name + "/" + camera.PlaylistName,
	})
}

// handleStopCameraStream ends the device's stream for everyone watching it. shortcut: one
// viewer leaving stops a shared stream; the others' players reconnect via start. Upgrade to
// per-viewer counts if two people watching at once becomes common.
func (m *Module) handleStopCameraStream(w http.ResponseWriter, r *http.Request, a provAuth) {
	hh, dev := r.PathValue("household_id"), r.PathValue("device_id")
	if err := m.householdAccess(r.Context(), a, hh); err != nil {
		m.writeErr(w, err)
		return
	}
	m.cams.mu.Lock()
	e := m.cams.byName[m.cams.byDevice[dev]]
	m.cams.mu.Unlock()
	if e == nil || e.household != hh {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "not_streaming"})
		return
	}
	e.live.Close() // onEnd removes it
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "stopped"})
}

func (m *Module) handleCameraProxy(w http.ResponseWriter, r *http.Request, a provAuth) {
	e := m.cams.get(r.PathValue("stream_name"))
	if e == nil {
		detail(w, http.StatusNotFound, "Stream not found")
		return
	}
	if err := m.householdAccess(r.Context(), a, e.household); err != nil {
		m.writeErr(w, err)
		return
	}
	e.live.Handle(w, r, r.PathValue("path"))
}

func randomStreamName() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// AddCamera registers a camera with a local RTSP stream in household hh: a cc_devices row
// (domain camera, so the app's camera list shows it) and its stream URL, credentials included,
// encrypted with the cc at-rest key under home. Used by `jarvisd camera add` until the admin
// setup page exists (camera-link plan task 7); the caller checks that hh exists.
func AddCamera(ctx context.Context, d *db.DB, home, hh, name, rtspURL string) (string, error) {
	return addCamera(ctx, d, newTokenCipher(home), hh, name, rtspURL)
}

func addCamera(ctx context.Context, d *db.DB, c *tokenCipher, hh, name, rtspURL string) (string, error) {
	if !strings.HasPrefix(rtspURL, "rtsp://") && !strings.HasPrefix(rtspURL, "rtsps://") {
		return "", errors.New("the stream URL must start with rtsp:// or rtsps://")
	}
	if strings.TrimSpace(name) == "" {
		return "", errors.New("the camera needs a name")
	}
	enc, err := c.encrypt(rtspURL)
	if err != nil {
		return "", err
	}
	id := uuid4()
	now := time.Now().UTC().Format(time.RFC3339)
	err = d.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO cc_devices (id, household_id, entity_id, name, domain,
			source, protocol, is_controllable, is_active, created_at, updated_at)
			VALUES (?, ?, ?, ?, 'camera', 'camera', 'rtsp', 0, 1, ?, ?)`,
			id, hh, "camera."+id[:8], strings.TrimSpace(name), now, now); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO cc_camera_streams (device_id, rtsp_url_enc) VALUES (?, ?)`, id, enc)
		return err
	})
	return id, err
}

// whepOfferMax bounds an SDP offer (a browser's is a few KB).
const whepOfferMax = 64 << 10

// handleWHEPOffer is WHEP's POST (RFC 9725; camera-webrtc D2): an application/sdp offer in, the
// answer out (201, Location: the session). The viewer shares the camera's stream with the other
// viewers (HLS and WebRTC).
func (m *Module) handleWHEPOffer(w http.ResponseWriter, r *http.Request, a provAuth) {
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/sdp" {
		detail(w, http.StatusUnsupportedMediaType, "The offer must be application/sdp")
		return
	}
	offer, err := io.ReadAll(io.LimitReader(r.Body, whepOfferMax+1))
	if err != nil || len(offer) == 0 || len(offer) > whepOfferMax {
		detail(w, http.StatusBadRequest, "The SDP offer is missing or too large")
		return
	}
	name, ok := m.openLive(w, r, a)
	if !ok {
		return
	}
	e := m.cams.get(name)
	if e == nil || e.live == nil { // ended between open and here
		detail(w, http.StatusServiceUnavailable, "The camera's stream ended; try again")
		return
	}
	c := &m.cams
	sid := randomStreamName()
	ice := m.cameraICEServers(r.Context(), e.household, "jarvisd")
	peer, answer, err := camera.Answer(e.live, string(offer), ice, m.deps.Log, func() {
		c.mu.Lock()
		delete(c.peers, sid)
		c.mu.Unlock()
	})
	if err != nil {
		detail(w, http.StatusBadRequest, "The SDP offer could not be answered")
		return
	}
	c.mu.Lock()
	if c.peers == nil {
		c.peers = map[string]*peerEntry{}
	}
	c.peers[sid] = &peerEntry{household: e.household, peer: peer}
	c.mu.Unlock()
	w.Header().Set("Content-Type", "application/sdp")
	w.Header().Set("Location", "/api/v0/cameras/webrtc/"+sid)
	if peer.Speaker() {
		// For a client that opens listen-only and adds its talk channel when the member holds Talk
		// (the app: handleWHEPRenegotiate); a browser offering sendrecv reads the answer instead.
		w.Header().Set(speakerHeader, "1")
	}
	setICELinks(w.Header(), ice)
	w.WriteHeader(http.StatusCreated)
	_, _ = io.WriteString(w, answer)
}

// speakerHeader on a WHEP answer says the camera can play the member's voice (camera-webrtc W6).
const speakerHeader = "Jarvis-Camera-Speaker"

// handleWHEPRenegotiate answers a new offer on an existing session (application/sdp in and
// out): the app adds its talk channel while the member holds Talk and withdraws it on release,
// because a native WebRTC stack keeps the microphone open while its audio can send. Not part of
// WHEP, which only renegotiates ICE.
func (m *Module) handleWHEPRenegotiate(w http.ResponseWriter, r *http.Request, a provAuth) {
	c := &m.cams
	c.mu.Lock()
	pe := c.peers[r.PathValue("session_id")]
	c.mu.Unlock()
	if pe == nil {
		detail(w, http.StatusNotFound, "Session not found")
		return
	}
	if err := m.householdAccess(r.Context(), a, pe.household); err != nil {
		m.writeErr(w, err)
		return
	}
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/sdp" {
		detail(w, http.StatusUnsupportedMediaType, "The offer must be application/sdp")
		return
	}
	offer, err := io.ReadAll(io.LimitReader(r.Body, whepOfferMax+1))
	if err != nil || len(offer) == 0 || len(offer) > whepOfferMax {
		detail(w, http.StatusBadRequest, "The SDP offer is missing or too large")
		return
	}
	answer, err := pe.peer.Renegotiate(string(offer))
	if err != nil {
		detail(w, http.StatusBadRequest, "The SDP offer could not be answered")
		return
	}
	w.Header().Set("Content-Type", "application/sdp")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, answer)
}

// handleWHEPDelete ends a WHEP session (only its household's members may).
func (m *Module) handleWHEPDelete(w http.ResponseWriter, r *http.Request, a provAuth) {
	c := &m.cams
	c.mu.Lock()
	pe := c.peers[r.PathValue("session_id")]
	c.mu.Unlock()
	if pe == nil {
		detail(w, http.StatusNotFound, "Session not found")
		return
	}
	if err := m.householdAccess(r.Context(), a, pe.household); err != nil {
		m.writeErr(w, err)
		return
	}
	pe.peer.Close() // onEnd removes it
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "stopped"})
}
