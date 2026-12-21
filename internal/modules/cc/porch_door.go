package cc

import (
	"bytes"
	"cmp"
	"context"
	"sync/atomic"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/door"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
	"github.com/alexberardi/jarvis-server/internal/modules/notifications"
)

// Door visits in a porch session (docs/cc/door-screener-plan.md slice 1b): an unknown face, or
// a ring, starts a conversation (phone.RunDoor over a door.Call) on the session's own stream,
// whose speaker has a talk connection only while Jarvis speaks
// (decision 2026-12-09-doorbell-talk-on-demand). One speaker, so
// one talker at a time: a greeting and a visit never overlap, and a session holds one visit at
// a time. A recognised member or guest, or an unsure match, is greeted (porch_greet.go); after
// that the session starts no visit from faces, so whoever came with them is not questioned.

// screenActions is what screen mode would do with each category (D12's defaults, D16, D23).
// shortcut: logged only in talk mode; slice 2 makes them actions an admin can change.
var screenActions = map[string]string{
	"sales": "leave", "political": "leave", "religious": "leave", "charity": "leave",
	"delivery": "message", "signature_delivery": "ring", "service": "ring", "personal": "ring",
	"emergency": "emergency", "other": "message",
}

// doorVisit is one conversation at the door.
type doorVisit struct {
	call   *door.Call
	tracks map[int]bool  // the people it is for: it ends when one of them leaves
	snap   *porch.Frame  // a frame of them, for the card; nil until the session's next frame
	settle time.Duration // how long the visit waits before its opening line (doorRingSettle after a ring)
	why    string        // "unknown face" or "ring"
	// alerted: the household was told of an emergency during the visit (doorEmergency), so the
	// visit's own card goes without a second push.
	alerted atomic.Bool
}

// startVisit starts a visit for tracks (a ring may have none) because of why ("unknown face" or
// "ring"), with f as its picture when there is one. It reports whether the trigger was handled
// (started, or not wanted: mode, no speaker): false means try again later (someone is talking).
func (w *doorWatch) startVisit(ctx context.Context, why string, tracks []int, f *porch.Frame) bool {
	m := w.m
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.visit != nil || w.greeting > 0 {
		return false
	}
	if w.visited == nil {
		w.visited = map[int]bool{}
	}
	for _, id := range tracks { // whatever happens now, once per person
		w.visited[id] = true
	}
	mode := m.doorMode(ctx, w.hh)
	switch {
	case mode == doorModeOff:
		return true
	case mode == doorModeWatch:
		m.deps.Log.Info("door: watch mode: would have talked to the visitor", "device", w.dev, "why", why)
		return true
	case w.live == nil || !w.live.HasSpeaker():
		m.deps.Log.Info("door: no visit: the camera has no speaker", "device", w.dev, "why", why)
		return true
	case m.runDoor == nil && m.phone == nil:
		return true
	}
	v := &doorVisit{tracks: map[int]bool{}, why: why}
	for _, id := range tracks {
		v.tracks[id] = true
	}
	if f != nil {
		v.snap = copyFrame(*f)
	}
	if why == "ring" {
		v.settle = cmp.Or(m.porch.ringSettle, doorRingSettle)
	}
	id := uuid4()
	v.call = door.NewCall(w.live, id, m.deps.Log)
	w.visit = v
	hh, dev, lv := w.hh, w.dev, w.live
	if !m.background("door visit", func() { w.runVisit(ctx, hh, dev, lv, mode, v) }) {
		v.call.Close()
		w.visit = nil
		return true
	}
	m.deps.Log.Info("door: visit started", "device", dev, "visit", id, "why", why, "mode", mode)
	return true
}

