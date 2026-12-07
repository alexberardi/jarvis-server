package cc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
	"github.com/alexberardi/jarvis-server/internal/voice/ort"
)

// Porch-feed's watching sessions (docs/cc/porch-feed.md D1, D2): a camera event from a camera
// with porch feed on opens its session, which shares the camera's live stream (startLive) and
// decodes it through ffmpeg at porchFPS; the session closes after porchQuiet with no new event.
// Nothing is decoded while nothing happens, nor without the detector (D5). Each frame goes
// through the detector and the tracker with the camera's areas; the log comes next (step 4), so
// for now visits are only logged.

// porchTriggers are the camera events that open (or extend) a session (D2).
var porchTriggers = map[string]bool{
	"camera.motion": true, "camera.person": true, "camera.vehicle": true,
	"camera.animal": true, "camera.package": true, "camera.ring": true,
}

const porchFPS = 4

// porchQuiet ends a session with no new event; a variable so tests can shorten it.
var porchQuiet = 20 * time.Second

// porchSessions is the running sessions by device id; the zero value is ready.
type porchSessions struct {
	mu     sync.Mutex
	byDev  map[string]*porchSession
	warned bool // "no ffmpeg" logged once
	// ctx is the module's run context (Start): its end closes every session. Nil before Start.
	ctx context.Context
	// ended and frame, if set (tests), hear each session's summary when it closes and each
	// decoded frame.
	ended func(porchSummary)
	frame func(porch.Frame)
}

type porchSession struct {
	device string
	areas  []porch.Area  // as when the session opened
	poke   chan struct{} // a new event: start the quiet period again
}

// porchSummary is what a session did, for the log and tests.
type porchSummary struct {
	Device   string
	Frames   int
	W, H     int
	Tracks   []porch.Track // the confirmed visits, when there was a detector
	Duration time.Duration
	Err      error
}

// porchEvent is called for every Signal; it returns at once.
func (m *Module) porchEvent(hh, kind string, data any) {
	if !porchTriggers[kind] {
		return
	}
	facts, _ := data.(*pyjson.Object) // the signal's data as parsed (parseSignalPost)
	entity := ""
	if facts != nil {
		entity = factString(facts, "entity_id")
	}
	if entity == "" {
		return
	}
	m.background("porch", func() { m.porchWake(hh, entity) })
}

