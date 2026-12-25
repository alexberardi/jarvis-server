// Package alarms is a node's alarm clock (docs/ALARMS.md): the alarms are the node's own,
// kept in its command data (D3), scheduled here in the household's zone with no server
// (D8: a time and a set of weekdays, an empty set ringing once), and rung through Ring.
package alarms

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
)

// Days is the weekdays an alarm repeats on, 0 Sunday … 6 Saturday, sorted. It is stored as
// text ("mon,tue,wed"), so the app's and web's record editors can change it.
type Days []int

var dayNames = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

// ParseDays reads "weekdays", "weekends", "daily" / "every day", and day names or their first
// three letters, separated by commas or spaces ("" is once).
func ParseDays(s string) (Days, error) {
	var out Days
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		switch w {
		case "weekdays":
			out = append(out, 1, 2, 3, 4, 5)
			continue
		case "weekends":
			out = append(out, 0, 6)
			continue
		case "daily", "everyday", "every", "day":
			out = append(out, 0, 1, 2, 3, 4, 5, 6)
			continue
		}
		i := slices.IndexFunc(dayNames, func(n string) bool { return len(w) >= 3 && strings.HasPrefix(w, n) })
		if i < 0 {
			return nil, fmt.Errorf("%q is not a day", w)
		}
		out = append(out, i)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

func (d Days) String() string {
	names := make([]string, len(d))
	for i, v := range d {
		names[i] = dayNames[v]
	}
	return strings.Join(names, ",")
}

// Say is how the days read aloud: "weekdays", "every day", "Monday and Friday"; "" once.
func (d Days) Say() string {
	switch d.String() {
	case "":
		return ""
	case "mon,tue,wed,thu,fri":
		return "weekdays"
	case "sun,sat":
		return "weekends"
	case "sun,mon,tue,wed,thu,fri,sat":
		return "every day"
	}
	full := make([]string, len(d))
	for i, v := range d {
		full[i] = time.Weekday(v).String()
	}
	if len(full) == 1 {
		return full[0] + "s"
	}
	return strings.Join(full[:len(full)-1], ", ") + " and " + full[len(full)-1]
}

func (d Days) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

func (d *Days) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		v, err := ParseDays(s)
		*d = v
		return err
	}
	var n []int
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*d = n
	return nil
}

// Alarm is one alarm as stored (command data under "alarm").
type Alarm struct {
	ID      string `json:"alarm_id"`
	Time    string `json:"time"` // "06:50", 24-hour, in the household's zone
	Days    Days   `json:"days"` // 0 Sunday … 6 Saturday; empty: once, the next time Time comes
	Label   string `json:"label,omitempty"`
	Enabled bool   `json:"enabled"`
	// SkipDate is a local date ("2026-11-24") whose ring is skipped: "cancel tomorrow's".
	SkipDate string `json:"skip_date,omitempty"`
	// ThenBriefing starts the morning briefing once the alarm is stopped (not snoozed).
	ThenBriefing bool `json:"then_briefing,omitempty"`
	// SnoozeUntil (RFC 3339) rings it again then, whatever its days.
	SnoozeUntil string `json:"snooze_until,omitempty"`
	// LastRang (RFC 3339) is the occurrence that last rang, so it never rings twice.
	LastRang  string `json:"last_rang,omitempty"`
	CreatedAt string `json:"created_at"`
}

// Clock parses Time; false for a bad one.
func (a Alarm) Clock() (h, m int, ok bool) {
	t, err := time.Parse("15:04", a.Time)
	if err != nil {
		return 0, 0, false
	}
	return t.Hour(), t.Minute(), true
}

func stamp(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

// Next is when a rings next, strictly after after, in loc: its snooze's end, else its next
// day at its time that isn't skipped. false: disabled, or a bad time.
func (a Alarm) Next(after time.Time, loc *time.Location) (time.Time, bool) {
	if !a.Enabled {
		return time.Time{}, false
	}
	if s := stamp(a.SnoozeUntil); s.After(after) {
		return s, true
	}
	h, m, ok := a.Clock()
	if !ok {
		return time.Time{}, false
	}
	floor := after
	if lr := stamp(a.LastRang); lr.After(floor) {
		floor = lr
	}
	if c := stamp(a.CreatedAt); len(a.Days) == 0 && c.After(floor) {
		floor = c // once: the first time it comes after being set
	}
	d := floor.In(loc)
	for i := range 8 {
		day := wallClock(d.Year(), d.Month(), d.Day()+i, h, m, loc)
		if !day.After(floor) || day.Format(time.DateOnly) == a.SkipDate {
			continue
		}
		if len(a.Days) == 0 || slices.Contains(a.Days, int(day.Weekday())) {
			return day, true
		}
	}
	return time.Time{}, false
}

// wallClock is h:m on that day in loc, never early. A time the clocks skip (2:30 on a
// spring-forward night) is the same time after the jump (3:30): time.Date alone gives the
// instant before it (1:30), an hour early. A time that happens twice (1:30 on a fall-back
// night) is the first; Next's floor keeps the second from ringing again.
func wallClock(y int, mo time.Month, d, h, m int, loc *time.Location) time.Time {
	t := time.Date(y, mo, d, h, m, 0, 0, loc)
	if t.Hour() == h && t.Minute() == m {
		return t
	}
	_, before := t.Zone()
	_, after := t.Add(6 * time.Hour).Zone() // past the transition
	return t.Add(time.Duration(after-before) * time.Second)
}

// Outcome is how a ring ended.
type Outcome int

const (
	Stopped Outcome = iota + 1
	Snoozed
	TimedOut // nobody answered within the ring limit
)

// Grace is how late an alarm still rings: one due while the node was off or busy rings when
// it comes back within this, and is dropped after it (an hour-late alarm helps nobody).
const Grace = 2 * time.Minute

// Recheck bounds a wait, so an edit from the app (which reaches the store, not the Runner) is
// seen within it.
const Recheck = 30 * time.Second

// Runner rings a node's alarms. Set the funcs, then Run.
type Runner struct {
	List   func() []Alarm        // the alarms now
	Save   func(Alarm) bool      // write back one that still exists; false: deleted meanwhile
	Loc    func() *time.Location // the household's zone, cached on the node
	Snooze func() time.Duration  // DEFAULT_SNOOZE_LENGTH
	Ring   func(context.Context, Alarm, <-chan Outcome) (Outcome, error)
	Missed func(context.Context, Alarm) // rang the whole limit unanswered: the inbox note
	// Briefing starts the morning briefing after a stop of an alarm with ThenBriefing; it must
	// not block (the next alarm waits on it). nil: none.
	Briefing func(context.Context, Alarm)
	Log      *slog.Logger

	Now   func() time.Time                     // nil: time.Now
	After func(time.Duration) <-chan time.Time // nil: time.After

	once    sync.Once
	wake    chan struct{}
	mu      sync.Mutex
	control chan Outcome  // the ring going on, nil when none
	ringing string        // its alarm's ID
	snooze  time.Duration // this ring's snooze length when said aloud (D6); 0: Snooze()
}

func (r *Runner) init() { r.once.Do(func() { r.wake = make(chan struct{}, 1) }) }

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Runner) after(d time.Duration) <-chan time.Time {
	if r.After != nil {
		return r.After(d)
	}
	return time.After(d)
}