// runVisit holds the conversation, then posts its card to the household with the visit's picture.
func (w *doorWatch) runVisit(ctx context.Context, hh, dev string, lv *camera.Live, mode string, v *doorVisit) {
	m := w.m
	run := m.runDoor
	if run == nil {
		run = m.phone.RunDoor
	}
	v.call.OnEmergency(func(msg string) { w.doorEmergency(ctx, hh, dev, v, msg) })
	if v.settle > 0 {
		v.call.HoldSpeaker(time.Now().Add(v.settle)) // the opening line is made meanwhile
	}
	dv, err := run(ctx, hh, v.call) // closes the call
	v.call.Close()
	w.mu.Lock()
	w.visit = nil
	snap := v.snap
	w.mu.Unlock()
	if err != nil {
		m.deps.Log.Warn("door: visit failed", "device", dev, "visit", v.call.ID(), "err", err)
		return
	}
	action := screenActions[dv.Category]
	if mode == doorModeTalk {
		m.deps.Log.Info("door: visit over", "device", dev, "visit", v.call.ID(), "category", dv.Category,
			"message", dv.Message != "", "screen_would", action)
	} else { // shortcut: screen mode acts like talk until slice 2 adds the actions
		m.deps.Log.Info("door: visit over; actions are not built yet", "device", dev, "visit", v.call.ID(),
			"category", dv.Category, "message", dv.Message != "", "action", action)
	}
	title, summary, body := dv.Card()
	var entity string
	_ = m.deps.DB.Read.QueryRowContext(ctx, `SELECT entity_id FROM cc_devices WHERE id = ? AND household_id = ?`, dev, hh).Scan(&entity)
	in := notifications.NewInboxItem{HouseholdID: hh, Title: title, Summary: summary, Body: body, Category: doorbellCategory,
		Metadata: map[string]any{"entity_id": entity, "device_id": dev, "door_category": dv.Category, "visit_id": v.call.ID()}}
	pctx := context.WithoutCancel(ctx) // the visit is over: its card goes out even at shutdown
	if up, ok := m.Notify.(inboxAttacher); ok && snap != nil {
		if a, err := up.UploadInboxAttachment(pctx, cameraAttachmentOwner, hh, "image/jpeg", bytes.NewReader(frameJPEG(*snap))); err == nil {
			in.AttachmentIDs, in.AttachmentOwner = []string{a.ID}, cameraAttachmentOwner
		} else {
			m.deps.Log.Warn("door: visit picture not stored", "device", dev, "err", err)
		}
	}
	if _, err := m.postInboxItemWith(pctx, in, !v.alerted.Load(), "household"); err != nil {
		m.deps.Log.Warn("door: visit card not posted", "device", dev, "err", err)
	}
}

// doorRingSettle is how long a visit started by the button waits before speaking. Right after
// a press the Reolink D340W plays its own ring and silently drops talk audio (Jarvis's opening
// line was accepted packet for packet and never heard, 2026-12-08); the length is measured at
// the door, not documented.
const doorRingSettle = 2 * time.Second

