// Package door carries a visit at the front door (docs/cc/door-screener.md): a doorbell camera's
// mic and speaker as a phone.Call, so the receptionist's loop (phone.Service.RunDoor) can hold
// the conversation.
package door

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/alexberardi/jarvis-server/internal/audio"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/phone"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/phone/live"
)

// Measured on a Reolink D340W (door-screener-plan.md, 2026-12-07).
const (
	// LeadIn wakes the doorbell's speaker before each utterance: heard at 600 ms; with 400 ms
	// or none it played nothing.
	LeadIn = 600 * time.Millisecond
	// Trail keeps the end of an utterance from being cut off.
	Trail = 300 * time.Millisecond
	// EchoTail is how long the mic stays muted after the last packet: the doorbell's mic hears
	// its own speaker, about 2.1 s after the packet is sent (speaker buffer plus the mic's
	// stream). At 500 ms a 2026-12-08 visit transcribed the end of Jarvis's own question as the
	// visitor's answer. A visitor's reply comes after they hear the line, so after the echo too.
	EchoTail = 2500 * time.Millisecond
)

const (
	frameSamples = 160 // 20 ms at 8 kHz
	packetEvery  = 20 * time.Millisecond
	// busyBackoff is how long Play refuses after the speaker refused a packet (a member holding
	// Talk keeps it for camera.talkGap, 1 s, after their last packet).
	busyBackoff = time.Second
	// shortcut: frames queue up to 60 s while a turn runs, then the newest are dropped; the
	// camera's receive goroutine must never block. Grow it if a turn ever runs that long.
	frameBuffer = 3000
)

// ErrSpeakerBusy is Play while someone else holds the doorbell's speaker (a member talking in
// the app), or the camera can no longer take audio.
var ErrSpeakerBusy = errors.New("door: the doorbell's speaker is busy")

// Call is a doorbell's audio as a phone.Call: Frames is the mic resampled to 8 kHz, Play goes to
// the speaker as paced mu-law. It is half-duplex: while Jarvis plays, and for EchoTail after,
// Frames carries silence in place of the mic, so the loop's clock runs on and the echo is never
// heard. There is no barge-in at the door.
type Call struct {
	id         string
	lv         *camera.Live
	log        *slog.Logger
	frames     chan []int16
	started    chan struct{}
	done       chan struct{}
	pacerDone  chan struct{}
	wake       chan struct{}
	removeSink func()
	keepTalk   func()               // the speaker's talk connection stays open between utterances until Close
	emergency  func(message string) // OnEmergency's; called once, on its own goroutine
	alertOnce  sync.Once
	closeOnce  sync.Once

	mu         sync.Mutex
	closed     bool
	rs         *audio.Resampler
	rate       int
	pending    []int16 // mic samples short of a frame
	queue      []byte  // speech not yet sent, mu-law
	queued     int64   // samples ever queued: Play's end positions
	played     int64   // samples sent
	changed    chan struct{}
	talking    bool      // an utterance is queued or being sent (lead-in to trail)
	quietUntil time.Time // the mic stays muted until then
	busyUntil  time.Time
	holdUntil  time.Time // HoldSpeaker: nothing is sent before then
	said       []byte    // the utterance being sent (or just sent), from its start: Rang replays it
	saidEnd    time.Time // when it finished; zero while it is being sent
	restart    bool      // Rang: the pacer stops the utterance and starts it again after the hold
	dropped    int
	now        func() time.Time
}

var _ phone.Call = (*Call)(nil)

// NewCall starts a visit's audio on lv, named id (the visit's id, for logs). Close it when the
// visit ends.
func NewCall(lv *camera.Live, id string, log *slog.Logger) *Call {
	c := &Call{id: id, lv: lv, log: log, frames: make(chan []int16, frameBuffer), started: make(chan struct{}),
		done: make(chan struct{}), pacerDone: make(chan struct{}), wake: make(chan struct{}, 1), changed: make(chan struct{}),
		now: time.Now}
	close(c.started) // the visitor is already there
	c.removeSink = lv.AddAudioSink(c.hear)
	c.keepTalk = lv.KeepTalking()
	go c.pace()
	go func() { // the stream ended (a member stopped it, the camera dropped it): so did the visit
		select {
		case <-lv.Done():
			c.Close()
		case <-c.done:
		}
	}()
	return c
}

var _ phone.DoorEmergencyCall = (*Call)(nil)

