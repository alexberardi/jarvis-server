package cc

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/door"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/faces"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/parse"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/phone/live"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"
	"github.com/alexberardi/jarvis-server/internal/modules/llm"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
)

// A member or guest recognised at a porch camera (docs/decisions/2026-12-07-door-face-signal.md):
// a doorbell.face signal once per visit, for routines, and a greeting on the camera's speaker
// with a per-person backoff. Unknown faces get neither; an unsure match (a member or guest not
// clearly the one, or without a face in the visit's light: 2026-12-07-light-aware-faces) gets a
// greeting without a name and, like an unknown face, doorbell.stranger, told without a name.

const (
	doorFaceKind = "doorbell.face"
	// doorStrangerKind is a person whose face matches no member or guest, once per visit.
	doorStrangerKind = "doorbell.stranger"
	greetBackoff     = 15 * time.Minute
	doorFaceTTL      = 15 * time.Minute
)

// doorGreets remembers when each person was last greeted, and greetings written ahead (while a
// session matches faces, so only TTS remains after a match); the zero value is ready.
type doorGreets struct {
	mu   sync.Mutex
	last map[string]time.Time
	prep map[string]*greetPrep
}

// greetFresh is how long a greeting written ahead may wait to be used: its time of day holds.
const greetFresh = 10 * time.Minute

// greetPrepMax caps the greetings one session writes ahead. shortcut: members first, then the
// first guests; rank guests by recent visits if households enrol many.
const greetPrepMax = 8

// greetPrep is one greeting written and spoken ahead: text and speech (doorSpeech's mu-law, nil
// when TTS failed) are set before done closes ("" for none).
type greetPrep struct {
	done   chan struct{}
	text   string
	speech []byte
	at     time.Time
}

// recent reports whether key was greeted within the backoff, without recording anything.
func (g *doorGreets) recent(key string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	t, ok := g.last[key]
	return ok && now.Sub(t) < greetBackoff
}

// claim returns a new greetPrep for key to fill, or nil when a fresh one is kept or under way.
func (g *doorGreets) claim(key string, now time.Time) *greetPrep {
	g.mu.Lock()
	defer g.mu.Unlock()
	if p := g.prep[key]; p != nil && now.Sub(p.at) < greetFresh {
		return nil
	}
	if g.prep == nil {
		g.prep = map[string]*greetPrep{}
	}
	p := &greetPrep{done: make(chan struct{}), at: now}
	g.prep[key] = p
	return p
}

// take removes key's greeting written ahead and returns it if it is fresh (it may still be
// being written: wait on done). Each is used once, so the next visit gets another.
func (g *doorGreets) take(key string, now time.Time) *greetPrep {
	g.mu.Lock()
	defer g.mu.Unlock()
	p := g.prep[key]
	delete(g.prep, key)
	if p == nil || now.Sub(p.at) >= greetFresh {
		return nil
	}
	return p
}

// due reports whether key may be greeted at now, and if so records it.
func (g *doorGreets) due(key string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if t, ok := g.last[key]; ok && now.Sub(t) < greetBackoff {
		return false
	}
	if g.last == nil {
		g.last = map[string]time.Time{}
	}
	g.last[key] = now
	return true
}

// forget drops key's last time, so it is due again.
func (g *doorGreets) forget(key string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.last, key)
}

// strangerKey is the per-doorbell backoff of the doorbell.stranger alert, unknown or unsure alike:
// a person who stays in view through several sessions is one alert, not one per session (loop #7).
func strangerKey(hh, dev string) string { return hh + ":alert-stranger:" + dev }

// Naming at the door (decision 2026-12-07-light-aware-faces).
const (
	// faceMargin is how far ahead of every other member and guest the best one must be to be
	// named: two people this close is a guess, not a match.
	faceMargin = 0.08
	// faceGuessesMax is how many guesses "Who was this?" offers.
	faceGuessesMax = 3
	// nameFloor is the least similarity Jarvis names anyone at: a wrong name is worse than none
	// (the user, 2026-12-10). It unmutes the doorbell, skips screening and ends a visitor's
	// conversation. faces.SameFace lets look-alikes through: a relative matched the user at 0.38
	// and 0.40 by day, 0.43 and 0.46 at night, while the user scores 0.49 to 0.63.
	nameFloor = 0.50
)