// doorEmergency tells the household the moment a visitor's conversation names an emergency
// (D17): a card with what they said so far and the visit's picture, and a high-priority push.
// The visit goes on; its own card follows with the whole transcript.
func (w *doorWatch) doorEmergency(ctx context.Context, hh, dev string, v *doorVisit, msg string) {
	m := w.m
	v.alerted.Store(true) // first: the visit's own card (an emergency ends it at once) pushes no second time
	var camName, entity string
	_ = m.deps.DB.Read.QueryRowContext(ctx, `SELECT name, entity_id FROM cc_devices WHERE id = ? AND household_id = ?`,
		dev, hh).Scan(&camName, &entity)
	summary := "A visitor at " + cmp.Or(camName, "the door") + " says someone is hurt or in danger."
	if msg != "" {
		summary = "A visitor at " + cmp.Or(camName, "the door") + " says: " + msg
	}
	in := notifications.NewInboxItem{HouseholdID: hh, Title: "🚨 Emergency at the door", Summary: summary,
		Body:     summary + "\n\n_Jarvis is still talking to them. What the visitor said is their own claim: Jarvis cannot verify it._",
		Category: doorbellCategory, Metadata: map[string]any{"entity_id": entity, "device_id": dev, "door_category": "emergency",
			"visit_id": v.call.ID(), "during_visit": true}}
	w.mu.Lock()
	snap := v.snap
	w.mu.Unlock()
	pctx := context.WithoutCancel(ctx)
	if up, ok := m.Notify.(inboxAttacher); ok && snap != nil {
		if a, err := up.UploadInboxAttachment(pctx, cameraAttachmentOwner, hh, "image/jpeg", bytes.NewReader(frameJPEG(*snap))); err == nil {
			in.AttachmentIDs, in.AttachmentOwner = []string{a.ID}, cameraAttachmentOwner
		}
	}
	if _, err := m.postInboxItemWith(pctx, in, true, "household"); err != nil {
		m.deps.Log.Warn("door: emergency card not posted", "device", dev, "err", err)
		v.alerted.Store(false) // the visit's own card pushes instead
		return
	}
	m.deps.Log.Info("door: emergency: household told during the visit", "device", dev, "visit", v.call.ID())
}

// ring starts a visit for whoever rang: the people in sight, unless one of them already had a
// visit this session (one per person), or someone was recognised by name this session.
func (w *doorWatch) ring(ctx context.Context, seen []porch.Track) {
	if w.live != nil {
		w.live.Rang() // the press broke any open talk connection; speak on a fresh one
	}
	w.m.greets.forget(strangerKey(w.hh, w.dev)) // a ring is a new visit: the next stranger is told
	w.mu.Lock()
	v := w.visit
	w.mu.Unlock()
	if v != nil { // the doorbell drops what Jarvis says just after a press: say it again after
		v.call.Rang(time.Now().Add(cmp.Or(w.m.porch.ringSettle, doorRingSettle)))
	}
	w.mu.Lock()
	named := w.named
	w.mu.Unlock()
	if named { // the user, 2026-12-09: someone Jarvis knows by name rings like a normal doorbell
		w.m.deps.Log.Info("door: a ring from someone recognised; no visit", "device", w.dev)
		return
	}
	var people []int
	for _, k := range seen {
		if porch.Family(k.Class) != "person" {
			continue
		}
		w.mu.Lock()
		had := w.visited[k.ID]
		w.mu.Unlock()
		if had {
			w.m.deps.Log.Info("door: a ring from someone already talked to; no second visit", "device", w.dev)
			return
		}
		people = append(people, k.ID)
	}
	w.mu.Lock()
	greeting := w.visit == nil && w.greeting > 0
	if greeting { // the doorbell swallows the greeting anyway: stop it and talk once it has
		w.rang = &pendingRing{ctx: ctx, people: people}
		if w.stopHush != nil {
			w.stopHush()
		}
	}
	w.mu.Unlock()
	if greeting {
		w.m.deps.Log.Info("door: a ring during a greeting; stopping it for the visit", "device", w.dev)
		return
	}
	if !w.startVisit(ctx, "ring", people, nil) {
		w.m.deps.Log.Info("door: a ring while Jarvis is talking at the door; no visit", "device", w.dev)
	}
}

// muteRing keeps the doorbell's outdoor chime quiet while the session runs, when Jarvis would
// answer a press (talk or screen mode, a speaker): a stranger's press rings only indoors
// (the user, 2026-12-09). Someone recognised by name lets it ring again (ringAgain).
// shortcut: a person who presses before the session opens still rings outdoors.
func (w *doorWatch) muteRing(ctx context.Context) {
	if w.live == nil || !w.live.HasSpeaker() || (w.m.runDoor == nil && w.m.phone == nil) {
		return
	}
	if mode := w.m.doorMode(ctx, w.hh); mode == doorModeOff || mode == doorModeWatch {
		return
	}
	release, ok := w.live.MuteRing()
	if !ok {
		release()
		w.m.deps.Log.Warn("door: the outdoor chime can't be muted (no talk connection)", "device", w.dev)
		return
	}
	w.mu.Lock()
	w.unmute = release
	w.mu.Unlock()
	w.m.deps.Log.Info("door: outdoor chime muted for the session", "device", w.dev)
}

