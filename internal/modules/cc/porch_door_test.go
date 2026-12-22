package cc

import (
	"bytes"
	"context"
	"math"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera/cameratest"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/phone"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
	"github.com/alexberardi/jarvis-server/internal/modules/notifications"
)

// fakeDoor holds door visits in place of phone.RunDoor (whose loop has its own tests on a fake
// call, phone/door_test.go): it says one line on the call, then waits for the call to close (the
// visitor left, the stream or the session ended) and returns its visit.
type fakeDoor struct {
	mu    sync.Mutex
	calls []phone.Call
	visit phone.DoorVisit
}

func (d *fakeDoor) run(_ context.Context, _ string, call phone.Call) (*phone.DoorVisit, error) {
	d.mu.Lock()
	d.calls = append(d.calls, call)
	d.mu.Unlock()
	pcm := make([]int16, 4000) // half a second of 440 Hz at 8 kHz
	for i := range pcm {
		pcm[i] = int16(8000 * math.Sin(2*math.Pi*440*float64(i)/8000))
	}
	if _, err := call.Play(pcm, "opening"); err != nil {
		return nil, err
	}
	<-call.Done()
	v := d.visit
	return &v, nil
}

func (d *fakeDoor) n() int { d.mu.Lock(); defer d.mu.Unlock(); return len(d.calls) }

func (d *fakeDoor) call(i int) phone.Call { d.mu.Lock(); defer d.mu.Unlock(); return d.calls[i] }

// spoke waits until the doorbell's speaker heard more than the lead-in's near-silence.
func spoke(t *testing.T, heard <-chan []byte) {
	t.Helper()
	var got []byte
	for len(bytes.Trim(got, "\xff\x7f\xfe\x7e")) == 0 {
		select {
		case p := <-heard:
			got = append(got, p...)
		case <-time.After(10 * time.Second):
			t.Fatalf("the doorbell's speaker heard only %d bytes of silence", len(got))
		}
	}
}

// silent reports whether the speaker heard nothing for a moment.
func silent(heard <-chan []byte) bool {
	select {
	case <-heard:
		return false
	case <-time.After(300 * time.Millisecond):
		return true
	}
}

// doorTest is a doorWatch on a doorbell's stream (one connection, with the speaker), in a
// household with a member and a guest enrolled.
type doorTest struct {
	*sigEnv
	w     *doorWatch
	door  *fakeDoor
	tone  *toneTTS
	heard <-chan []byte
	bell  *cameratest.Doorbell
	host  string
}

