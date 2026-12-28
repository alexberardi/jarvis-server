package cc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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
// through the detector and the tracker with the camera's areas; each visit, with its best frame,
// goes to the porch event log (porch_log.go) when it ends or the session closes.

// porchTriggers are the camera events that open (or extend) a session (D2).
var porchTriggers = map[string]bool{
	"camera.motion": true, "camera.person": true, "camera.vehicle": true,
	"camera.animal": true, "camera.package": true, "camera.ring": true,
}

const porchFPS = 4

// porchDecodeFPS is twice porchFPS: detection and tracking run on every other frame, as before;
// the frames between only look again for the faces of people already tracked, so a face is
// matched sooner when the light makes good frames rare (the user's dusk walk-up: 8.5 s).
const porchDecodeFPS = 2 * porchFPS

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
	// watch is each watched camera's porch watch (porch_watch.go), by device id; detect, if set
	// (tests), is the watch's detector.
	watch  map[string]*porchWatch
	syncMu sync.Mutex // syncPorchWatch
	detect func() boxFinder
	// sessionDetect, if set (tests), is the sessions' detector.
	sessionDetect func() boxFinder
	// noSubRetry, if set (tests), replaces porchWatchNoSubRetry.
	noSubRetry time.Duration
	// ringSettle, if set (tests), replaces doorRingSettle.
	ringSettle time.Duration
}

type porchSession struct {
	device string
	areas  []porch.Area  // as when the session opened
	faces  bool          // "Recognise faces" on for the camera and the household, as when it opened
	poke   chan struct{} // a new event: start the quiet period again
	ring   chan struct{} // the doorbell was pressed: a door visit (porch_door.go)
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
	if kind != cameraRingKind && m.porch.watchingEntity(hh, entity) {
		return // the watch looks for people itself: only a ring or its own confirmed person hands over (porch-watch D3)
	}
	m.background("porch", func() { m.porchWake(hh, entity, kind == cameraRingKind) })
}