// faceGuess is one known person's best similarity to a visit's faces.
type faceGuess struct {
	faces.Enrolled // Kind and PersonID
	Sim            float32
	SameLight      bool // they have a face in the visit's light
}

// faceMatch is everyone a visit's faces are like, in the visit's light.
type faceMatch struct {
	Light string
	// People is each known person, closest first: those clearing faces.SameFace before the rest,
	// and a member or guest before a stranger's group (faces.Better).
	People []faceGuess
}

// matchFaces is each known person's best similarity to any of a visit's samples. The visit's
// light is its best sample's.
func matchFaces(known []faces.Enrolled, samples []faceSample) faceMatch {
	v := faceMatch{Light: faces.Day}
	if len(samples) > 0 {
		v.Light = cmp.Or(samples[0].light, faces.Day)
	}
	at := map[string]int{}
	for _, k := range known {
		key := k.Kind + ":" + k.PersonID
		i, ok := at[key]
		if !ok {
			i = len(v.People)
			at[key] = i
			v.People = append(v.People, faceGuess{Enrolled: faces.Enrolled{Kind: k.Kind, PersonID: k.PersonID}, Sim: -2})
		}
		p := &v.People[i]
		if k.Light == v.Light {
			p.SameLight = true
		}
		for _, s := range samples {
			p.Sim = max(p.Sim, faces.Similarity(s.emb, k.Embedding))
		}
	}
	sort.SliceStable(v.People, func(i, j int) bool {
		a, b := v.People[i], v.People[j]
		if ca, cb := a.Sim >= faces.SameFace, b.Sim >= faces.SameFace; ca != cb {
			return ca
		}
		return faces.Better(a.Enrolled, a.Sim, b.Enrolled, b.Sim)
	})
	return v
}

// best is the closest person clearing faces.SameFace.
func (v faceMatch) best() (faceGuess, bool) {
	if len(v.People) == 0 || v.People[0].Sim < faces.SameFace {
		return faceGuess{}, false
	}
	return v.People[0], true
}

// named reports whether the best is a member or guest Jarvis may name: they have a face in the
// visit's light, match at nameFloor or more, and no other member or guest is within faceMargin,
// whether or not they clear faces.SameFace.
func (v faceMatch) named() bool {
	b, ok := v.best()
	if !ok || b.Kind == "unknown" || !b.SameLight {
		return false
	}
	if b.Sim < nameFloor {
		return false
	}
	g := v.guesses()
	return len(g) < 2 || b.Sim-g[1].Sim >= faceMargin
}

// unsure reports whether the best is a member or guest who isn't named.
func (v faceMatch) unsure() bool {
	b, ok := v.best()
	return ok && b.Kind != "unknown" && !v.named()
}

// guesses is the members and guests clearing faces.SameFace, or within faceMargin of the best
// even below it (a member whose night face scores under the threshold still competes: 21:01),
// closest first, at most faceGuessesMax.
func (v faceMatch) guesses() []faceGuess {
	floor := float32(faces.SameFace)
	if b, ok := v.best(); ok {
		floor = min(floor, b.Sim-faceMargin)
	}
	var out []faceGuess
	for _, p := range v.People {
		if p.Sim >= floor && p.Kind != "unknown" && len(out) < faceGuessesMax {
			out = append(out, p)
		}
	}
	return out
}

// stranger is the closest stranger's group clearing faces.SameFace.
func (v faceMatch) stranger() (faceGuess, bool) {
	for _, p := range v.People {
		if p.Sim >= faces.SameFace && p.Kind == "unknown" {
			return p, true
		}
	}
	return faceGuess{}, false
}

// verdict is named, unsure, stranger (a stranger's group) or none.
func (v faceMatch) verdict() string {
	switch b, ok := v.best(); {
	case v.named():
		return "named"
	case v.unsure():
		return "unsure"
	case ok && b.Kind == "unknown":
		return "stranger"
	}
	return "none"
}

// logFaceMatch logs a match's verdict, light, winner and runner-up, so a wrong or a nameless
// greeting can be explained from the log. at is where (the live watch or the logged visit), of
// what (a device or an event).
func (m *Module) logFaceMatch(at, of string, v faceMatch) {
	args := []any{"at", at, "of", of, "verdict", v.verdict(), "light", v.Light}
	for i, role := range []string{"winner", "runner_up"} {
		if i < len(v.People) {
			p := v.People[i]
			args = append(args, role, fmt.Sprintf("%s %.2f", p.Kind, p.Sim), role+"_same_light", p.SameLight)
		}
	}
	m.deps.Log.Info("porch: face match", args...)
}