// OnEmergency sets what an emergency named during the visit does (phone.DoorEmergencyCall). Set
// it before the visit runs.
func (c *Call) OnEmergency(f func(message string)) { c.emergency = f }

// Emergency runs OnEmergency's function once, without blocking the conversation.
func (c *Call) Emergency(message string) {
	if c.emergency != nil {
		c.alertOnce.Do(func() { go c.emergency(message) })
	}
}

func (c *Call) ID() string                   { return c.id }
func (c *Call) Started() <-chan struct{}     { return c.started }
func (c *Call) Frames() <-chan []int16       { return c.frames }
func (c *Call) Done() <-chan struct{}        { return c.done }
func (c *Call) SendDTMF(string) error        { return phone.ErrUnsupported }
func (c *Call) Hangup(context.Context) error { c.Close(); return nil }
func (c *Call) muted(now time.Time) bool     { return c.talking || now.Before(c.quietUntil) }
func (c *Call) signal()                      { close(c.changed); c.changed = make(chan struct{}) }
func (c *Call) Played() (int64, <-chan struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.played, c.changed
}

// hear is the camera's audio sink: it runs on the camera's receive goroutine, under its lock.
func (c *Call) hear(pcm []int16, rate int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	if c.rs == nil || c.rate != rate {
		c.rs, c.rate = audio.NewResampler(rate, 8000), rate
	}
	c.pending = c.rs.Process(pcm, c.pending)
	mute := c.muted(c.now())
	n := 0
	for ; n+frameSamples <= len(c.pending); n += frameSamples {
		f := make([]int16, frameSamples)
		if !mute {
			copy(f, c.pending[n:])
		}
		select {
		case c.frames <- f:
		default:
			if c.dropped++; c.dropped == 1 {
				c.log.Warn("door: mic frames dropped: the loop is not reading", "visit", c.id)
			}
		}
	}
	c.pending = append(c.pending[:0], c.pending[n:]...)
}

// Play queues 8 kHz pcm for the speaker. The pacer sends it at 20 ms a packet, after LeadIn
// when the speaker was idle.
func (c *Call) Play(pcm []int16, _ string) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.now().Before(c.busyUntil) {
		return c.queued, ErrSpeakerBusy
	}
	c.queue = append(c.queue, live.MulawEncode(pcm)...)
	c.queued += int64(len(pcm))
	c.talking = true
	select {
	case c.wake <- struct{}{}:
	default:
	}
	return c.queued, nil
}

// HoldSpeaker keeps the speaker and the mic quiet until until: what is played meanwhile is
// queued and sent then. The doorbell's own ring drops talk audio (porch_door.go, doorRingSettle).
func (c *Call) HoldSpeaker(until time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.holdUntil = until
	if until.After(c.quietUntil) {
		c.quietUntil = until // its own ring is not the visitor talking
	}
}

// Rang is the doorbell's button pressed during the visit: the doorbell drops talk audio for a
// moment after a press, including what it had not played yet (about 2 s behind; probe tests,
// 2026-12-07 and 2026-12-10 09:09). So the speaker holds until until, and the utterance being
// sent, or one finished less than replayWithin ago, is said again from its start.
func (c *Call) Rang(until time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.holdUntil = until
	c.quietUntil = maxTime(c.quietUntil, until) // its own ring is not the visitor talking
	sending := c.saidEnd.IsZero() && c.talking
	if !sending && (len(c.said) == 0 || c.now().Sub(c.saidEnd) >= replayWithin) {
		return // nothing Jarvis said can have been lost
	}
	c.queue = append(c.said, c.queue...)
	c.played -= int64(len(c.said))
	c.said, c.saidEnd = nil, time.Time{}
	c.restart = sending // the pacer is mid-utterance (or its lead-in): stop it, then wait out the hold
	c.talking = true
	c.signal()
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// replayWithin: an utterance that finished this recently may not have been played yet when the
// button was pressed (the doorbell plays 1.6-2 s behind).
const replayWithin = 2500 * time.Millisecond

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// Flush drops what has not been sent; Played jumps to the end of it.
func (c *Call) Flush() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.queue = nil
	c.played = c.queued
	c.signal()
	return nil
}

func (c *Call) EndReason() phone.EndReason {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return phone.EndClosed
	}
	return phone.EndNone
}

// Close stops the mic, the speaker and Frames. Safe to call more than once.
func (c *Call) Close() {
	c.closeOnce.Do(func() {
		c.removeSink() // after this, hear is not running and never runs again
		c.mu.Lock()
		c.closed = true
		close(c.frames)
		c.mu.Unlock()
		close(c.done)
		<-c.pacerDone
		c.keepTalk()
	})
}

