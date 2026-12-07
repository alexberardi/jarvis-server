package cc

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"
)

// "Keep the stream ready" (docs/decisions/2026-12-07-camera-stream-ready.md): a camera with it on
// keeps its live stream connected, so a porch session or live view starts on it at once, from
// its latest keyframe. Nothing is decoded while idle: the stream is only repackaged in memory
// (camera.Live). When the stream drops it reconnects with backoff; until then a session opens
// its own stream as before (startLive).

// readyBackoffMin and readyBackoffMax bound the wait before reconnecting; variables for tests.
var (
	readyBackoffMin = time.Second
	readyBackoffMax = time.Minute
)

// readyStreams is the running keepers by device id; the zero value is ready.
type readyStreams struct {
	mu    sync.Mutex
	byDev map[string]*readyKeeper
}

type readyKeeper struct{ cancel context.CancelFunc }

// startReadyStreams starts a keeper for every camera with the setting on (module start).
func (m *Module) startReadyStreams(ctx context.Context) {
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT p.household_id, p.device_id FROM cc_porch_cameras p
		JOIN cc_devices d ON d.id = p.device_id WHERE p.ready = 1 AND d.is_active = 1`)
	if err != nil {
		m.deps.Log.Warn("camera: ready streams not started", "err", err)
		return
	}
	var cams [][2]string
	for rows.Next() {
		var hh, dev string
		if err := rows.Scan(&hh, &dev); err == nil {
			cams = append(cams, [2]string{hh, dev})
		}
	}
	rows.Close()
	for _, c := range cams {
		m.setReady(c[0], c[1], true)
	}
}

// setReady starts the camera's keeper, or stops it. The keeper ends with the module's run
// context (porch.ctx).
func (m *Module) setReady(hh, dev string, on bool) {
	r := &m.ready
	r.mu.Lock()
	defer r.mu.Unlock()
	k, running := r.byDev[dev]
	if !on {
		if running {
			k.cancel()
			delete(r.byDev, dev)
		}
		return
	}
	if running {
		return
	}
	m.porch.mu.Lock()
	parent := m.porch.ctx
	m.porch.mu.Unlock()
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	k = &readyKeeper{cancel: cancel}
	if !m.background("ready stream", func() { m.keepReady(ctx, hh, dev, k) }) {
		cancel()
		return
	}
	if r.byDev == nil {
		r.byDev = map[string]*readyKeeper{}
	}
	r.byDev[dev] = k
}

// keepReady holds the camera's stream open until ctx ends or the setting is gone (turned off,
// camera removed), reconnecting with backoff. shortcut: a stream that connects and drops at once
// is retried every readyBackoffMin; track uptime if a camera turns out to do that.
func (m *Module) keepReady(ctx context.Context, hh, dev string, k *readyKeeper) {
	defer func() {
		r := &m.ready
		r.mu.Lock()
		if r.byDev[dev] == k {
			delete(r.byDev, dev)
		}
		r.mu.Unlock()
		k.cancel()
	}()
	after := m.readyAfter
	if after == nil {
		after = time.After
	}
	wait, down := readyBackoffMin, false
	for ctx.Err() == nil && m.readyWanted(ctx, dev) {
		if err := m.holdReady(ctx, hh, dev); err != nil {
			if !down {
				m.deps.Log.Info("camera: ready stream down; reconnecting with backoff", "device", dev, "err", err)
			}
			down = true
		} else {
			wait, down = readyBackoffMin, false
		}
		select {
		case <-ctx.Done():
			return
		case <-after(wait):
		}
		wait = min(2*wait, readyBackoffMax)
	}
}

// readyWanted is whether the camera still has the setting on.
func (m *Module) readyWanted(ctx context.Context, dev string) bool {
	var one int
	err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT 1 FROM cc_porch_cameras p JOIN cc_devices d ON d.id = p.device_id
		WHERE p.device_id = ? AND p.ready = 1 AND d.is_active = 1`, dev).Scan(&one)
	if err != nil && !errors.Is(err, sql.ErrNoRows) && ctx.Err() == nil {
		m.deps.Log.Warn("camera: ready stream setting unreadable; keeping it", "device", dev, "err", err)
		return true
	}
	return err == nil
}

// holdReady opens (or joins) the camera's stream and holds it until it ends or ctx does; an
// error means it didn't open.
func (m *Module) holdReady(ctx context.Context, hh, dev string) error {
	sctx, cancel := context.WithTimeout(ctx, cameraStreamWait+10*time.Second)
	defer cancel()
	name, err := m.startLive(sctx, hh, dev)
	if err != nil {
		return err
	}
	e := m.cams.get(name)
	if e == nil { // ended between start and here
		return nil
	}
	release := e.live.Hold()
	e.setReady(true)
	m.deps.Log.Info("camera: stream ready", "device", dev)
	select {
	case <-e.done:
		m.deps.Log.Info("camera: ready stream ended", "device", dev)
	case <-ctx.Done():
	}
	e.setReady(false)
	release()
	return nil
}
