package main

import (
	"context"
	"fmt"
	"sync"

	"github.com/alexberardi/jarvis-server/internal/agent/alarms"
	"github.com/alexberardi/jarvis-server/internal/agent/builtins"
	"github.com/alexberardi/jarvis-server/internal/agent/playback"
)

// alarmSource is the alarm ringing on this node as a playback source (ALARMS.md D14): while it
// rings it takes over the app's banner and the web's Now Playing from music, with Stop and
// Snooze, which reach the alarm runner like the Pi's button.
type alarmSource struct {
	report func(*playback.State) // the hub's Report, so the banner shows at once; set before use

	mu      sync.Mutex
	ringing *alarms.Alarm
	act     func(alarms.Outcome) bool // the runner's Act; nil until the alarms start
}

func (*alarmSource) ID() string   { return "alarm" }
func (*alarmSource) Name() string { return "Alarm" }

func (s *alarmSource) setAct(act func(alarms.Outcome) bool) {
	s.mu.Lock()
	s.act = act
	s.mu.Unlock()
}

// rang is the ring starting (a) or ending (nil).
func (s *alarmSource) rang(a *alarms.Alarm) {
	s.mu.Lock()
	s.ringing = a
	st := s.stateLocked()
	s.mu.Unlock()
	if s.report != nil {
		s.report(st)
	}
}

func (s *alarmSource) stateLocked() *playback.State {
	a := s.ringing
	if a == nil {
		return nil
	}
	title := a.Label
	if title == "" {
		title = "Alarm"
	}
	return &playback.State{State: "playing", MediaTitle: title, MediaArtist: builtins.SpokenTime(a.Time),
		Actions: append([]string(nil), playback.RingActions...)}
}

func (s *alarmSource) Status(context.Context) (*playback.State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stateLocked(), nil
}

// Control stops or snoozes the ring. The ring ends between bursts, so nothing shows from now on.
func (s *alarmSource) Control(_ context.Context, action string, _ map[string]any) (*playback.State, error) {
	o, ok := map[string]alarms.Outcome{"stop": alarms.Stopped, "snooze": alarms.Snoozed}[action]
	if !ok {
		return nil, fmt.Errorf("an alarm can't %s", action)
	}
	s.mu.Lock()
	act := s.act
	s.mu.Unlock()
	if act != nil {
		act(o)
	}
	return nil, nil
}