// pace sends each utterance: LeadIn, the speech as it is queued, Trail.
func (c *Call) pace() {
	defer close(c.pacerDone)
	tick := time.NewTicker(packetEvery)
	defer tick.Stop()
	sent := 0 // packets the speaker took this utterance (the "door: spoke" log)
	// send waits for the next tick and plays one packet; false ends the utterance.
	send := func(p []byte) bool {
		select {
		case <-c.done:
			return false
		case <-tick.C:
		}
		if !c.lv.Speak(c, p) {
			c.refused()
			return false
		}
		sent++
		c.mu.Lock()
		c.quietUntil = c.now().Add(EchoTail)
		c.mu.Unlock()
		return true
	}
	lead, trail := Hush(LeadIn), Hush(Trail)
	for {
		select {
		case <-c.done:
			return
		case <-c.wake:
		}
		c.mu.Lock()
		idle := len(c.queue) == 0 // a Play the last utterance already sent, or flushed before it began
		if idle && c.talking {
			c.talking = false
			c.quietUntil = c.now().Add(EchoTail)
		}
		hold := c.holdUntil.Sub(c.now())
		c.mu.Unlock()
		if idle {
			continue
		}
		if hold > 0 {
			select {
			case <-c.done:
				return
			case <-time.After(hold):
			}
			select { // look again: a press meanwhile (Rang) moves the hold
			case c.wake <- struct{}{}:
			default:
			}
			continue
		}
		start := c.now()
		sent = 0
		ok := true
		c.mu.Lock()
		c.said, c.saidEnd, c.restart = c.said[:0], time.Time{}, false
		c.mu.Unlock()
		for i := 0; ok && i < len(lead); i += frameSamples {
			ok = send(lead[i:min(i+frameSamples, len(lead))])
		}
		for ok {
			c.mu.Lock()
			if c.restart { // Rang: start the utterance again once the hold is over
				c.mu.Unlock()
				break
			}
			n := min(frameSamples, len(c.queue))
			p := bytes.Clone(c.queue[:n])
			c.queue = c.queue[n:]
			c.said = append(c.said, p...)
			c.mu.Unlock()
			if n == 0 {
				for i := 0; ok && i < len(trail); i += frameSamples {
					ok = send(trail[i:min(i+frameSamples, len(trail))])
				}
				c.mu.Lock()
				more := len(c.queue) > 0 // queued during the trail: carry on, it's still awake
				if !more {
					c.talking = false
					c.quietUntil = c.now().Add(EchoTail)
					c.saidEnd = c.now()
				}
				c.mu.Unlock()
				if !more {
					break
				}
				continue
			}
			if silent(p) {
				p = Hush(time.Duration(len(p)) * time.Second / 8000) // Speak drops digital silence
			}
			if ok = send(p); ok {
				c.mu.Lock()
				c.played += int64(n)
				c.signal()
				c.mu.Unlock()
			}
		}
		c.log.Info("door: spoke", "visit", c.id, "packets", sent, "held_ms", max(hold, 0).Milliseconds(),
			"ms", c.now().Sub(start).Milliseconds(), "completed", ok)
	}
}

// refused: the speaker would not take a packet. The utterance is dropped (Played jumps to its
// end, so the loop does not wait for it) and Play refuses for busyBackoff.
func (c *Call) refused() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.queue = nil
	c.played = c.queued
	c.talking = false
	c.quietUntil = c.now().Add(EchoTail)
	c.busyUntil = c.now().Add(busyBackoff)
	c.signal()
	c.log.Info("door: the doorbell's speaker refused Jarvis (someone else is talking, or the camera is gone)", "visit", c.id)
}

// Hush is d of the quietest mu-law that isn't silence (+1 and -1 alternating): it wakes the
// doorbell's speaker, which the camera's Speak would not do with digital silence.
func Hush(d time.Duration) []byte {
	b := make([]byte, int(d/time.Millisecond)*8)
	for i := range b {
		b[i] = 0xFE ^ byte(i&1)<<7 // 0xFE, 0x7E
	}
	return b
}

// silent is mu-law digital silence (0xFF and 0x7F are +0 and -0), as camera.Speak reads it.
func silent(ulaw []byte) bool { return len(bytes.Trim(ulaw, "\xff\x7f")) == 0 }