// porchWake extends the camera's session, or opens one when porch feed is on for it; rang is a
// press of the doorbell, which the session hears too.
func (m *Module) porchWake(hh, entity string, rang bool) {
	ctx, cancel := context.WithTimeout(context.Background(), cameraStreamWait+10*time.Second)
	defer cancel()
	var dev, areasJSON string
	var faces bool
	err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT d.id, p.areas, p.faces AND COALESCE(f.enabled, 0) FROM cc_devices d
		JOIN cc_porch_cameras p ON p.device_id = d.id AND p.enabled = 1
		LEFT JOIN cc_faces_households f ON f.household_id = d.household_id
		WHERE d.household_id = ? AND d.entity_id = ? AND d.domain = 'camera'`, hh, entity).Scan(&dev, &areasJSON, &faces)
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
	if p.ctx != nil && p.ctx.Err() != nil { // the module is stopping: an event still in flight starts nothing
		p.mu.Unlock()
		return
	}
	if s, ok := p.byDev[dev]; ok {
		p.mu.Unlock()
		select {
		case s.poke <- struct{}{}:
		default: // a poke is already pending
		}
		if rang {
			select {
			case s.ring <- struct{}{}:
			default:
			}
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
	s := &porchSession{device: dev, areas: areas, faces: faces, poke: make(chan struct{}, 1), ring: make(chan struct{}, 1)}
	if rang {
		s.ring <- struct{}{}
	}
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
	if m.porch.watcher(s.device) != nil {
		// After release (defers run last first): the watch takes the camera back at once, unless
		// a member is watching it (docs/cc/porch-watch.md).
		defer e.live.CloseIfUnwatched()
	}
	release := e.live.Hold()
	defer release()
	var fp *facePipeline
	if s.faces {
		if fp = m.loadFaces(ctx); fp != nil {
			defer fp.Close()
		}
	}
	door := &doorWatch{m: m, hh: hh, dev: s.device, live: e.live}
	defer door.end() // before release: the visit's call closes with the session
	door.muteRing(ctx)
	if fp != nil {
		door.model = fp.model
		m.background("door greetings", func() { door.prepare(run) })
	}
	dec := porch.NewDecoder(ffmpeg, porchDecodeFPS, m.deps.Log)
	dec.Native = fp != nil // a face at the door is too small at 640 px (eyes ~13 px apart)
	defer dec.Close()
	// From the latest keyframe: on a ready stream the decoder starts now, not at the next one.
	remove := e.live.AddVideoSinkFromKeyframe(func(au [][]byte, _ int64) { dec.Write(au) })
	defer remove()
	m.deps.Log.Info("porch: session started", "device", s.device)
	var det boxFinder
	if m.porch.sessionDetect != nil {
		det = m.porch.sessionDetect()
	} else if d := m.porchDetector(model, 2); d != nil {
		det = d
	}
	if det != nil {
		defer det.Close()
	}
	// Clips of the areas marked "Record clips" (porch_clips.go): buffered only when there is one.
	recAreas := recordAreas(s.areas)
	var clip *porch.Clip
	if len(recAreas) > 0 && det != nil {
		clip = &porch.Clip{PreRoll: porchClipPreRoll, Max: porchClipMax, ClockRate: e.live.ClockRate()}
		defer e.live.AddVideoSinkFromKeyframe(clip.Write)()
	}
	var clipRun *porchClipRun
	clipWaiting := map[int]porchClipFile{} // finished clips whose track's visit isn't logged yet
	clipEntry := map[int]int64{}           // tracks logged while their clip was still recording
	tracks := porch.Tracker{Areas: s.areas}
	var times []time.Time        // when each frame (Frame.N) arrived
	best := map[int]*porchBest{} // the best frame so far of each confirmed track
	// The best faces so far of each person track, from its first frame: a person is confirmed
	// only once in an area, often seconds after the camera can see their face (the user's walk-ups).
	// shortcut: a track that ends unconfirmed keeps its few samples until the session ends; prune
	// if sessions grow long.
	faceOf := map[int][]faceSample{}
	confirmedPerson := map[int]bool{} // matched and greeted only once confirmed (no one-frame false people)
	var lastSeen []porch.Track        // the tracks found by the last detection, for the frames between
	// Why a person at the door isn't confirmed (2026-12-07 22:51: a watch handover, 21 s, none):
	// every person detection, inside an area or not, summed up when the session ends.
	var handedOver, confirmedPerson1 bool
	var people personTally
	defer func() {
		if people.detections > 0 || handedOver {
			m.deps.Log.Info("porch: people detected", "device", s.device, "detections", people.detections,
				"outside_areas", people.outside, "first_outside", people.firstOutside, "handed_over", handedOver,
				"confirmed", confirmedPerson1)
		}
		if handedOver && people.frames > 0 && !confirmedPerson1 {
			m.deps.Log.Warn("porch: the watch handed over but no person was confirmed", "device", s.device,
				"detections", people.detections, "outside_areas", people.outside)
		}
	}()
	logTrack := func(what string, k porch.Track) {
		m.deps.Log.Info("porch: "+what, "device", s.device, "track", k.ID, "class", k.Class,
			"frames", fmt.Sprintf("%d-%d", k.First, k.Last), "seen", k.Hits, "areas", k.Areas)
	}
	at := func(n int) time.Time {
		if n >= 0 && n < len(times) {
			return times[n]
		}
		return m.now()
	}
	record := func(k porch.Track, still bool) {
		v := porchVisit{Track: k, W: sum.W, H: sum.H, Started: at(k.First), Ended: at(k.Last), Still: still}
		if b := best[k.ID]; b != nil {
			v.Snapshot, v.Score = &b.frame, b.score
		}
		delete(best, k.ID)
		samples := faceOf[k.ID]
		delete(faceOf, k.ID)
		delete(confirmedPerson, k.ID)
		// The session's own context may be ending (shutdown): the visit is still written.
		lctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		id, err := m.logPorchVisit(lctx, hh, s.device, v)
		if err != nil {
			m.deps.Log.Warn("porch: visit not logged", "device", s.device, "track", k.ID, "err", err)
			delete(clipWaiting, k.ID)
			return
		}
		if c, ok := clipWaiting[k.ID]; ok {
			delete(clipWaiting, k.ID)
			m.savePorchClip(lctx, hh, s.device, id, c)
		} else if clipRun != nil && clipRun.owner == k.ID {
			clipEntry[k.ID] = id
		}
		if fp == nil {
			return
		}
		if who, ok, err := m.recordFaces(lctx, hh, id, fp.model, samples); err != nil {
			m.deps.Log.Warn("porch: face not recorded", "device", s.device, "track", k.ID, "err", err)
		} else if ok {
			m.deps.Log.Info("porch: face", "device", s.device, "track", k.ID, "kind", who.Kind,
				"similarity", fmt.Sprintf("%.2f", who.Similarity))
		}
	}
	// finishClip ends the clip being recorded and keeps it with its track's visit (now, or when
	// the visit is logged).
	finishClip := func() {
		r := clipRun
		clipRun = nil
		b, n, err := clip.Finish()
		if err != nil {
			m.deps.Log.Warn("porch: clip not made", "device", s.device, "err", err)
			return
		}
		c := porchClipFile{mp4: b, len: n, area: r.area, still: r.still}
		if _, ok := clipWaiting[r.owner]; ok { // back in the area on the same visit: its first clip stays
			m.deps.Log.Info("porch: a second clip of the same visit dropped", "device", s.device, "track", r.owner)
			return
		}
		if id, ok := clipEntry[r.owner]; ok {
			delete(clipEntry, r.owner)
			lctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			m.savePorchClip(lctx, hh, s.device, id, c)
			return
		}
		clipWaiting[r.owner] = c
	}
	defer func() {
		if det == nil {
			return
		}
		if clipRun != nil { // first: the visits flushed below take their clip
			finishClip()
		}
		for _, k := range tracks.Flush() {
			logTrack("still there at the end", k)
			sum.Tracks = append(sum.Tracks, k)
			record(k, k.Still())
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
			if sum.Frames == 1 {
				if t := m.porch.takeHandover(s.device); !t.IsZero() {
					handedOver = true
					m.deps.Log.Info("porch: handover", "device", s.device, "ms", time.Since(t).Milliseconds())
				}
			}
			times = append(times, m.now())
			if dump != "" {
				dumpPorchFrame(dump, s.device, f)
			}
			door.frame(f)
			if onFrame != nil {
				onFrame(f)
			}
			if det == nil {
				continue
			}
			if f.N%2 == 1 { // a frame between detections: faces of the people tracked, nothing else
				if fp != nil && len(lastSeen) > 0 {
					fp.keepFaces(faceOf, lastSeen, f)
					door.check(run, faceOf, confirmedPerson, f)
				}
				continue
			}
			boxes, err := det.Detect(f)
			if err != nil {
				m.deps.Log.Warn("porch: detection failed; decoding only", "device", s.device, "err", err)
				det.Close()
				det = nil
				continue
			}
			people.add(boxes, s.areas, f.W, f.H)
			tracks.W, tracks.H = f.W, f.H
			confirmed, ended := tracks.Update(f.N, boxes)
			for _, k := range confirmed {
				logTrack("seen", k)
				if porch.Family(k.Class) == "person" {
					confirmedPerson1 = true
				}
				best[k.ID] = &porchBest{}
				if fp != nil && porch.Family(k.Class) == "person" {
					confirmedPerson[k.ID] = true
				}
			}
			seen := tracks.Seen(f.N)
			lastSeen = seen
			keepBest(best, seen, f)
			if clip != nil {
				now := at(f.N)
				if k, a, ok := clipPersonIn(seen, func(id int) bool { return best[id] != nil }, recAreas, f.W, f.H); ok {
					if clipRun == nil {
						clip.Start()
						clipRun = &porchClipRun{owner: k.ID, area: a, still: porch.Frame{W: f.W, H: f.H, N: f.N, RGB: append([]byte(nil), f.RGB...)}}
						m.deps.Log.Info("porch: clip started", "device", s.device, "track", k.ID, "area", a.ID)
					}
					clipRun.last = now
				}
				if clipRun != nil {
					if _, full := clip.Recording(); full || now.Sub(clipRun.last) >= porchClipPostRoll {
						finishClip()
					}
				}
			}
			if fp != nil {
				fp.keepFaces(faceOf, seen, f)
				door.check(run, faceOf, confirmedPerson, f)
			}
			for _, k := range ended {
				if k.Into != 0 { // half of a parked vehicle: not a visit of its own
					m.deps.Log.Info("porch: part of another track", "device", s.device, "track", k.ID, "into", k.Into)
					delete(best, k.ID)
					delete(faceOf, k.ID)
					continue
				}
				logTrack("gone", k)
				door.gone(k.ID)
				sum.Tracks = append(sum.Tracks, k)
				record(k, false)
			}
		case <-s.poke:
			if !quiet.Stop() {
				<-quiet.C
			}
			quiet.Reset(porchQuiet)
		case <-s.ring:
			door.ring(run, lastSeen)
		case <-quiet.C:
			if door.talking() { // events stop while the watch steps aside: a visit keeps the session
				quiet.Reset(porchQuiet)
				continue
			}
			sum.Duration = time.Since(start)
			return sum
		case <-run.Done():
			sum.Duration = time.Since(start)
			return sum
		case <-e.live.Done(): // the stream ended (stopped by a member, or the camera dropped it)
			sum.Duration = time.Since(start)
			return sum
		}
	}
}

// porchBest is a track's best frame so far: the biggest, surest sighting of it.
type porchBest struct {
	frame porch.Frame
	score float32 // the detector's score then
	q     float32 // score × box area, what "best" means
}

// keepBest copies frame f for each confirmed track seen in it that is better there than before.
func keepBest(best map[int]*porchBest, seen []porch.Track, f porch.Frame) {
	for _, k := range seen {
		b := best[k.ID]
		if b == nil {
			continue // not confirmed: no visit to keep a picture for
		}
		if q := k.Box.Score * (k.Box.X1 - k.Box.X0) * (k.Box.Y1 - k.Box.Y0); q > b.q {
			b.frame = porch.Frame{W: f.W, H: f.H, N: f.N, RGB: append(b.frame.RGB[:0], f.RGB...)}
			b.score, b.q = k.Box.Score, q
		}
	}
}

// porchDetector loads a session's detector, or returns nil (decoding only) when it can't.
// shortcut: each session loads its own copy (~0.1 s, 20 MB); share one when several cameras
// watch at once.
func (m *Module) porchDetector(path string, threads int) *porch.Detector {
	if m.deps.Config.Home == "" { // never extract the native libraries into the working directory
		m.deps.Log.Warn("porch: no home directory for the native libraries; decoding only")
		return nil
	}
	rt, err := ort.LoadEmbedded(filepath.Join(m.deps.Config.Home, "lib"))
	if err == nil {
		var d *porch.Detector
		if d, err = porch.NewDetector(rt, path, porch.InputSize(path), threads); err == nil {
			return d
		}
	}
	m.deps.Log.Warn("porch: no detector; decoding only", "model", path, "err", err)
	return nil
}

// dumpPorchFrame writes a frame as a JPEG. JARVIS_PORCH_DUMP is for tuning on a developer's
// machine: every frame a session decodes, for replaying through the detector and tracker
// (TestDetectorOnAClip); the log keeps one picture per visit. Never set it on a real install:
// it keeps pictures of the street, with no retention.
func dumpPorchFrame(dir, device string, f porch.Frame) {
	_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s-%05d.jpg", device, f.N)), frameJPEG(f), 0o600)
}

// personTally counts a session's person detections and those outside every area, with where the
// first such one stood: a person at the door who is never confirmed shows up here.
type personTally struct {
	frames, detections, outside int
	firstOutside                string
}

func (t *personTally) add(boxes []porch.Box, areas []porch.Area, w, h int) {
	t.frames++
	for _, b := range boxes {
		if porch.Family(b.Class) != "person" {
			continue
		}
		t.detections++
		if len(areas) > 0 && porch.AreaOf(areas, b, w, h) == "" {
			t.outside++
			if t.firstOutside == "" { // its feet, and its height, as parts of the picture
				t.firstOutside = fmt.Sprintf("x=%.2f y=%.2f height=%.2f", float64(b.X0+b.X1)/2/float64(w),
					float64(b.Y1)/float64(h), float64(b.Y1-b.Y0)/float64(h))
			}
		}
	}
}
