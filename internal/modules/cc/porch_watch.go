package cc

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
)

// Continuous porch watch (docs/cc/porch-watch.md): with "Watch continuously" on for a porch
// camera, jarvisd keeps one video-only connection to the camera's sub stream (the family's
// LiveStream.sub_url) and runs the detector on it at porchWatchFPS with the camera's areas.
// Nothing is recorded. A confirmed person in an area hands over: the sub connection closes, then
// the porch session opens the main stream, a fresh and lone connection; its speaker connects
// only while Jarvis talks (docs/decisions/2026-12-09-doorbell-talk-on-demand.md). Any other stream
// of the camera (a session opened by an event, live view) makes the watch step aside the same
// way (startLive), and it reopens when that stream ends. The node's URLs carry the camera's
// password: they are held in memory while the watch runs and forgotten when it stops.

const porchWatchFPS = 4

// porchWatchBackoff caps the wait before reconnecting a watch the camera dropped.
const porchWatchBackoff = time.Minute

// porchWatchStayFrames is how soon after the watch reconnects a person confirmed where one was at
// the last handover is taken for the same one, still there: one visit, not one per session.
const porchWatchStayFrames = 10 * porchWatchFPS

// porchWatchNoSubRetry is how long a watch whose node gave no sub stream waits to ask again: the
// node may have been mid-start (its packages not loaded yet) or its package updated since.
const porchWatchNoSubRetry = 10 * time.Minute

// boxFinder is the detector the watch uses (porch.Detector; a fake in tests).
type boxFinder interface {
	Detect(porch.Frame) ([]porch.Box, error)
	Close()
}

// camGate is one camera's connections from jarvisd (camLives.gate): the watch's sub-stream
// connection, and how many other streams (startLive) hold the camera. It outlives any one watch,
// so a watch turned off and on again during a session still waits for that session's stream.
type camGate struct {
	opening sync.Mutex // held while startLive opens a stream: two starts never make two connections

	mu    sync.Mutex
	sub   *camera.Live  // the watch's connection, while open
	aside int           // streams holding the camera: the watch waits for none
	kick  chan struct{} // one of them ended
}

// stepAside closes the watch's connection (waiting until it has closed) and keeps it closed
// until the returned func is called (once; later calls do nothing).
func (g *camGate) stepAside() (resume func()) {
	g.mu.Lock()
	g.aside++
	sub := g.sub
	g.sub = nil
	g.mu.Unlock()
	if sub != nil {
		sub.Close()
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			g.aside--
			g.mu.Unlock()
			select {
			case g.kick <- struct{}{}:
			default:
			}
		})
	}
}

// waitFree waits until no stream holds the camera; false when ctx ends.
func (g *camGate) waitFree(ctx context.Context) bool {
	for {
		g.mu.Lock()
		free := g.aside == 0
		g.mu.Unlock()
		if free {
			return true
		}
		select {
		case <-g.kick:
		case <-ctx.Done():
			return false
		}
	}
}

// open connects to url, the sub stream, unless a stream holds the camera (nil, nil). The dial
// runs under g.mu, so a stepAside meanwhile waits for it and then closes it.
func (g *camGate) open(m *Module, url string) (*camera.Live, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.aside > 0 {
		return nil, nil
	}
	lv, err := camera.StartVideo(url, liveIdle, m.deps.Log, func() {})
	if err != nil {
		return nil, errors.New(redactURL(err, url))
	}
	g.sub = lv
	return lv, nil
}

// closeSub closes the watch's connection, if open.
func (g *camGate) closeSub() {
	g.mu.Lock()
	sub := g.sub
	g.sub = nil
	g.mu.Unlock()
	if sub != nil {
		sub.Close()
	}
}

// isAside reports whether a stream holds the camera.
func (g *camGate) isAside() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.aside > 0
}

// porchWatch is one camera's watch.
type porchWatch struct {
	hh, dev, entity string
	areas           []porch.Area
	stop            context.CancelFunc
	done            chan struct{}

	mu       sync.Mutex
	src      liveSource  // the node's URLs; zero when not held
	handover time.Time   // when the watch confirmed a person, until the session's first frame
	stay     []porch.Box // the people in view at the last handover, for the next connection
}

// watchingEntity reports whether the household's camera entity has a watch running on its
// stream (not one that gave up for want of a sub stream).
func (p *porchSessions) watchingEntity(hh, entity string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, w := range p.watch {
		if w.hh == hh && w.entity == entity && w.held() {
			return true
		}
	}
	return false
}

// watcher is dev's running watch, or nil.
func (p *porchSessions) watcher(dev string) *porchWatch {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.watch[dev]
}