func newDoorTest(t *testing.T, mode string) *doorTest {
	door, tone := &fakeDoor{visit: phone.DoorVisit{Category: "sales", Message: "selling solar panels",
		Summary: "A visitor offered solar panels.", Transcript: []phone.DoorLine{{Speaker: "visitor", Text: "I sell solar panels."}}}}, &toneTTS{}
	se := newSigEnv(t, func(m *Module) {
		m.TTS = tone
		m.LLM = nil
		m.runDoor = door.run
		m.porch.ringSettle = time.Millisecond
	})
	bell := cameratest.ServeDoorbell(t)
	main, heard := bell.Main, bell.Heard
	u, err := url.Parse(main)
	if err != nil {
		t.Fatal(err)
	}
	camera.ForgetConns(u.Host) // a port an earlier test's camera had
	lv, err := camera.StartLive(main, time.Minute, se.m.deps.Log, func() {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lv.Close)
	dev := porchCamera(t, se.env, "hh1")
	facesOn(t, se.env, "hh1", true)
	ctx := context.Background()
	for _, k := range []struct {
		kind, person string
		i            int
	}{{"member", "5", 0}, {"guest", "g1", 1}} {
		if _, err := se.m.addFace(ctx, "hh1", k.kind, k.person, testFaceModel, faceSample{emb: faceUnit(k.i)}); err != nil {
			t.Fatal(err)
		}
	}
	se.set(settingDoorMode, mode, "hh1")
	return &doorTest{sigEnv: se, door: door, tone: tone, heard: heard, bell: bell, host: u.Host,
		w: &doorWatch{m: se.m, hh: "hh1", dev: dev, model: testFaceModel, live: lv}}
}

func faceSamplesOf(i, n int) []faceSample {
	out := make([]faceSample, n)
	for j := range out {
		out[j] = faceSample{emb: faceUnit(i), q: 1}
	}
	return out
}

var doorFrame = porch.Frame{W: 4, H: 4, RGB: make([]byte, 4*4*3)}

// visitCards is the door visits' cards posted (not the ring's own card).
func (dt *doorTest) visitCards() []notifications.NewInboxItem {
	var out []notifications.NewInboxItem
	for _, it := range dt.items() {
		if strings.HasPrefix(it.Title, "🚪") {
			out = append(out, it)
		}
	}
	return out
}

// An unknown visitor in talk mode: once their face has a full set of samples and matches no
// member or guest, Jarvis talks to them on the session's own stream (no second connection); the
// visit ends when they leave, and the household gets the card with the category, the message and
// the visit's picture.
func TestAnUnknownVisitorGetsAConversation(t *testing.T) {
	dt := newDoorTest(t, doorModeTalk)
	ctx := context.Background()
	confirmed := map[int]bool{1: true}

	dt.w.check(ctx, map[int][]faceSample{1: faceSamplesOf(7, 1)}, confirmed, doorFrame) // one face: not sure yet
	if dt.door.n() != 0 {
		t.Fatal("a visit started on one face")
	}
	dt.w.check(ctx, map[int][]faceSample{1: faceSamplesOf(7, faceSamples)}, confirmed, doorFrame)
	waitFor(t, func() bool { return dt.door.n() == 1 })
	spoke(t, dt.heard)
	// The session's stream, and a talk connection of its own while Jarvis speaks (camera/speaker.go).
	if open, peak := camera.Conns(dt.host); open > 2 || peak > 2 {
		t.Fatalf("%d connections open, %d at most; the visit must use the session's stream", open, peak)
	}
	dt.w.check(ctx, map[int][]faceSample{1: faceSamplesOf(7, faceSamples)}, confirmed, doorFrame) // the same person again
	if !dt.w.talking() || dt.door.n() != 1 {
		t.Fatal("one visit per person")
	}

	dt.w.gone(1) // they walked away
	select {
	case <-dt.door.call(0).Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the call is open after the visitor left")
	}
	dt.wait()
	cards := dt.visitCards()
	if len(cards) != 1 {
		t.Fatalf("cards %+v", dt.items())
	}
	c := cards[0]
	if c.Category != doorbellCategory || c.HouseholdID != "hh1" || c.Title != "🚪 Visitor at the door: sales" ||
		!strings.Contains(c.Body, "**Message:** selling solar panels") || c.Metadata["door_category"] != "sales" {
		t.Fatalf("card %+v", c)
	}
	if len(c.AttachmentIDs) != 1 || c.AttachmentOwner != cameraAttachmentOwner {
		t.Fatalf("no picture: %+v", c)
	}
	if dt.w.talking() {
		t.Fatal("still talking after the visit")
	}
}

// Watch mode logs what it would have done and says nothing; off does nothing at all.
func TestDoorModesWatchAndOffNeverSpeak(t *testing.T) {
	for _, mode := range []string{doorModeWatch, doorModeOff} {
		t.Run(mode, func(t *testing.T) {
			var log safeBuffer
			withEnvExtra(t, envExtra{log: &log})
			dt := newDoorTest(t, mode)
			dt.w.check(context.Background(), map[int][]faceSample{1: faceSamplesOf(7, faceSamples)}, map[int]bool{1: true}, doorFrame)
			dt.w.ring(context.Background(), nil)
			dt.wait()
			if dt.door.n() != 0 || dt.w.talking() || !silent(dt.heard) || len(dt.visitCards()) != 0 {
				t.Fatalf("%s: %d visits", mode, dt.door.n())
			}
			would := strings.Count(log.String(), "door: watch mode: would have talked to the visitor")
			if (mode == doorModeWatch) != (would == 2) {
				t.Fatalf("%s: %d would-have lines, log:\n%s", mode, would, log.String())
			}
		})
	}
}

// A recognised member is greeted, not questioned, and once someone was recognised the session
// starts no visit at all: not from faces (whoever came with them), nor from a ring (the user,
// 2026-12-09: a member who was recognised and pressed the button is not screened).
func TestAMemberIsGreetedNotQuestioned(t *testing.T) {
	dt := newDoorTest(t, doorModeTalk)
	ctx := context.Background()
	dt.w.check(ctx, map[int][]faceSample{1: faceSamplesOf(0, faceSamples)}, map[int]bool{1: true}, doorFrame)
	dt.wait()
	if s := dt.tone.texts(); len(s) != 1 || dt.door.n() != 0 {
		t.Fatalf("said %q, %d visits; want the greeting only", s, dt.door.n())
	}
	dt.w.check(ctx, map[int][]faceSample{1: faceSamplesOf(0, faceSamples), 2: faceSamplesOf(7, faceSamples)},
		map[int]bool{1: true, 2: true}, doorFrame)
	if dt.door.n() != 0 {
		t.Fatal("the member's companion was questioned")
	}
	dt.w.ring(ctx, []porch.Track{{ID: 1, Class: "person"}})
	dt.wait()
	if dt.door.n() != 0 {
		t.Fatal("a recognised member's ring was screened")
	}
	dt.w.end()
}

// A greeting and a visit never talk at once: no visit starts while a greeting plays, and no
// greeting plays during a visit (the member's signal still goes out).
func TestGreetingAndVisitNeverOverlap(t *testing.T) {
	dt := newDoorTest(t, doorModeTalk)
	ctx := context.Background()
	dt.w.ring(ctx, []porch.Track{{ID: 3, Class: "person"}})
	waitFor(t, func() bool { return dt.door.n() == 1 })
	dt.w.check(ctx, map[int][]faceSample{1: faceSamplesOf(0, faceSamples)}, map[int]bool{1: true}, doorFrame)
	waitFor(t, func() bool { return countSignals(t, dt.sigEnv, doorFaceKind) == 1 }) // the visit's task is still running
	dt.w.ring(ctx, []porch.Track{{ID: 3, Class: "person"}})                          // the same person rings again
	dt.w.gone(3)
	dt.wait()
	if s := dt.tone.texts(); len(s) != 0 {
		t.Fatalf("greeted %q during a visit", s)
	}
	dt.w.ring(ctx, []porch.Track{{ID: 3, Class: "person"}}) // still in sight after their visit
	if dt.door.n() != 1 {
		t.Fatalf("%d visits; one per person", dt.door.n())
	}

	dt.w.mu.Lock()
	dt.w.greeting = 1 // a greeting is playing
	dt.w.mu.Unlock()
	dt.w.ring(ctx, nil)
	if dt.door.n() != 1 {
		t.Fatal("a visit started over a greeting")
	}
}

// A ring before anyone was tracked: the unknown face seen during the visit is its visitor, so
// their leaving ends it and they get no second visit.
func TestARingBeforeTrackingAdoptsTheVisitor(t *testing.T) {
	dt := newDoorTest(t, doorModeTalk)
	ctx := context.Background()
	dt.w.ring(ctx, nil)
	waitFor(t, func() bool { return dt.door.n() == 1 })
	face := map[int][]faceSample{4: faceSamplesOf(7, faceSamples)}
	dt.w.check(ctx, face, map[int]bool{4: true}, doorFrame)
	dt.w.gone(4)
	select {
	case <-dt.door.call(0).Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the visit didn't end when its visitor left")
	}
	dt.wait()
	dt.w.check(ctx, face, map[int]bool{4: true}, doorFrame)
	if dt.door.n() != 1 || dt.w.talking() {
		t.Fatalf("%d visits; one per person", dt.door.n())
	}
}

// A ring at a doorbell with porch feed and the watch on: the session the watch hands over to
// holds the conversation on its own stream (one connection all along), and the stream ending
// ends the visit, whose card is then posted.
func TestARingStartsAConversationOnTheSessionStream(t *testing.T) {
	door := &fakeDoor{visit: phone.DoorVisit{Category: "delivery", Summary: "A parcel."}}
	we := newPorchWatchEnv(t, true)
	we.m.runDoor = door.run
	we.m.porch.ringSettle = 400 * time.Millisecond
	we.set(settingDoorMode, doorModeTalk, "hh1")
	we.put(map[string]any{"enabled": true, "areas": watchAreas, "watch": true})
	we.watching(2)

	b := signal(cameraRingKind, "camera:camera.door:ring", nil)
	delete(b["signal"].(map[string]any), "summary")
	b["data"] = map[string]any{"entity_id": we.entity, "protocol": "reolink", "at": "2026-12-07T18:00:00+00:00", "detail": map[string]any{}}
	rang := time.Now()
	we.do("POST", "/api/v0/signals", b, we.n.h()).want(200)
	we.sessionStarted()
	waitFor(t, func() bool { return door.n() == 1 })
	spoke(t, we.heard)
	// The doorbell plays its own ring first and drops talk audio meanwhile: Jarvis waits it out.
	if d := time.Since(rang); d < we.m.porch.ringSettle {
		t.Fatalf("the visit spoke %v after the ring, before the doorbell's own ring was over", d)
	}
	if open, peak := we.conns(); open > 2 || peak > 2 { // the session's stream and its talk connection
		t.Fatalf("%d connections open, %d at most; want the session's and its talk connection", open, peak)
	}

	we.endSession()
	select {
	case <-door.call(0).Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the call is open after the stream ended")
	}
	waitFor(t, func() bool {
		for _, it := range we.items() {
			if it.Title == "🚪 Visitor at the door: delivery" && len(it.AttachmentIDs) == 1 {
				return true
			}
		}
		return false
	})
}

// An unknown face raises doorbell.stranger once per person, in every door mode (it is a signal,
// not a conversation); a "Send me a push notification" rule pushes it to the household with the
// picture. A recognised member raises none.
func TestAStrangerRaisesDoorbellStranger(t *testing.T) {
	dt := newDoorTest(t, doorModeOff)
	ctx := context.Background()
	dt.set(settingSignalAutomations, `{"doorbell.stranger": {"instruction": "", "enabled": true, "delivery": "notification", "push": true}}`, "hh1")
	confirmed := map[int]bool{1: true, 2: true}
	dt.w.check(ctx, map[int][]faceSample{1: faceSamplesOf(7, 1)}, confirmed, doorFrame) // one face: not sure yet
	dt.wait()
	dt.w.check(ctx, map[int][]faceSample{1: faceSamplesOf(7, faceSamples)}, confirmed, doorFrame)
	dt.w.check(ctx, map[int][]faceSample{1: faceSamplesOf(7, faceSamples)}, confirmed, doorFrame) // the same person again
	dt.wait()
	var n int
	if err := dt.d.Read.QueryRow(`SELECT COUNT(*) FROM cc_signals WHERE household_id = 'hh1' AND kind = ?`, doorStrangerKind).Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d doorbell.stranger signals (err %v), want 1", n, err)
	}
	var pushed []notifications.NewInboxItem
	for _, it := range dt.items() {
		if it.Category == "signal" {
			pushed = append(pushed, it)
		}
	}
	if len(pushed) != 1 || pushed[0].Title != "Someone I don't know is at the front door" || pushed[0].UserID != nil ||
		!strings.HasPrefix(pushed[0].Summary, "Someone you don't know is at ") || len(pushed[0].AttachmentIDs) != 1 {
		t.Fatalf("pushed %+v", pushed)
	}
	if p := dt.notify.pushes[len(dt.notify.pushes)-1]; p.TargetType != "household" || p.TargetID != "hh1" {
		t.Fatalf("push %+v", p)
	}

	dt.w.check(ctx, map[int][]faceSample{2: faceSamplesOf(0, faceSamples)}, confirmed, doorFrame) // the member
	dt.wait()
	if err := dt.d.Read.QueryRow(`SELECT COUNT(*) FROM cc_signals WHERE household_id = 'hh1' AND kind = ?`, doorStrangerKind).Scan(&n); err != nil || n != 1 {
		t.Fatalf("a member raised doorbell.stranger: %d", n)
	}
}