// doorWatch recognises people while a session runs, so the greeting comes as they arrive, not
// when the visit is logged after they've gone.
type doorWatch struct {
	m       *Module
	hh, dev string
	model   string
	live    *camera.Live
	known   []faces.Enrolled
	loaded  bool
	noFaces bool         // the known faces didn't load: no one counts as unknown
	greeted map[int]bool // tracks recognised by name
	// An unsure track keeps being matched: firstFace is when a track was first matched, nameless
	// the tracks greeted without a name.
	firstFace map[int]time.Time
	nameless  map[int]bool

	// The door's one speaker (porch_door.go); check, ring and gone run on the session's goroutine,
	// greetings and visits on their own.
	mu        sync.Mutex
	visit     *doorVisit   // the conversation running, if any
	greeting  int          // greetings being written or played
	welcomed  bool         // someone was recognised this session: no visit from faces now
	named     bool         // a member or guest was recognised by name: their ring is not screened either
	unmute    func()       // lets the outdoor chime ring again (muteRing); nil when not muted
	visited   map[int]bool // tracks a visit was started for (or would have been, by mode)
	strangers map[int]bool // tracks doorbell.stranger was raised for
	// hush stops the greetings playing (a ring: the doorbell swallows them, and the visitor
	// is waiting to talk); nil when none was started since the last one.
	hush     context.Context
	stopHush context.CancelFunc
	rang     *pendingRing // a ring that came during a greeting: its visit starts when that ends
}

// pendingRing is a ring held until the greeting it interrupted has stopped.
type pendingRing struct {
	ctx    context.Context
	people []int
}

// prepare starts writing a greeting for each member and guest who may be recognised (not
// greeted within the backoff), when the session opens: the model's ~1 s then overlaps the
// stream and the matching instead of following them. It runs beside the session (its own read
// of the known faces), so it never holds the session up.
func (w *doorWatch) prepare(ctx context.Context) {
	m := w.m
	if w.live == nil || !w.live.HasSpeaker() || m.TTS == nil {
		return // no greeting
	}
	// The nameless greeting (an unsure match, decision 2026-12-07-light-aware-faces) needs no
	// model, but its TTS is ~0.6 s at the door: speak it ahead too.
	if key := w.hh + ":unsure:" + w.dev; !m.greets.recent(key, m.now()) {
		if p := m.greets.claim(key, m.now()); p != nil && !m.background("door greeting", func() {
			defer close(p.done)
			p.text = m.doorGreeting(context.Background(), w.hh, "", false)
			p.speech = m.doorSpeech(context.Background(), p.text)
		}) {
			close(p.done)
		}
	}
	if m.LLM == nil {
		return // only the fallback, which needs no writing
	}
	known, err := m.knownFaces(ctx, w.hh, w.model, false)
	if err != nil {
		return // check logs it
	}
	people := make([]faces.Enrolled, 0, len(known))
	for _, kind := range []string{"member", "guest"} {
		for _, k := range known {
			if k.Kind == kind {
				people = append(people, k)
			}
		}
	}
	now := m.now()
	seen := map[string]bool{}
	for _, who := range people {
		key := w.hh + ":" + faceSubject(who)
		if seen[key] || len(seen) == greetPrepMax {
			continue
		}
		seen[key] = true
		if m.greets.recent(key, now) {
			continue
		}
		p := m.greets.claim(key, now)
		if p == nil {
			continue
		}
		name, member, hh := m.doorFaceName(ctx, w.hh, who), who.Kind == "member", w.hh
		if !m.background("door greeting", func() {
			defer close(p.done)
			p.text = m.doorGreeting(context.Background(), hh, name, member)
			p.speech = m.doorSpeech(context.Background(), p.text) // TTS's ~0.5 s off the clock too
		}) {
			close(p.done) // shutting down: doorFace writes its own
		}
	}
}

