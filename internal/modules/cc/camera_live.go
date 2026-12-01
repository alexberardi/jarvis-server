package cc

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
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
}

// camLives is the set of streams being watched; the zero value is ready.
type camLives struct {
	mu       sync.Mutex
	byName   map[string]*liveEntry
	byDevice map[string]string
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

func (m *Module) handleStartCameraStream(w http.ResponseWriter, r *http.Request, a provAuth) {
	ctx := r.Context()
	hh, dev := r.PathValue("household_id"), r.PathValue("device_id")
	if err := m.householdAccess(ctx, a, hh); err != nil {
		m.writeErr(w, err)
		return
	}
	var enc sql.NullString
	err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT s.rtsp_url_enc FROM cc_devices d
		LEFT JOIN cc_camera_streams s ON s.device_id = d.id
		WHERE d.id = ? AND d.household_id = ? AND d.domain = 'camera'`, dev, hh).Scan(&enc)
	if errors.Is(err, sql.ErrNoRows) {
		detail(w, http.StatusNotFound, "Camera not found")
		return
	}
	if err != nil {
		m.internalError(w, err)
		return
	}
	if !enc.Valid { // e.g. an imported cloud camera (D29): nothing local to stream
		detail(w, http.StatusNotImplemented, "This camera has no local stream")
		return
	}

	c := &m.cams
	c.mu.Lock()
	if name, ok := c.byDevice[dev]; ok { // a second viewer shares the stream
		c.mu.Unlock()
		writeStreamStarted(w, name)
		return
	}
	c.mu.Unlock()

	url, err := m.smart.cipher.decrypt(enc.String)
	if err != nil {
		m.internalError(w, err)
		return
	}
	name := randomStreamName()
	live, err := camera.StartLive(url, liveIdle, m.deps.Log, func() { c.remove(name) })
	if err != nil {
		m.deps.Log.Warn("camera: stream did not start", "device", dev, "err", err)
		detail(w, http.StatusBadGateway, "The camera's stream could not be opened")
		return
	}
	c.mu.Lock()
	if other, ok := c.byDevice[dev]; ok { // lost a race with another viewer: keep theirs
		c.mu.Unlock()
		live.Close()
		writeStreamStarted(w, other)
		return
	}
	if c.byName == nil {
		c.byName, c.byDevice = map[string]*liveEntry{}, map[string]string{}
	}
	c.byName[name] = &liveEntry{household: hh, device: dev, live: live}
	c.byDevice[dev] = name
	c.mu.Unlock()
	writeStreamStarted(w, name)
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