// An emergency named during a visit reaches the household at once (a card with the picture and a
// high-priority push), before the visit ends; the visit's own card then follows without a
// second push.
func TestAnEmergencyIsToldDuringTheVisit(t *testing.T) {
	dt := newDoorTest(t, doorModeTalk)
	dt.door.visit = phone.DoorVisit{Category: "emergency", Message: "a car accident outside", Summary: "The visitor said there was an accident."}
	ctx := context.Background()
	dt.w.check(ctx, map[int][]faceSample{1: faceSamplesOf(7, faceSamples)}, map[int]bool{1: true}, doorFrame)
	waitFor(t, func() bool { return dt.door.n() == 1 })
	ec, ok := dt.door.call(0).(phone.DoorEmergencyCall)
	if !ok {
		t.Fatal("the door call can't raise an emergency")
	}
	ec.Emergency("a car accident outside")
	ec.Emergency("again") // once per visit
	var now []notifications.NewInboxItem
	waitFor(t, func() bool {
		now = nil
		for _, it := range dt.items() {
			if it.Title == "🚨 Emergency at the door" {
				now = append(now, it)
			}
		}
		return len(now) == 1
	})
	if !dt.w.talking() || !strings.HasSuffix(now[0].Summary, "says: a car accident outside") || len(now[0].AttachmentIDs) != 1 {
		t.Fatalf("emergency card %+v (visit still running: %v)", now[0], dt.w.talking())
	}
	pushes := len(dt.notify.pushes)

	dt.w.gone(1)
	select {
	case <-dt.door.call(0).Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the call is open after the visitor left")
	}
	dt.wait()
	cards := 0
	for _, it := range dt.items() {
		if it.Title == "🚨 Emergency at the door" {
			cards++
		}
	}
	if cards != 2 || len(dt.notify.pushes) != pushes {
		t.Fatalf("%d emergency cards, %d pushes after the visit (want 2 cards, no new push)", cards, len(dt.notify.pushes)-pushes)
	}
}