// check matches the faces of confirmed people: a member or guest is greeted, and an unknown face
// (a stranger, or no match at all, once faceSamples faces are in) starts a visit (porch_door.go).
// f is the frame being looked at, the visit's picture.
func (w *doorWatch) check(ctx context.Context, faceOf map[int][]faceSample, confirmed map[int]bool, f porch.Frame) {
	for id, samples := range faceOf {
		if len(samples) == 0 || w.greeted[id] || !confirmed[id] {
			continue
		}
		if !w.loaded {
			w.loaded = true
			known, err := w.m.knownFaces(ctx, w.hh, w.model, false)
			if err != nil {
				w.noFaces = true
				w.m.deps.Log.Warn("porch: known faces unavailable; no greeting", "device", w.dev, "err", err)
			}
			w.known = known
		}
		m, hh, dev := w.m, w.hh, w.dev
		if w.firstFace == nil {
			w.firstFace, w.nameless, w.greeted = map[int]time.Time{}, map[int]bool{}, map[int]bool{}
		}
		first, seen := w.firstFace[id]
		if !seen {
			first = m.now()
			w.firstFace[id] = first
		}
		match := matchFaces(w.known, samples)
		named, unsure := match.named(), match.unsure()
		if !named && !unsure {
			if !w.nameless[id] { // greeted without a name already: not a visit either
				w.unknown(ctx, id, len(samples), match, f)
			}
			continue
		}
		if !named {
			// Not final (2026-12-22): wait for the track's later faces, which may name them.
			if w.nameless[id] || (len(samples) < faceSamples && m.now().Sub(first) < unsureWait) {
				continue
			}
			w.nameless[id] = true
			m.logFaceMatch("door", dev, match)
			// Unsure (decision 2026-12-07-light-aware-faces): a greeting without a name, and no
			// doorbell.face, so no routine (an unlock) fires on a guess. Not a visit either: an
			// unsure match is most often a member or guest in poor light, who should not be asked
			// at their own door what brings them by; a stranger who rings still gets one.
			// One nameless greeting per doorbell per greetBackoff: the guesses change from one
			// session to the next, and a key made of them greeted the same person twice.
			key := "unsure:" + dev
			w.greet("door greeting", func(ctx context.Context, lv *camera.Live) { m.greetAtDoor(ctx, hh, dev, lv, key, "", false) })
			// Nor a doorbell.face, but someone is at the door: the "Someone I don't know" alert
			// without a name (the user, 2026-12-12), once per doorbell per greetBackoff like the
			// greeting, and not when someone was named this session (they had their alert).
			w.mu.Lock()
			skip := w.named || w.noFaces
			w.mu.Unlock()
			if !skip && m.greets.due(strangerKey(hh, dev), m.now()) {
				pic := copyFrame(f)
				m.background("doorbell.stranger", func() { m.doorStranger(context.Background(), hh, dev, pic, true) })
			}
			continue
		}
		w.greeted[id] = true
		m.logFaceMatch("door", dev, match)
		b, _ := match.best()
		w.mu.Lock()
		w.named = true
		w.mu.Unlock()
		w.ringAgain() // their press rings outdoors like at any doorbell
		w.recognised()
		speak := !w.nameless[id] // greeted once already, without the name
		w.greet("door face", func(ctx context.Context, lv *camera.Live) { m.doorFace(ctx, hh, dev, lv, b.Enrolled, b.Sim, speak) })
	}
}

// unknown starts a visit for track id, a face matching no member or guest, once it has a full set
// of faces (one poor frame of a member must not start a conversation) and nobody was recognised
// this session. An unknown face seen during a visit was there for it: no visit of its own after,
// and it becomes the visitor of a visit that has none yet (a ring before anyone was tracked).
func (w *doorWatch) unknown(ctx context.Context, id, n int, match faceMatch, f porch.Frame) {
	w.mu.Lock()
	if v := w.visit; v != nil && !w.visited[id] {
		w.visited[id] = true
		if len(v.tracks) == 0 {
			v.tracks[id] = true
		}
	}
	skip := w.visited[id] || w.welcomed || w.noFaces
	// due last: it records the alert, so only one that would be raised may consume it
	raise := !skip && n >= faceSamples && !w.strangers[id] && w.m.greets.due(strangerKey(w.hh, w.dev), w.m.now())
	if raise {
		if w.strangers == nil {
			w.strangers = map[int]bool{}
		}
		w.strangers[id] = true
	}
	w.mu.Unlock()
	if skip || n < faceSamples {
		return
	}
	if raise {
		m, hh, dev, pic := w.m, w.hh, w.dev, copyFrame(f)
		m.background("doorbell.stranger", func() { m.doorStranger(context.Background(), hh, dev, pic, false) })
	}
	if w.startVisit(ctx, "unknown face", []int{id}, &f) {
		w.m.logFaceMatch("door", w.dev, match)
	}
}

