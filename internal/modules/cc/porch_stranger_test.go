package cc

import (
	"context"
	"testing"
	"time"
)

// Loop #7 (prod 2026-12-21 22:41-22:42 UTC): the watch handed over every ~22 s for a person
// track still in view, each session was a new doorWatch, and each raised doorbell.stranger and
// pushed. The alert backs off per doorbell across sessions (greetBackoff); a ring resets it.
func TestStrangerAlertBacksOffAcrossSessions(t *testing.T) {
	type step struct {
		at   time.Duration
		face int  // the unknown face seen in this session (faceUnit index)
		ring bool // the doorbell is pressed in this session, before any face
	}
	every := func(gap, upTo time.Duration, face int) []step { // one session per gap, like the prod loop
		var out []step
		for at := time.Duration(0); at < upTo; at += gap {
			out = append(out, step{at: at, face: face})
		}
		return out
	}
	cases := []struct {
		name   string
		mode   string
		steps  []step
		pushes int
		visits int // talk-mode visits started (rings go through)
	}{
		{name: "the 22:41-22:42 replay: same unknown, a session every 22 s for 2 min", mode: doorModeOff,
			steps: every(22*time.Second, 2*time.Minute, 7), pushes: 1},
		{name: "same unknown stays 10 min", mode: doorModeOff, steps: every(22*time.Second, 10*time.Minute, 7), pushes: 1},
		{name: "another unknown within the backoff", mode: doorModeOff,
			steps: []step{{at: 0, face: 7}, {at: 5 * time.Minute, face: 8}}, pushes: 1},
		{name: "a new unknown after the backoff", mode: doorModeOff,
			steps: []step{{at: 0, face: 7}, {at: 22 * time.Second, face: 7}, {at: greetBackoff + time.Minute, face: 8}}, pushes: 2},
		{name: "a ring within the backoff goes through, and the next stranger is told", mode: doorModeTalk,
			steps: []step{{at: 0, face: 7}, {at: 2 * time.Minute, ring: true}, {at: 3 * time.Minute, face: 8}}, pushes: 2, visits: 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dt := newDoorTest(t, c.mode)
			dt.set(settingSignalAutomations, `{"doorbell.stranger": {"instruction": "", "enabled": true, "delivery": "notification", "push": true}}`, "hh1")
			start := time.Date(2026, 12, 21, 22, 41, 0, 0, time.UTC)
			ctx := context.Background()
			for i, s := range c.steps {
				now := start.Add(s.at)
				dt.m.now = func() time.Time { return now }
				w := &doorWatch{m: dt.m, hh: dt.w.hh, dev: dt.w.dev, model: dt.w.model, live: dt.w.live}
				if s.ring {
					w.ring(ctx, nil)
				} else {
					w.check(ctx, map[int][]faceSample{1: faceSamplesOf(s.face, faceSamples)}, map[int]bool{1: true}, doorFrame)
				}
				if c.visits > 0 {
					waitFor(t, func() bool { return dt.door.n() == i+1 })
				}
				w.end() // the session ends (a visit runs until then)
				dt.wait()
			}
			var pushed int
			for _, it := range dt.items() {
				if it.Category == "signal" {
					pushed++
				}
			}
			if pushed != c.pushes {
				t.Fatalf("%d doorbell.stranger pushes over %d sessions, want %d", pushed, len(c.steps), c.pushes)
			}
			if c.visits > 0 && dt.door.n() != c.visits {
				t.Fatalf("%d visits, want %d", dt.door.n(), c.visits)
			}
		})
	}
}