// A ring during a greeting stops it (the doorbell swallows it anyway, and the visitor wants to
// talk) and starts the visit as soon as it has stopped (2026-12-08: the ring was dropped and
// nobody spoke).
func TestARingStopsTheGreetingForAVisit(t *testing.T) {
	dt := newDoorTest(t, doorModeTalk)
	ctx := context.Background()
	stopped := make(chan struct{})
	dt.w.greet("a greeting", func(hush context.Context, _ *camera.Live) {
		<-hush.Done() // still playing until stopped
		close(stopped)
	})
	dt.w.ring(ctx, nil)
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the ring did not stop the greeting")
	}
	waitFor(t, func() bool { return dt.door.n() == 1 })

	// The next greeting isn't stopped by the last ring.
	dt.w.end()
	played := make(chan bool, 1)
	dt.w.greet("another", func(hush context.Context, _ *camera.Live) { played <- hush.Err() == nil })
	if !<-played {
		t.Fatal("a later greeting started stopped")
	}
}

// A member's first faces can match nobody (2026-12-09: 0.30, then 0.60 four seconds later): the
// visit their unknown face started ends once they are recognised, and they are not questioned on.
// A ring's visit is not ended: someone asked for it.
func TestARecognisedMemberEndsTheirUnknownFaceVisit(t *testing.T) {
	dt := newDoorTest(t, doorModeTalk)
	ctx := context.Background()
	dt.w.check(ctx, map[int][]faceSample{1: faceSamplesOf(7, faceSamples)}, map[int]bool{1: true}, doorFrame)
	waitFor(t, func() bool { return dt.door.n() == 1 })
	dt.w.check(ctx, map[int][]faceSample{2: faceSamplesOf(0, faceSamples)}, map[int]bool{2: true}, doorFrame)
	select {
	case <-dt.door.call(0).Done():
	case <-time.After(5 * time.Second):
		t.Fatal("still questioning a recognised member")
	}
	dt.wait()

	dt2 := newDoorTest(t, doorModeTalk)
	dt2.w.ring(ctx, []porch.Track{{ID: 3, Class: "person"}})
	waitFor(t, func() bool { return dt2.door.n() == 1 })
	dt2.w.check(ctx, map[int][]faceSample{1: faceSamplesOf(0, faceSamples)}, map[int]bool{1: true}, doorFrame)
	if !dt2.w.talking() {
		t.Fatal("a ring's visit ended when a member was recognised")
	}
	dt2.w.end()
	dt2.wait()
}