// doorStranger raises doorbell.stranger for one visit: someone whose face matched no member or
// guest, or (unsure) one Jarvis can't name with confidence, told without a guess at who. The
// picture is stored only when a rule will push it.
func (m *Module) doorStranger(ctx context.Context, hh, dev string, f *porch.Frame, unsure bool) {
	var camName, entity string
	_ = m.deps.DB.Read.QueryRowContext(ctx, `SELECT name, entity_id FROM cc_devices WHERE id = ? AND household_id = ?`,
		dev, hh).Scan(&camName, &entity)
	camName = cmp.Or(camName, "the door")
	facts := pyjson.NewObject()
	facts.Set("camera", camName)
	facts.Set("device_id", dev)
	facts.Set("entity_id", entity)
	facts.Set("event_id", uuid4()) // once per visit: the automation dedup keys on it
	summary := "Someone you don't know is at " + camName
	if unsure {
		summary = "Someone is at " + camName
	}
	if _, err := m.saveSignal(ctx, newSignal{HouseholdID: hh, SourceKey: doorStrangerKind + ":" + dev, Kind: doorStrangerKind,
		Summary: &summary, Facts: facts, TTL: doorFaceTTL, SourceAgent: "porch"}); err != nil {
		m.deps.Log.Warn("porch: doorbell.stranger not saved", "device", dev, "err", err)
		return
	}
	rc := reactionCtx{HouseholdID: hh, Kind: doorStrangerKind, Facts: factsText(facts), Summary: summary}
	if r := m.enabledRule(ctx, hh, doorStrangerKind, nil); r != nil && r.Push && f != nil {
		if up, ok := m.Notify.(inboxAttacher); ok {
			if a, err := up.UploadInboxAttachment(ctx, cameraAttachmentOwner, hh, "image/jpeg", bytes.NewReader(frameJPEG(*f))); err == nil {
				rc.Picture = a.ID
			} else {
				m.deps.Log.Warn("porch: stranger picture not stored", "device", dev, "err", err)
			}
		}
	}
	m.dispatchSignal(rc)
	m.deps.Log.Info("porch: someone unknown at the door", "device", dev, "unsure", unsure)
}

// doorFace raises doorbell.face for one visit and, when speak, greets the person unless they were greeted
// within greetBackoff.
func (m *Module) doorFace(hush context.Context, hh, dev string, lv *camera.Live, who faces.Enrolled, sim float32, speak bool) {
	ctx := context.WithoutCancel(hush) // a ring stops the greeting, not the signal
	name := m.doorFaceName(ctx, hh, who)
	var camName, entity string
	_ = m.deps.DB.Read.QueryRowContext(ctx, `SELECT name, entity_id FROM cc_devices WHERE id = ? AND household_id = ?`,
		dev, hh).Scan(&camName, &entity)
	if camName == "" {
		camName = "the door"
	}
	facts := pyjson.NewObject()
	facts.Set("person_kind", who.Kind)
	facts.Set("name", name)
	var userID *int64
	subject := faceSubject(who)
	if who.Kind == "member" {
		if uid, err := strconv.ParseInt(who.PersonID, 10, 64); err == nil {
			userID = &uid
			facts.Set("user_id", big.NewInt(uid))
		}
	} else {
		facts.Set("guest_id", who.PersonID)
	}
	facts.Set("camera", camName)
	facts.Set("device_id", dev)
	facts.Set("entity_id", entity)
	facts.Set("similarity", fmt.Sprintf("%.2f", sim))
	facts.Set("event_id", uuid4()) // once per visit: the automation dedup keys on it
	summary := name + " is at " + camName
	if _, err := m.saveSignal(ctx, newSignal{HouseholdID: hh, SourceKey: doorFaceKind + ":" + dev + ":" + subject, Kind: doorFaceKind,
		Subject: &subject, Summary: &summary, Facts: facts, UserID: userID, TTL: doorFaceTTL, SourceAgent: "porch"}); err != nil {
		m.deps.Log.Warn("porch: doorbell.face not saved", "device", dev, "err", err)
	} else {
		m.dispatchSignal(reactionCtx{HouseholdID: hh, UserID: userID, Kind: doorFaceKind, Facts: factsText(facts), Summary: summary})
	}
	m.deps.Log.Info("porch: recognised", "device", dev, "kind", who.Kind, "similarity", fmt.Sprintf("%.2f", sim))
	if !speak {
		return
	}
	m.greetAtDoor(hush, hh, dev, lv, subject, name, who.Kind == "member")
}

