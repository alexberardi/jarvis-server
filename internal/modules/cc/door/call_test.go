package door

import (
	"bytes"
	"io"
	"log/slog"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera/cameratest"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/phone/live"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// doorbell is the test camera with a mic (cameratest's tone) and a speaker; heard collects what
// reaches the speaker.
type doorbell struct {
	lv    *camera.Live
	mu    sync.Mutex
	got   []byte
	times []time.Time // when each packet arrived
}

func newDoorbell(t *testing.T) *doorbell {
	t.Helper()
	url, heard := cameratest.ServeSpeaker(t)
	lv, err := camera.StartLive(url, time.Minute, quiet, func() {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lv.Close)
	if !lv.HasAudio() || !lv.HasSpeaker() {
		t.Fatal("the test doorbell has no mic or no speaker")
	}
	d := &doorbell{lv: lv}
	go func() {
		for p := range heard {
			d.mu.Lock()
			d.got = append(d.got, p...)
			d.times = append(d.times, time.Now())
			d.mu.Unlock()
		}
	}()
	return d
}

func (d *doorbell) heard() ([]byte, []time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return bytes.Clone(d.got), append([]time.Time(nil), d.times...)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func loud(f []int16) bool {
	for _, s := range f {
		if s > 1000 || s < -1000 {
			return true
		}
	}
	return false
}

// tone is n samples of a 440 Hz tone at 8 kHz.
func tone(n int) []int16 {
	pcm := make([]int16, n)
	for i := range pcm {
		pcm[i] = int16(6000 * math.Sin(2*math.Pi*440*float64(i)/8000))
	}
	return pcm
}

func TestFramesAre20msAt8kHzFromTheMic(t *testing.T) {
	d := newDoorbell(t)
	c := NewCall(d.lv, "visit-1", quiet)
	defer c.Close()
	<-c.Started()
	var sound []int16 // half a second of the mic once it is loud
	for f := range c.Frames() {
		if len(f) != 160 {
			t.Fatalf("frame of %d samples", len(f))
		}
		if len(sound) > 0 || loud(f) {
			sound = append(sound, f...)
		}
		if len(sound) == 4000 {
			break
		}
	}
	// cameratest's 1 kHz tone at 8 kHz: a period of 8 samples, so 500 cycles in half a second.
	cycles, up := 0, false
	for _, s := range sound {
		if !up && s > 2000 {
			up, cycles = true, cycles+1
		} else if up && s < -2000 {
			up = false
		}
	}
	if cycles < 450 || cycles > 550 {
		t.Fatalf("%d cycles in 0.5 s: not a %d Hz tone at 8 kHz", cycles, cameratest.ToneHz)
	}
}

func TestPlaybackIsPacedWithTheLeadIn(t *testing.T) {
	d := newDoorbell(t)
	c := NewCall(d.lv, "visit-1", quiet)
	defer c.Close()
	speech := tone(4000) // 0.5 s
	end, err := c.Play(speech, "t0")
	if err != nil || end != 4000 {
		t.Fatalf("Play: %d %v", end, err)
	}
	lead, trail := int(LeadIn/time.Millisecond)*8, int(Trail/time.Millisecond)*8
	want := append(append(Hush(LeadIn), live.MulawEncode(speech)...), Hush(Trail)...)
	waitFor(t, "the utterance at the speaker", func() bool { got, _ := d.heard(); return len(got) >= len(want) })
	got, times := d.heard()
	if !bytes.Equal(got, want) {
		t.Fatalf("speaker got %d bytes, want %d lead-in + %d speech + %d trail", len(got), lead, len(speech), trail)
	}
	if pos, _ := c.Played(); pos != 4000 {
		t.Fatalf("Played %d, want 4000", pos)
	}
	// 20 ms a packet: real time, never a burst (a ticker can be late, never early).
	if span, min := times[len(times)-1].Sub(times[0]), time.Duration(len(want)/160-2)*20*time.Millisecond; span < min {
		t.Fatalf("%d packets in %v: faster than 20 ms each (want at least %v)", len(times), span, min)
	}

	// A second utterance after a pause wakes the speaker again.
	waitFor(t, "the pacer to go idle", func() bool { c.mu.Lock(); defer c.mu.Unlock(); return !c.talking })
	if _, err := c.Play(tone(160), "t1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the second utterance", func() bool { got, _ := d.heard(); return len(got) >= 2*len(want)-4000+160 })
	got, _ = d.heard()
	if !bytes.Equal(got[len(want):len(want)+lead], Hush(LeadIn)) {
		t.Fatal("the second utterance has no lead-in")
	}
}

func TestTheMicIsSilentWhilePlaying(t *testing.T) {
	d := newDoorbell(t)
	c := NewCall(d.lv, "visit-1", quiet)
	defer c.Close()
	for f := range c.Frames() { // the mic is live
		if loud(f) {
			break
		}
	}
	end, err := c.Play(tone(2000), "t0")
	if err != nil {
		t.Fatal(err)
	}
	// Frames go on (the loop's clock) but carry silence from Play until the utterance and the
	// echo tail are over; only frames queued before Play still carry the mic.
	shape := []bool{true} // loud per frame, runs merged: the mic was loud before Play
	timeout := time.After(10 * time.Second)
	for len(shape) < 3 {
		select {
		case f := <-c.Frames():
			if l := loud(f); shape[len(shape)-1] != l {
				shape = append(shape, l)
			}
		case <-timeout:
			t.Fatalf("mic frames around playback: %v so far", shape)
		}
	}
	// loud (before Play), silent, loud again: by then everything played.
	if pos, _ := c.Played(); shape[1] || !shape[2] || pos != end {
		t.Fatalf("mic frames around playback: %v (played %d of %d), want [true false true]", shape, pos, end)
	}
}

func TestTheMicStaysMutedForTheEchoTail(t *testing.T) {
	now := time.Unix(1000, 0)
	c := &Call{frames: make(chan []int16, 16), changed: make(chan struct{}), log: quiet, now: func() time.Time { return now }}
	hear := func() bool { c.hear(tone(160), 8000); return loud(<-c.frames) }
	if !hear() {
		t.Fatal("the mic is muted before anything played")
	}
	c.talking = true
	if hear() {
		t.Fatal("the mic is heard while Jarvis plays")
	}
	c.talking, c.quietUntil = false, now.Add(EchoTail) // the last packet went out at now
	now = now.Add(EchoTail - time.Millisecond)
	if hear() {
		t.Fatal("the mic is heard within the echo tail")
	}
	now = now.Add(time.Millisecond)
	if !hear() {
		t.Fatal("the mic is still muted after the echo tail")
	}
}

func TestASpeakerHeldByAMemberRefusesWithoutSpinning(t *testing.T) {
	d := newDoorbell(t)
	if !d.lv.Speak(new(int), []byte{0x10, 0x20, 0x30}) { // a member holding Talk in the app
		t.Fatal("the member's talk wasn't sent")
	}
	c := NewCall(d.lv, "visit-1", quiet)
	defer c.Close()
	end, err := c.Play(tone(4000), "t0")
	if err != nil {
		t.Fatal(err)
	}
	// The utterance is dropped at once: Played jumps to its end, so the loop doesn't wait on it.
	waitFor(t, "the refused utterance to be dropped", func() bool { pos, _ := c.Played(); return pos == end })
	if _, err := c.Play(tone(160), "t1"); err != ErrSpeakerBusy {
		t.Fatalf("Play while the member talks: %v, want ErrSpeakerBusy", err)
	}
	if got, _ := d.heard(); len(got) != 3 {
		t.Fatalf("Jarvis cut in on the member: the speaker got %d bytes", len(got))
	}
}

func TestCloseEndsFrames(t *testing.T) {
	d := newDoorbell(t)
	c := NewCall(d.lv, "visit-1", quiet)
	if _, err := c.Play(tone(8000), "t0"); err != nil {
		t.Fatal(err)
	}
	c.Close()
	c.Close()              // twice is fine
	for range c.Frames() { // drains what was queued, then ends
	}
	select {
	case <-c.Done():
	default:
		t.Fatal("Done is open after Close")
	}
	if c.EndReason() != "closed" {
		t.Fatalf("end reason %q", c.EndReason())
	}
	if _, err := c.Play(tone(160), "t1"); err == nil {
		t.Fatal("Play after Close succeeded")
	}
}

// The stream ending (a member stopped it, the camera dropped it, the session closed it) ends the
// visit: the loop sees Done, as on a hung-up phone call.
func TestTheStreamEndingClosesTheCall(t *testing.T) {
	d := newDoorbell(t)
	c := NewCall(d.lv, "visit-1", quiet)
	d.lv.Close()
	select {
	case <-c.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the call is open after its stream ended")
	}
	if c.EndReason() != "closed" {
		t.Fatalf("end reason %q", c.EndReason())
	}
}