// mainURL is the main stream the watch holds, if it is still good; nil w has none.
func (w *porchWatch) mainURL() (liveSource, bool) {
	if w == nil {
		return liveSource{}, false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.src.url == "" || (!w.src.expires.IsZero() && time.Until(w.src.expires) < cameraExtendLead) {
		return liveSource{}, false
	}
	return w.src, true
}

func (w *porchWatch) setURLs(src liveSource) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.src = src
}

// forget drops the URLs.
func (w *porchWatch) forget() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.src = liveSource{}
}

// held reports whether the watch holds the node's URLs.
func (w *porchWatch) held() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.src.url != "" || w.src.sub != ""
}

// takeHandover is when the watch confirmed the person a session now serves (zero for none).
func (p *porchSessions) takeHandover(dev string) time.Time {
	w := p.watcher(dev)
	if w == nil {
		return time.Time{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	t := w.handover
	w.handover = time.Time{}
	return t
}

// startPorchWatches starts the watch of every camera that has it on.
func (m *Module) startPorchWatches(ctx context.Context) error {
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT household_id, device_id FROM cc_porch_cameras
		WHERE enabled = 1 AND watch = 1`)
	if err != nil {
		return err
	}
	var cams [][2]string
	for rows.Next() {
		var c [2]string
		if err := rows.Scan(&c[0], &c[1]); err != nil {
			rows.Close()
			return err
		}
		cams = append(cams, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range cams {
		m.syncPorchWatch(ctx, c[0], c[1])
	}
	return nil
}

// syncPorchWatch stops the camera's watch, if any, and starts it again if it is on (porch feed
// on, "Watch continuously" on, a package camera, ffmpeg and the detector installed): after a
// change to the camera's porch config, and at start.
func (m *Module) syncPorchWatch(ctx context.Context, hh, dev string) {
	p := &m.porch
	p.syncMu.Lock() // one watch per camera: the old one has stopped before a new one starts
	defer p.syncMu.Unlock()
	p.mu.Lock()
	old := p.watch[dev]
	delete(p.watch, dev)
	run := p.ctx
	p.mu.Unlock()
	if old != nil {
		old.stop()
		<-old.done
	}
	if run == nil || run.Err() != nil {
		return
	}
	var entity, areasJSON string
	var stored sql.NullString
	err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT d.entity_id, p.areas, s.device_id FROM cc_porch_cameras p
		JOIN cc_devices d ON d.id = p.device_id AND d.household_id = p.household_id AND d.domain = 'camera'
		LEFT JOIN cc_camera_streams s ON s.device_id = d.id
		WHERE p.device_id = ? AND p.household_id = ? AND p.enabled = 1 AND p.watch = 1`, dev, hh).Scan(&entity, &areasJSON, &stored)
	if errors.Is(err, sql.ErrNoRows) {
		return
	}
	if err != nil {
		m.deps.Log.Warn("porch: watch lookup failed", "device", dev, "err", err)
		return
	}
	if stored.Valid { // one stored URL, no sub stream
		m.deps.Log.Info("porch: the camera has no sub stream; not watching (events work as before)", "device", dev)
		return
	}
	var ffmpeg, model string
	ok := m.FFmpeg != nil
	if ok {
		ffmpeg, ok = m.FFmpeg()
	}
	if ok && m.DetectorModel != nil {
		model, ok = m.DetectorModel(ctx)
	}
	if !ok || model == "" {
		m.deps.Log.Warn("porch: watch on, but no ffmpeg or detector; not watching", "device", dev)
		return
	}
	w := &porchWatch{hh: hh, dev: dev, entity: entity, done: make(chan struct{})}
	if err := json.Unmarshal([]byte(areasJSON), &w.areas); err != nil {
		m.deps.Log.Warn("porch: the camera's areas don't parse; watching without them", "device", dev, "err", err)
	}
	wctx, stop := context.WithCancel(run)
	w.stop = stop
	p.mu.Lock()
	if p.watch == nil {
		p.watch = map[string]*porchWatch{}
	}
	p.watch[dev] = w
	p.mu.Unlock()
	if !m.background("porch watch", func() {
		defer close(w.done)
		m.runPorchWatch(wctx, w, ffmpeg, model)
	}) {
		close(w.done)
	}
}

// runPorchWatch watches until ctx ends. While the node gives no sub stream it asks again every
// porchWatchNoSubRetry.
func (m *Module) runPorchWatch(ctx context.Context, w *porchWatch, ffmpeg, model string) {
	p := &m.porch
	g := m.cams.gate(w.dev)
	defer func() {
		g.closeSub()
		w.forget()
		p.mu.Lock()
		if p.watch[w.dev] == w {
			delete(p.watch, w.dev)
		}
		p.mu.Unlock()
		w.stop()
	}()
	var det boxFinder
	if p.detect != nil {
		det = p.detect()
	} else if d := m.porchDetector(model, 1); d != nil { // 1 thread: no spinning pool all day
		det = d
	}
	if det == nil {
		return // porchDetector logged it
	}
	defer det.Close()
	m.deps.Log.Info("porch: watch started", "device", w.dev)
	wait := time.Second
	backoff := func() bool {
		t := time.NewTimer(wait)
		defer t.Stop()
		wait = min(2*wait, porchWatchBackoff)
		select {
		case <-t.C:
			return true
		case <-ctx.Done():
			return false
		}
	}
	for {
		if !g.waitFree(ctx) {
			return
		}
		if !w.held() {
			src, err := m.packageStream(ctx, w.hh, w.dev)
			if ctx.Err() != nil {
				return
			}
			if err == nil && src.sub == "" {
				retry := cmp.Or(p.noSubRetry, porchWatchNoSubRetry)
				m.deps.Log.Info("porch: the camera's node gives no sub stream; asking again later (events work as before)",
					"device", w.dev, "in", retry)
				t := time.NewTimer(retry)
				select {
				case <-t.C:
				case <-ctx.Done():
					t.Stop()
					return
				}
				continue
			}
			if err != nil {
				m.deps.Log.Info("porch: watch could not get the camera's stream; retrying", "device", w.dev, "err", err)
				if !backoff() {
					return
				}
				continue
			}
			w.setURLs(src)
		}
		w.mu.Lock()
		sub := w.src.sub
		w.mu.Unlock()
		lv, err := g.open(m, sub)
		if err != nil {
			m.deps.Log.Info("porch: watch connection failed; retrying", "device", w.dev, "err", err)
			w.forget() // they may be stale: ask the node again
			if !backoff() {
				return
			}
			continue
		}
		if lv == nil {
			continue // another stream took the camera meanwhile
		}
		opened := time.Now()
		person := m.watchFrames(ctx, w, lv, ffmpeg, det)
		g.closeSub() // before the session's connection opens
		if ctx.Err() != nil {
			return
		}
		if person { // the session runs beside the watch, which stays aside until it ends
			wait = time.Second
			resume := g.stepAside()
			if !m.background("porch handover", func() { defer resume(); m.porchWake(w.hh, w.entity, false) }) {
				resume()
			}
			continue
		}
		if g.isAside() {
			continue
		}
		if time.Since(opened) > porchWatchBackoff {
			wait = time.Second
		}
		m.deps.Log.Info("porch: the watch connection ended; reconnecting", "device", w.dev)
		if !backoff() {
			return
		}
	}
}

// watchFrames runs the detector on the sub stream until a person is confirmed in an area (true),
// or the connection or ctx ends (false).
func (m *Module) watchFrames(ctx context.Context, w *porchWatch, lv *camera.Live, ffmpeg string, det boxFinder) bool {
	release := lv.Hold() // no HLS: never idle
	defer release()
	dec := porch.NewDecoder(ffmpeg, porchWatchFPS, m.deps.Log)
	defer dec.Close()
	remove := lv.AddVideoSink(func(au [][]byte, _ int64) { dec.Write(au) })
	defer remove()
	tracks := porch.Tracker{Areas: w.areas}
	w.mu.Lock()
	stay := w.stay
	w.stay = nil
	w.mu.Unlock()
	frames := 0
	for {
		select {
		case f, ok := <-dec.Frames():
			if !ok {
				return false
			}
			boxes, err := det.Detect(f)
			if err != nil {
				m.deps.Log.Warn("porch: watch detection failed", "device", w.dev, "err", err)
				return false
			}
			tracks.W, tracks.H = f.W, f.H
			confirmed, _ := tracks.Update(f.N, boxes)
			frames++
			for _, k := range confirmed {
				if porch.Family(k.Class) != "person" {
					continue
				}
				// a track is confirmed once: one skipped here stays skipped while it is tracked
				if frames <= porchWatchStayFrames && slices.ContainsFunc(stay, func(b porch.Box) bool { return porch.IoU(b, k.Box) >= 0.3 }) {
					m.deps.Log.Info("porch: watch sees the person of the last session still there; no handover", "device", w.dev)
					continue
				}
				var people []porch.Box
				for _, tr := range tracks.Seen(f.N) {
					if porch.Family(tr.Class) == "person" {
						people = append(people, tr.Box)
					}
				}
				w.mu.Lock()
				w.handover = time.Now()
				w.stay = people
				w.mu.Unlock()
				m.deps.Log.Info("porch: watch saw a person; handing over", "device", w.dev, "areas", k.Areas)
				return true
			}
		case <-lv.Done():
			return false
		case <-ctx.Done():
			return false
		}
	}
}