// greetAtDoor greets subject (a person's faceSubject, or an unsure match's key) on the camera's
// speaker by name, or without one when name is "", unless they were greeted within greetBackoff.
func (m *Module) greetAtDoor(ctx context.Context, hh, dev string, lv *camera.Live, subject, name string, member bool) {
	if !m.greets.due(hh+":"+subject, m.now()) {
		m.deps.Log.Info("porch: greeted recently; not again", "device", dev, "subject", subject)
		return
	}
	if lv == nil || !lv.HasSpeaker() || m.TTS == nil {
		return
	}
	text, ahead := "", false
	var speech []byte
	if p := m.greets.take(hh+":"+subject, m.now()); p != nil {
		select {
		case <-p.done: // written and spoken ahead (doorWatch.prepare)
			text, speech, ahead = p.text, p.speech, p.speech != nil
		case <-ctx.Done():
		}
	}
	if text == "" {
		text = m.doorGreeting(ctx, hh, name, member)
	}
	if speech == nil {
		speech = m.doorSpeech(ctx, text)
	}
	if ctx.Err() != nil {
		m.deps.Log.Info("porch: greeting stopped: the doorbell rang", "device", dev)
		return
	}
	if sent := m.playAtDoor(ctx, lv, text, speech, ahead); !sent {
		m.deps.Log.Warn("porch: greeting not played (speaker busy or no audio)", "device", dev)
		return
	}
	m.deps.Log.Info("porch: greeted", "device", dev, "subject", subject)
}

// faceSubject is who a recognised face is, as the signal's subject: user:<id> for a member,
// <kind>:<id> otherwise.
func faceSubject(who faces.Enrolled) string {
	if who.Kind == "member" {
		if _, err := strconv.ParseInt(who.PersonID, 10, 64); err == nil {
			return "user:" + who.PersonID
		}
	}
	return who.Kind + ":" + who.PersonID
}

func (m *Module) doorFaceName(ctx context.Context, hh string, who faces.Enrolled) string {
	return cmp.Or(m.faceName(ctx, hh, who), "there")
}

// faceName is a member's or guest's name, or "" when unknown.
func (m *Module) faceName(ctx context.Context, hh string, who faces.Enrolled) string {
	var name string
	if who.Kind == "member" {
		if uid, err := strconv.ParseInt(who.PersonID, 10, 64); err == nil {
			name = m.userName(ctx, uid)
		}
	} else {
		_ = m.deps.DB.Read.QueryRowContext(ctx, `SELECT name FROM cc_faces_people WHERE household_id = ? AND id = ?`,
			hh, who.PersonID).Scan(&name)
	}
	return name
}

// doorGreeting is a short, varied greeting by name (like the wake response); "Hello, <name>."
// when the model is unavailable. Without a name (an unsure match) it is a fixed "Good evening,
// welcome." for the time of day: the model isn't asked, so it can't guess a name either.
func (m *Module) doorGreeting(ctx context.Context, hh, name string, member bool) string {
	part := "evening"
	switch h := m.now().In(m.householdLocation(ctx, hh)).Hour(); { // the household's hour, not the server's (UTC on most)
	case h >= 5 && h < 12:
		part = "morning"
	case h >= 12 && h < 17:
		part = "afternoon"
	case h < 5:
		part = "night"
	}
	if name == "" {
		if part == "night" { // "good night" is a goodbye
			return "Hello, welcome."
		}
		return "Good " + part + ", welcome."
	}
	fallback := "Hello, " + name + "."
	if m.LLM == nil {
		return fallback
	}
	who := "a guest of the household, arriving"
	if member {
		who = "someone who lives here, arriving home"
	}
	user := fmt.Sprintf("Name: %s. They are %s. It is %s.", name, who, part)
	mode, _, _ := m.llmMode(ctx, m.defaultPrefs(ctx))
	if s := mode.UserMessageSuffix(m.householdBool(ctx, settingIncludeThinking, hh)); s != "" {
		user += "\n" + s
	}
	maxTok, temp, off := 20, 1.1, 0
	gctx, cancel := context.WithTimeout(ctx, 8*time.Second) // they're at the door now
	defer cancel()
	resp, err := m.LLM.Chat(gctx, llm.ChatRequest{Label: m.conversationSlot(gctx), MaxTokens: &maxTok, Temperature: &temp, ReasoningBudget: &off,
		Messages: []llm.Message{{Role: "system", Content: llm.TextContent(doorGreetPrompt)}, {Role: "user", Content: llm.TextContent(user)}}})
	if err != nil || resp.Content == "" {
		return fallback
	}
	if text := parse.PyStrip(cleanForTTS(prompts.SanitizeText(resp.Content))); text != "" {
		return text
	}
	return fallback
}

