package cc

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera"
)

// Presses of a doorbell that behaves like the D340W (cameratest.Doorbell: an open talk
// connection mutes the outdoor chime, and goes deaf through a press). Each scenario checks
// the two things heard at the door: whether the outdoor chime rang, and whether Jarvis is
// audible after the press.

// press presses the button, then hands Jarvis the ring as the porch session does.
func (dt *doorTest) press(ctx context.Context) (outdoor bool) {
	outdoor = dt.bell.Press()
	dt.w.ring(ctx, nil)
	return outdoor
}

// drain forgets what the speaker played so far.
func (dt *doorTest) drain() {
	for {
		select {
		case <-dt.heard:
		default:
			return
		}
	}
}

// say plays a line on visit i's call: the next thing Jarvis says in the conversation.
func (dt *doorTest) say(t *testing.T, i int) {
	t.Helper()
	pcm := make([]int16, 4000)
	for j := range pcm {
		pcm[j] = int16(8000 * math.Sin(2*math.Pi*440*float64(j)/8000))
	}
	if _, err := dt.door.call(i).Play(pcm, "reply"); err != nil {
		t.Fatal(err)
	}
}

// The 2026-12-09 18:30 walk-up: a stranger presses while the session holds the muting
// connection, before Jarvis said anything. No outdoor chime, and the visit's question is heard.
func TestDoorbellStrangerPressIsQuietOutsideAndHearsTheQuestion(t *testing.T) {
	dt := newDoorTest(t, doorModeTalk)
	ctx := context.Background()
	dt.w.muteRing(ctx)
	defer dt.w.end()
	if dt.press(ctx) {
		t.Fatal("the outdoor chime rang for a stranger's press")
	}
	waitFor(t, func() bool { return dt.door.n() == 1 })
	spoke(t, dt.heard) // the question, on a connection opened after the press

	// A second press mid-conversation: still quiet outside, and the next reply is heard.
	dt.drain()
	if dt.press(ctx) {
		t.Fatal("the outdoor chime rang on a second press during the visit")
	}
	if dt.door.n() != 1 {
		t.Fatal("a second press started a second visit")
	}
	dt.say(t, 0)
	spoke(t, dt.heard)
}

// Tonight's other half: an unsure face is greeted without a name, and the press lands during
// the greeting. The greeting stops, the outdoor chime stays quiet, the visit's question is heard.
func TestDoorbellPressDuringAnUnsureGreeting(t *testing.T) {
	dt := newDoorTest(t, doorModeTalk)
	ctx := context.Background()
	dt.w.muteRing(ctx)
	defer dt.w.end()
	unsure := faceLike(map[int]float32{0: 0.45, 1: 0.38}) // 18:30: member 0.45, guest 0.38
	samples := make([]faceSample, faceSamples)
	for i := range samples {
		samples[i] = faceSample{emb: unsure, q: 1}
	}
	dt.w.check(ctx, map[int][]faceSample{1: samples}, map[int]bool{1: true}, doorFrame)
	waitFor(t, func() bool { return dt.w.greetingNow() })
	if dt.press(ctx) {
		t.Fatal("the outdoor chime rang during the greeting")
	}
	waitFor(t, func() bool { return dt.door.n() == 1 })
	dt.drain()
	dt.say(t, 0)
	spoke(t, dt.heard)
}

// A member is greeted by name, and their press then rings outdoors like any doorbell, with no
// visit. (A press within talkIdle of the greeting still finds the connection open: decision
// 2026-12-09-doorbell-talk-on-demand accepts that.)
func TestDoorbellMemberPressRingsOutside(t *testing.T) {
	dt := newDoorTest(t, doorModeTalk)
	ctx := context.Background()
	base, _ := camera.Conns(dt.host)
	dt.w.muteRing(ctx)
	defer dt.w.end()
	dt.w.check(ctx, map[int][]faceSample{1: faceSamplesOf(0, faceSamples)}, map[int]bool{1: true}, doorFrame)
	spoke(t, dt.heard) // the greeting by name
	waitFor(t, func() bool { open, _ := camera.Conns(dt.host); return open == base })
	if !dt.press(ctx) {
		t.Fatal("a member's press didn't ring outdoors")
	}
	time.Sleep(100 * time.Millisecond) // shortcut: a wall-clock wait for "no visit"
	if dt.door.n() != 0 {
		t.Fatal("a member's press started a visit")
	}
}

// Watch mode never answers, so it never mutes: the press rings outdoors and Jarvis is silent.
func TestDoorbellWatchModeRingsOutsideAndStaysSilent(t *testing.T) {
	dt := newDoorTest(t, doorModeWatch)
	ctx := context.Background()
	dt.w.muteRing(ctx)
	defer dt.w.end()
	if !dt.press(ctx) {
		t.Fatal("watch mode muted the outdoor chime")
	}
	if !silent(dt.heard) || dt.door.n() != 0 {
		t.Fatal("watch mode spoke at the door")
	}
}

// greetingNow reports whether a greeting is playing.
func (w *doorWatch) greetingNow() bool { w.mu.Lock(); defer w.mu.Unlock(); return w.greeting > 0 }