// A session that would answer a press mutes the doorbell's outdoor chime (a talk connection
// held open, camera.MuteRing): a stranger's press rings only indoors. Someone recognised by name
// lets it ring again; watch mode never mutes it.
func TestASessionMutesTheOutdoorChimeUntilSomeoneIsRecognised(t *testing.T) {
	dt := newDoorTest(t, doorModeTalk)
	ctx := context.Background()
	base, _ := camera.Conns(dt.host) // the session's stream
	dt.w.muteRing(ctx)
	if open, _ := camera.Conns(dt.host); open != base+1 {
		t.Fatalf("%d connections; want the stream's and the muting talk connection", open)
	}
	dt.w.check(ctx, map[int][]faceSample{1: faceSamplesOf(0, faceSamples)}, map[int]bool{1: true}, doorFrame)
	dt.wait()
	// The greeting spoke on it, then it hangs up (talkIdle, 2 s): the member's press rings outdoors.
	waitFor(t, func() bool { open, _ := camera.Conns(dt.host); return open == base })
	dt.w.end()

	watch := newDoorTest(t, doorModeWatch)
	base, _ = camera.Conns(watch.host)
	watch.w.muteRing(ctx)
	if open, _ := camera.Conns(watch.host); open != base {
		t.Fatal("watch mode muted the outdoor chime; Jarvis won't answer the press")
	}
	watch.w.end()
}