const doorGreetPrompt = "You are Jarvis, the home's voice assistant, speaking through the front " +
	"doorbell's speaker to a person the camera just recognised. Greet them by name with ONE short, " +
	"warm, varied greeting of at most 6 words. Fit the time of day and whether they live here or are " +
	"visiting. Pick something different every time. Reply with JUST the greeting, no quotes.\n\n" +
	"Style examples (riff, don't copy verbatim):\n" +
	"- Welcome home, Sam.\n" +
	"- Evening, Sam. Good to see you.\n" +
	"- Hey Sam, come on in.\n" +
	"- Good morning, Sam.\n" +
	"- Hi Sam, welcome back.\n"

// speakAtDoor plays text on the camera's speaker as 8 kHz mu-law, paced in 20 ms packets like a
// member holding Talk. It reports whether any audio was sent.
func (m *Module) speakAtDoor(ctx context.Context, lv *camera.Live, text string) bool {
	return m.playAtDoor(ctx, lv, text, m.doorSpeech(ctx, text), false)
}

// doorSpeech is text spoken by TTS as 8 kHz mu-law for the doorbell, or nil when TTS failed.
func (m *Module) doorSpeech(ctx context.Context, text string) []byte {
	st, err := m.TTS.Speak(ctx, text)
	if err != nil {
		m.deps.Log.Warn("porch: greeting not synthesised", "err", err)
		return nil
	}
	defer st.Close()
	format := m.TTS.AudioFormat()
	var pcm []int16
	for {
		b, err := st.Next()
		for i := 0; i+1 < len(b); i += 2 * max(1, format.Channels) { // first channel only
			pcm = append(pcm, int16(binary.LittleEndian.Uint16(b[i:])))
		}
		if err != nil {
			break
		}
	}
	if len(pcm) == 0 {
		return nil
	}
	return live.MulawEncode(live.Resample(pcm, format.SampleRate, 8000))
}

// playAtDoor plays speech (doorSpeech's) on the camera's speaker, paced in 20 ms packets like a
// member holding Talk. It reports whether any audio was sent.
func (m *Module) playAtDoor(ctx context.Context, lv *camera.Live, text string, speech []byte, ahead bool) bool {
	if len(speech) == 0 {
		return false
	}
	// A doorbell's speaker can take a moment to wake and cut the start of a short clip: lead in
	// with near-silence that isn't digital silence (Speak drops that), and trail a little.
	ulaw := append(append(door.Hush(door.LeadIn), speech...), door.Hush(door.Trail)...)
	talker := new(int) // this greeting is one talker: a member holding Talk keeps the speaker
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	packets, refused := 0, 0
	for i := 0; i < len(ulaw); i += 160 {
		p := ulaw[i:min(i+160, len(ulaw))]
		if len(bytes.Trim(p, "\xff\x7f")) == 0 { // digital silence (a pause, the TTS's own lead): Speak drops it
			p = door.Hush(time.Duration(len(p)) * time.Second / 8000)
		}
		if lv.Speak(talker, p) {
			packets++
		} else if refused++; i == 0 {
			return false // someone is talking at the door: don't start
		}
		select {
		case <-ctx.Done():
			return packets > 0
		case <-tick.C:
		}
	}
	m.deps.Log.Info("porch: greeting audio", "text", text, "speech_ms", len(speech)/8, "packets", packets, "refused", refused,
		"spoken_ahead", ahead)
	return packets > 0
}