func (r *Runner) log() *slog.Logger {
	if r.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return r.Log
}

// Wake makes Run look at the alarms again now (one was set, edited or deleted).
func (r *Runner) Wake() {
	r.init()
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Act stops or snoozes the alarm ringing now (button, app). false: none is ringing.
func (r *Runner) Act(o Outcome) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.control == nil {
		return false
	}
	select {
	case r.control <- o:
	default: // one already waiting
	}
	return true
}

// ActOn is Act for alarm id only: false when another alarm, or none, rings (a stale tap on an
// earlier ring's push, D13).
func (r *Runner) ActOn(id string, o Outcome) bool {
	r.mu.Lock()
	ringing := r.control != nil && r.ringing == id
	r.mu.Unlock()
	return ringing && r.Act(o)
}

// SnoozeFor sets the ringing alarm's snooze to d instead of the default ("ten more minutes",
// D6), for a Snoozed outcome that follows. Nothing ringing: no effect.
func (r *Runner) SnoozeFor(d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.control != nil && d > 0 {
		r.snooze = d
	}
}

// Ringing reports whether an alarm is ringing now.
func (r *Runner) Ringing() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.control != nil
}

// due is the alarm to ring next and when; false: none.
func (r *Runner) due(now time.Time) (Alarm, time.Time, bool) {
	loc := r.Loc()
	var best Alarm
	var at time.Time
	found := false
	for _, a := range r.List() {
		t, ok := a.Next(now.Add(-Grace), loc)
		if ok && (!found || t.Before(at)) {
			best, at, found = a, t, true
		}
	}
	return best, at, found
}

// Run rings the alarms until ctx ends.
func (r *Runner) Run(ctx context.Context) {
	r.init()
	for ctx.Err() == nil {
		now := r.now()
		a, at, ok := r.due(now)
		if ok && !at.After(now) {
			r.ring(ctx, a, at)
			continue
		}
		wait := Recheck
		if ok {
			wait = min(wait, at.Sub(now))
		}
		select {
		case <-ctx.Done():
		case <-r.wake:
		case <-r.after(wait):
		}
	}
}

// ring rings a's occurrence at and records how it ended.
func (r *Runner) ring(ctx context.Context, a Alarm, at time.Time) {
	ctl := make(chan Outcome, 1)
	r.mu.Lock()
	r.control, r.ringing = ctl, a.ID
	r.mu.Unlock()
	r.log().Info("alarms: ringing", "id", a.ID, "time", a.Time, "label", a.Label, "late", r.now().Sub(at).Round(time.Second))
	out, err := r.Ring(ctx, a, ctl)
	r.mu.Lock()
	r.control, r.ringing = nil, ""
	snooze := r.snooze
	r.snooze = 0
	r.mu.Unlock()
	if snooze <= 0 {
		snooze = r.Snooze()
	}
	if err != nil {
		if ctx.Err() != nil {
			return // shutting down: it rings again within Grace of the restart
		}
		r.log().Warn("alarms: could not ring", "id", a.ID, "err", err)
		out = TimedOut
	}
	r.log().Info("alarms: rang", "id", a.ID, "outcome", out)
	if a.LastRang = at.UTC().Format(time.RFC3339); stamp(a.SnoozeUntil).Equal(at) {
		a.LastRang = "" // a snooze's ring isn't an occurrence: keep the one before
		for _, b := range r.List() {
			if b.ID == a.ID {
				a.LastRang = b.LastRang
			}
		}
	}
	a.SnoozeUntil = ""
	if out == Snoozed {
		a.SnoozeUntil = r.now().Add(snooze).UTC().Format(time.RFC3339)
	} else if len(a.Days) == 0 {
		a.Enabled = false // a one-time alarm is done
	}
	if !r.Save(a) {
		return
	}
	if out == TimedOut && err == nil && r.Missed != nil {
		r.Missed(ctx, a)
	}
	if out == Stopped && err == nil && a.ThenBriefing && r.Briefing != nil {
		r.Briefing(ctx, a)
	}
}