// The 2026-12-12 13:47 walk-up: a member scored 0.42 at the door (unsure) and was greeted
// without a name, and no alert went out. An unsure face now raises doorbell.stranger without a
// name, once per camera per greetBackoff, and still no doorbell.face.
func TestAnUnsureFaceRaisesANamelessStranger(t *testing.T) {
	dt := newDoorTest(t, doorModeOff)
	ctx := context.Background()
	dt.set(settingSignalAutomations, `{"doorbell.stranger": {"instruction": "", "enabled": true, "delivery": "notification", "push": true}}`, "hh1")
	unsure := faceLike(map[int]float32{0: 0.45, 1: 0.38})
	samples := []faceSample{{emb: unsure, q: 1}, {emb: unsure, q: 1}, {emb: unsure, q: 1}} // a full set: no wait
	dt.w.check(ctx, map[int][]faceSample{1: samples}, map[int]bool{1: true}, doorFrame)
	dt.wait()
	again := &doorWatch{m: dt.m, hh: "hh1", dev: dt.w.dev, model: testFaceModel, live: dt.w.live} // the next session
	again.check(ctx, map[int][]faceSample{1: samples}, map[int]bool{1: true}, doorFrame)
	dt.wait()
	var n int
	if err := dt.d.Read.QueryRow(`SELECT COUNT(*) FROM cc_signals WHERE household_id = 'hh1' AND kind = ?`, doorFaceKind).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d doorbell.face signals for an unsure face (err %v)", n, err)
	}
	var pushed []notifications.NewInboxItem
	for _, it := range dt.items() {
		if it.Category == "signal" {
			pushed = append(pushed, it)
		}
	}
	if len(pushed) != 1 || pushed[0].Title != "Someone I don't know is at the front door" ||
		!strings.HasPrefix(pushed[0].Summary, "Someone is at ") || strings.Contains(pushed[0].Summary, "don't know") {
		t.Fatalf("pushed %+v; want one nameless alert", pushed)
	}
}

// The 2026-12-22 walk-up: the member's first face at the door scored 0.41 (unsure) and was greeted
// without a name; their later faces scored 0.76. An unsure face is not final: the nameless
// greeting waits for a full set of faces (or unsureWait), and a name found by then wins.
func TestAnUnsureFirstFaceIsNamedByTheLaterOnes(t *testing.T) {
	dt := newDoorTest(t, doorModeOff)
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 17, 0, 0, 0, time.UTC)
	dt.m.now = func() time.Time { return now }
	unsure := faceSample{emb: faceLike(map[int]float32{0: 0.41, 1: 0.30}), q: 1}
	dt.w.check(ctx, map[int][]faceSample{1: {unsure}}, map[int]bool{1: true}, doorFrame)
	dt.wait()
	if s := dt.tone.texts(); len(s) != 0 {
		t.Fatalf("greeted %q on one unsure face", s)
	}
	now = now.Add(time.Second)
	dt.w.check(ctx, map[int][]faceSample{1: faceSamplesOf(0, faceSamples)}, map[int]bool{1: true}, doorFrame)
	dt.wait()
	if s := dt.tone.texts(); len(s) != 1 || strings.Contains(s[0], "welcome") {
		t.Fatalf("greeted %q; want the member by name once", s)
	}
	if n := countSignals(t, dt.sigEnv, doorFaceKind); n != 1 {
		t.Fatalf("%d doorbell.face signals; want 1", n)
	}
	if n := countSignals(t, dt.sigEnv, doorStrangerKind); n != 0 {
		t.Fatalf("%d doorbell.stranger signals for a member named in time", n)
	}
}