// porchWake extends the camera's session, or opens one when porch feed is on for it.
func (m *Module) porchWake(hh, entity string) {
	ctx, cancel := context.WithTimeout(context.Background(), cameraStreamWait+10*time.Second)
	defer cancel()
	var dev, areasJSON string
	err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT d.id, p.areas FROM cc_devices d
		JOIN cc_porch_cameras p ON p.device_id = d.id AND p.enabled = 1
		WHERE d.household_id = ? AND d.entity_id = ? AND d.domain = 'camera'`, hh, entity).Scan(&dev, &areasJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return // porch feed is off for this camera
	}
	if err != nil {
		m.deps.Log.Warn("porch: camera lookup failed", "err", err)
		return
	}
	var areas []porch.Area
	if err := json.Unmarshal([]byte(areasJSON), &areas); err != nil {
		m.deps.Log.Warn("porch: the camera's areas don't parse; watching without them", "device", dev, "err", err)
	}

	p := &m.porch
	p.mu.Lock()
	if s, ok := p.byDev[dev]; ok {
		p.mu.Unlock()
		select {
		case s.poke <- struct{}{}:
		default: // a poke is already pending
		}
		return
	}
	var path, model string
	ok := m.FFmpeg != nil
	if ok {
		path, ok = m.FFmpeg()
	}
	if !ok {
		if !p.warned {
			p.warned = true
			m.deps.Log.Warn("porch: a camera with porch feed on had an event, but there is no ffmpeg", "err", porch.ErrNoFFmpeg)
		}
		p.mu.Unlock()
		return
	}
	// Without the detector nothing is tracked, so nothing is decoded (D5).
	if m.DetectorModel != nil {
		model, ok = m.DetectorModel(ctx)
	}
	if !ok || model == "" {
		p.mu.Unlock()
		return
	}
	s := &porchSession{device: dev, areas: areas, poke: make(chan struct{}, 1)}
	if p.byDev == nil {
		p.byDev = map[string]*porchSession{}
	}
	p.byDev[dev] = s
	run := p.ctx
	onFrame := p.frame
	p.mu.Unlock()
	if run == nil {
		run = context.Background()
	}

	sum := m.runPorchSession(ctx, run, hh, s, path, model, onFrame)
	p.mu.Lock()
	delete(p.byDev, dev)
	ended := p.ended
	p.mu.Unlock()
	m.deps.Log.Info("porch: session ended", "device", dev, "frames", sum.Frames, "size", fmt.Sprintf("%dx%d", sum.W, sum.H),
		"seconds", sum.Duration.Round(time.Second).Seconds(), "err", sum.Err)
	if ended != nil {
		ended(sum)
	}
}

// runPorchSession watches one camera until porchQuiet passes with no event or run ends. ctx
// bounds only opening the stream.
func (m *Module) runPorchSession(ctx, run context.Context, hh string, s *porchSession, ffmpeg, model string, onFrame func(porch.Frame)) (sum porchSummary) {
	start := time.Now()
	sum.Device = s.device
	name, err := m.startLive(ctx, hh, s.device)
	if err != nil {
		sum.Err = err
		return sum
	}
	e := m.cams.get(name)
	if e == nil || e.live == nil { // the stream ended between start and here
		sum.Err = errors.New("the stream ended")
		return sum
	}
	release := e.live.Hold()
	defer release()
	dec := porch.NewDecoder(ffmpeg, porchFPS, m.deps.Log)
	defer dec.Close()
	remove := e.live.AddVideoSink(func(au [][]byte, _ int64) { dec.Write(au) })
	defer remove()
	m.deps.Log.Info("porch: session started", "device", s.device)
	det := m.porchDetector(model)
	if det != nil {
		defer det.Close()
	}
	tracks := porch.Tracker{Areas: s.areas}
	logTrack := func(what string, k porch.Track) {
		m.deps.Log.Info("porch: "+what, "device", s.device, "track", k.ID, "class", k.Class,
			"frames", fmt.Sprintf("%d-%d", k.First, k.Last), "seen", k.Hits, "areas", k.Areas)
	}
	defer func() {
		if det == nil {
			return
		}
		for _, k := range tracks.Flush() {
			logTrack("still there at the end", k)
			sum.Tracks = append(sum.Tracks, k)
		}
	}()

	dump := os.Getenv("JARVIS_PORCH_DUMP")
	if dump != "" { // one directory per session, so the next session doesn't overwrite this one's frames
		dump = filepath.Join(dump, start.Format("150405")+"-"+s.device[:min(8, len(s.device))])
		if err := os.MkdirAll(dump, 0o700); err != nil {
			dump = ""
		}
	}
	quiet := time.NewTimer(porchQuiet)
	defer quiet.Stop()
	for {
		select {
		case f, ok := <-dec.Frames():
			if !ok {
				sum.Err = errors.New("the decoder ended")
				sum.Duration = time.Since(start)
				return sum
			}
			sum.Frames++
			sum.W, sum.H = f.W, f.H
			if dump != "" {
				dumpPorchFrame(dump, s.device, f)
			}
			if onFrame != nil {
				onFrame(f)
			}
			if det == nil {
				continue
			}
			boxes, err := det.Detect(f)
			if err != nil {
				m.deps.Log.Warn("porch: detection failed; decoding only", "device", s.device, "err", err)
				det.Close()
				det = nil
				continue
			}
			tracks.W, tracks.H = f.W, f.H
			confirmed, ended := tracks.Update(f.N, boxes)
			for _, k := range confirmed {
				logTrack("seen", k)
			}
			for _, k := range ended {
				if k.Into != 0 { // half of a parked vehicle: not a visit of its own
					m.deps.Log.Info("porch: part of another track", "device", s.device, "track", k.ID, "into", k.Into)
					continue
				}
				logTrack("gone", k)
				sum.Tracks = append(sum.Tracks, k)
			}
		case <-s.poke:
			if !quiet.Stop() {
				<-quiet.C
			}
			quiet.Reset(porchQuiet)
		case <-quiet.C:
			sum.Duration = time.Since(start)
			return sum
		case <-run.Done():
			sum.Duration = time.Since(start)
			return sum
		}
	}
}

// porchDetector loads a session's detector, or returns nil (decoding only) when it can't.
// shortcut: each session loads its own copy (~0.1 s, 20 MB); share one when several cameras
// watch at once.
func (m *Module) porchDetector(path string) *porch.Detector {
	if m.deps.Config.Home == "" { // never extract the native libraries into the working directory
		m.deps.Log.Warn("porch: no home directory for the native libraries; decoding only")
		return nil
	}
	rt, err := ort.LoadEmbedded(filepath.Join(m.deps.Config.Home, "lib"))
	if err == nil {
		var d *porch.Detector
		if d, err = porch.NewDetector(rt, path, porch.InputSize(path)); err == nil {
			return d
		}
	}
	m.deps.Log.Warn("porch: no detector; decoding only", "model", path, "err", err)
	return nil
}

// dumpPorchFrame writes a frame as a JPEG. shortcut: JARVIS_PORCH_DUMP is for tuning on a
// developer's machine (what the decoder sees); replace it with the porch log's snapshots
// (build step 4). Never set it on a real install: it keeps pictures of the street.
func dumpPorchFrame(dir, device string, f porch.Frame) {
	img := image.NewRGBA(image.Rect(0, 0, f.W, f.H))
	for i, j := 0, 0; i < len(f.RGB); i, j = i+3, j+4 {
		img.Pix[j], img.Pix[j+1], img.Pix[j+2], img.Pix[j+3] = f.RGB[i], f.RGB[i+1], f.RGB[i+2], 255
	}
	out, err := os.Create(filepath.Join(dir, fmt.Sprintf("%s-%05d.jpg", device, f.N)))
	if err != nil {
		return
	}
	defer out.Close()
	_ = jpeg.Encode(out, img, &jpeg.Options{Quality: 80})
}