// ringAgain lets the outdoor chime ring again: someone was recognised, or the session is over.
func (w *doorWatch) ringAgain() {
	w.mu.Lock()
	release := w.unmute
	w.unmute = nil
	w.mu.Unlock()
	if release != nil {
		release()
		w.m.deps.Log.Info("door: outdoor chime unmuted", "device", w.dev)
	}
}

// frame gives a visit started before any frame (a ring) its picture.
func (w *doorWatch) frame(f porch.Frame) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.visit != nil && w.visit.snap == nil {
		w.visit.snap = copyFrame(f)
	}
}

// gone ends the visit of a person who left.
func (w *doorWatch) gone(id int) {
	w.mu.Lock()
	v := w.visit
	theirs := v != nil && v.tracks[id]
	w.mu.Unlock()
	if theirs {
		w.m.deps.Log.Info("door: the visitor left; ending the visit", "device", w.dev, "visit", v.call.ID())
		v.call.Close()
	}
}

// recognised ends a visit started by an unknown face: someone was recognised, so that face was
// most likely theirs in poor frames (a member scored 0.30 before 0.60, 2026-12-09), or their
// companion's, whom a greeted session does not question. A ring's visit goes on.
func (w *doorWatch) recognised() {
	w.mu.Lock()
	v := w.visit
	mine := v != nil && v.why == "unknown face"
	w.mu.Unlock()
	if mine {
		w.m.deps.Log.Info("door: someone was recognised; ending the visit", "device", w.dev, "visit", v.call.ID())
		v.call.Close()
	}
}

// talking reports whether a visit is running: the session stays open for it.
func (w *doorWatch) talking() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.visit != nil
}

// end closes the running visit: the session is over.
func (w *doorWatch) end() {
	w.mu.Lock()
	v := w.visit
	w.rang = nil // the session is over: no visit for a ring held during a greeting
	if w.stopHush != nil {
		w.stopHush()
	}
	w.mu.Unlock()
	if v != nil {
		v.call.Close()
	}
	w.ringAgain()
}

// greet runs fn (a greeting, or a recognised person's signal and greeting) on its own goroutine,
// with the camera to speak on, or nil while a visit is talking. No visit starts meanwhile.
func (w *doorWatch) greet(what string, fn func(hush context.Context, lv *camera.Live)) {
	w.mu.Lock()
	lv := w.live
	if w.visit != nil {
		lv = nil
		w.m.deps.Log.Info("door: no greeting: a visit is talking", "device", w.dev)
	} else {
		w.greeting++
	}
	if w.hush == nil || w.hush.Err() != nil {
		w.hush, w.stopHush = context.WithCancel(context.Background())
	}
	hush := w.hush
	w.welcomed = true
	w.mu.Unlock()
	done := func() {
		if lv == nil {
			return
		}
		w.mu.Lock()
		w.greeting--
		r := w.rang
		if w.greeting > 0 {
			r = nil
		} else {
			w.rang = nil
		}
		w.mu.Unlock()
		if r != nil && !w.startVisit(r.ctx, "ring", r.people, nil) {
			w.m.deps.Log.Info("door: a ring while Jarvis is talking at the door; no visit", "device", w.dev)
		}
	}
	if !w.m.background(what, func() { defer done(); fn(hush, lv) }) {
		done()
	}
}

func copyFrame(f porch.Frame) *porch.Frame {
	return &porch.Frame{W: f.W, H: f.H, N: f.N, RGB: bytes.Clone(f.RGB)}
}