// Unsure on every face: one nameless greeting (and one nameless alert), after a full set of faces
// or unsureWait since the first, whichever comes first.
func TestAnUnsureFaceIsGreetedOnceAfterTheWait(t *testing.T) {
	unsure := faceSample{emb: faceLike(map[int]float32{0: 0.45, 1: 0.38}), q: 1}
	for _, c := range []struct {
		name  string
		steps []struct {
			at time.Duration
			n  int
		}
		greetAt int // the step the greeting comes at
	}{
		{"by time", []struct {
			at time.Duration
			n  int
		}{{0, 1}, {unsureWait - time.Millisecond, 1}, {unsureWait, 1}, {3 * time.Second, faceSamples}}, 2},
		{"by faces", []struct {
			at time.Duration
			n  int
		}{{0, 1}, {500 * time.Millisecond, 2}, {time.Second, faceSamples}, {3 * time.Second, faceSamples}}, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			dt := newDoorTest(t, doorModeOff)
			dt.set(settingSignalAutomations, `{"doorbell.stranger": {"instruction": "", "enabled": true, "delivery": "notification", "push": true}}`, "hh1")
			ctx := context.Background()
			start := time.Date(2026, 12, 22, 17, 0, 0, 0, time.UTC)
			for i, s := range c.steps {
				now := start.Add(s.at)
				dt.m.now = func() time.Time { return now }
				samples := make([]faceSample, s.n)
				for j := range samples {
					samples[j] = unsure
				}
				dt.w.check(ctx, map[int][]faceSample{1: samples}, map[int]bool{1: true}, doorFrame)
				dt.wait()
				want := 0
				if i >= c.greetAt {
					want = 1
				}
				if s := dt.tone.texts(); len(s) != want || (want == 1 && !strings.Contains(s[0], "welcome")) {
					t.Fatalf("step %d: greeted %q; want %d nameless greeting", i, s, want)
				}
				if n := countSignals(t, dt.sigEnv, doorStrangerKind); n != want {
					t.Fatalf("step %d: %d doorbell.stranger signals; want %d", i, n, want)
				}
			}
			if n := countSignals(t, dt.sigEnv, doorFaceKind); n != 0 {
				t.Fatalf("%d doorbell.face signals for an unsure face", n)
			}
		})
	}
}

// Named after the nameless greeting: the member still gets their doorbell.face (routines, the
// alert), but is not greeted a second time.
func TestANameAfterTheNamelessGreetingIsNotGreetedAgain(t *testing.T) {
	dt := newDoorTest(t, doorModeOff)
	ctx := context.Background()
	unsure := faceSample{emb: faceLike(map[int]float32{0: 0.45, 1: 0.38}), q: 1}
	dt.w.check(ctx, map[int][]faceSample{1: {unsure, unsure, unsure}}, map[int]bool{1: true}, doorFrame)
	dt.wait()
	if s := dt.tone.texts(); len(s) != 1 {
		t.Fatalf("greeted %q; want one nameless greeting", s)
	}
	dt.w.check(ctx, map[int][]faceSample{1: faceSamplesOf(0, faceSamples)}, map[int]bool{1: true}, doorFrame)
	dt.wait()
	if n := countSignals(t, dt.sigEnv, doorFaceKind); n != 1 {
		t.Fatalf("%d doorbell.face signals; want 1", n)
	}
	if !dt.w.greeted[1] || !dt.w.named {
		t.Fatal("the member wasn't recognised")
	}
	if s := dt.tone.texts(); len(s) != 1 {
		t.Fatalf("greeted %q; want only the nameless greeting", s)
	}
}
