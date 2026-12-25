package alarms

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

func ny(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func at(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.ParseInLocation("2006-01-02 15:04", s, ny(t))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func local(v time.Time, loc *time.Location) string {
	return v.In(loc).Format("Mon 2006-01-02 15:04 MST")
}

var weekdays = Days{1, 2, 3, 4, 5}

// The bug that would be infuriating: an alarm an hour early or late across a DST change. The
// local time stays put on the days around both changes (2027-03-14 spring forward, 2026-11-01
// fall back in New York).
func TestNextKeepsLocalTimeAcrossDST(t *testing.T) {
	loc := ny(t)
	daily := Alarm{Time: "06:50", Days: Days{0, 1, 2, 3, 4, 5, 6}, Enabled: true}
	for _, c := range []struct{ after, want string }{
		{"2027-03-13 07:00", "Sun 2027-03-14 06:50 EDT"}, // the morning after spring forward
		{"2027-03-14 07:00", "Mon 2027-03-15 06:50 EDT"},
		{"2026-10-31 07:00", "Sun 2026-11-01 06:50 EST"}, // the morning after fall back
		{"2026-11-01 07:00", "Mon 2026-11-02 06:50 EST"},
	} {
		got, ok := daily.Next(at(t, c.after), loc)
		if !ok || local(got, loc) != c.want {
			t.Errorf("after %s: %s, want %s", c.after, local(got, loc), c.want)
		}
	}
	// The night before a change, the wait is 23 or 25 hours, not 24.
	sat, _ := daily.Next(at(t, "2027-03-13 06:51"), loc)
	if d := sat.Sub(at(t, "2027-03-13 06:50")); d != 23*time.Hour {
		t.Errorf("spring-forward night lasts %v, want 23h", d)
	}
}

// A time the clocks skip rings after the jump, never before it.
func TestNextInTheSkippedHourRingsLate(t *testing.T) {
	loc := ny(t)
	a := Alarm{Time: "02:30", Days: Days{0}, Enabled: true}
	got, _ := a.Next(at(t, "2027-03-13 12:00"), loc)
	if local(got, loc) != "Sun 2027-03-14 03:30 EDT" {
		t.Fatalf("got %s, want 03:30 EDT (Go's own time.Date says 01:30 EST)", local(got, loc))
	}
}

// A time that happens twice rings at the first and not again at the second.
func TestNextInTheRepeatedHourRingsOnce(t *testing.T) {
	loc := ny(t)
	a := Alarm{Time: "01:30", Days: Days{0, 1}, Enabled: true}
	first, _ := a.Next(at(t, "2026-10-31 12:00"), loc)
	if local(first, loc) != "Sun 2026-11-01 01:30 EDT" {
		t.Fatalf("first %s", local(first, loc))
	}
	a.LastRang = first.UTC().Format(time.RFC3339)
	second := first.Add(30 * time.Minute) // past the first, before the repeat
	next, _ := a.Next(second, loc)
	if local(next, loc) != "Mon 2026-11-02 01:30 EST" {
		t.Fatalf("after ringing, next %s; want Monday, not the repeated 01:30", local(next, loc))
	}
}

func TestNextDaysSkipOnceAndOff(t *testing.T) {
	loc := ny(t)
	mon := at(t, "2026-11-23 08:00") // a Monday
	a := Alarm{Time: "06:50", Days: weekdays, Enabled: true}
	if got, _ := a.Next(mon, loc); local(got, loc) != "Tue 2026-11-24 06:50 EST" {
		t.Errorf("weekdays: %s", local(got, loc))
	}
	a.SkipDate = "2026-11-24"
	if got, _ := a.Next(mon, loc); local(got, loc) != "Wed 2026-11-25 06:50 EST" {
		t.Errorf("tomorrow skipped: %s", local(got, loc))
	}
	fri := at(t, "2026-11-27 08:00")
	a.SkipDate = ""
	if got, _ := a.Next(fri, loc); local(got, loc) != "Mon 2026-11-30 06:50 EST" {
		t.Errorf("over the weekend: %s", local(got, loc))
	}
	once := Alarm{Time: "07:15", Enabled: true, CreatedAt: mon.UTC().Format(time.RFC3339)}
	if got, _ := once.Next(mon.Add(-time.Hour), loc); local(got, loc) != "Tue 2026-11-24 07:15 EST" {
		t.Errorf("once, set at 08:00: %s; want the next 07:15", local(got, loc))
	}
	a.Enabled = false
	if _, ok := a.Next(mon, loc); ok {
		t.Error("a disabled alarm rings")
	}
	a.Enabled, a.Time = true, "7am"
	if _, ok := a.Next(mon, loc); ok {
		t.Error("a bad time rings")
	}
	snoozed := Alarm{Time: "06:50", Days: weekdays, Enabled: true, SnoozeUntil: at(t, "2026-11-23 09:00").UTC().Format(time.RFC3339)}
	if got, _ := snoozed.Next(mon, loc); local(got, loc) != "Mon 2026-11-23 09:00 EST" {
		t.Errorf("snoozed: %s", local(got, loc))
	}
}

// fakeClock drives Run: After returns at once, moving the clock to the deadline.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
	ch := make(chan time.Time, 1)
	ch <- c.now
	return ch
}

type store struct {
	mu sync.Mutex
	m  map[string]Alarm
}

func (s *store) list() []Alarm {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Alarm
	for _, a := range s.m {
		out = append(out, a)
	}
	return out
}
func (s *store) save(a Alarm) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.m[a.ID]; !ok {
		return false
	}
	s.m[a.ID] = a
	return true
}
func (s *store) get(id string) Alarm { s.mu.Lock(); defer s.mu.Unlock(); return s.m[id] }

type ring struct {
	at  time.Time
	out Outcome
}

func runner(t *testing.T, clk *fakeClock, st *store, outcomes ...Outcome) (*Runner, *[]ring, *[]Alarm, context.Context, context.CancelFunc) {
	t.Helper()
	var rang []ring
	var missed []Alarm
	ctx, cancel := context.WithCancel(context.Background())
	r := &Runner{List: st.list, Save: st.save, Loc: func() *time.Location { return ny(t) },
		Snooze: func() time.Duration { return 9 * time.Minute }, Now: clk.Now, After: clk.After,
		Missed: func(_ context.Context, a Alarm) { missed = append(missed, a) }}
	r.Ring = func(context.Context, Alarm, <-chan Outcome) (Outcome, error) {
		o := outcomes[0]
		if len(outcomes) > 1 {
			outcomes = outcomes[1:]
		} else {
			defer cancel() // the last one scripted: stop the test's Run
		}
		rang = append(rang, ring{clk.Now(), o})
		return o, nil
	}
	return r, &rang, &missed, ctx, cancel
}

// A weekday alarm snoozed once rings again 9 minutes later, then is stopped and comes back
// on the next weekday, not the same morning.
func TestRunSnoozeThenStop(t *testing.T) {
	clk := &fakeClock{now: at(t, "2026-11-23 22:00")} // Monday night
	st := &store{m: map[string]Alarm{"a": {ID: "a", Time: "06:50", Days: weekdays, Enabled: true}}}
	r, rang, missed, ctx, cancel := runner(t, clk, st, Snoozed, Stopped)
	defer cancel()
	r.Run(ctx)
	loc := ny(t)
	if len(*rang) != 2 || local((*rang)[0].at, loc) != "Tue 2026-11-24 06:50 EST" || local((*rang)[1].at, loc) != "Tue 2026-11-24 06:59 EST" {
		t.Fatalf("rang %v", *rang)
	}
	a := st.get("a")
	if a.SnoozeUntil != "" || !a.Enabled || len(*missed) != 0 {
		t.Fatalf("after stop: %+v, missed %d", a, len(*missed))
	}
	if next, _ := a.Next(clk.Now(), loc); local(next, loc) != "Wed 2026-11-25 06:50 EST" {
		t.Fatalf("next %s", local(next, loc))
	}
}

// Unanswered, a one-time alarm leaves the inbox note and turns itself off.
func TestRunTimeoutOfAOneTimeAlarm(t *testing.T) {
	clk := &fakeClock{now: at(t, "2026-11-23 22:00")}
	st := &store{m: map[string]Alarm{"a": {ID: "a", Time: "06:00", Enabled: true, CreatedAt: clk.now.UTC().Format(time.RFC3339)}}}
	r, rang, missed, ctx, cancel := runner(t, clk, st, TimedOut)
	defer cancel()
	r.Run(ctx)
	if len(*rang) != 1 || len(*missed) != 1 || st.get("a").Enabled {
		t.Fatalf("rang %v, missed %v, alarm %+v", *rang, *missed, st.get("a"))
	}
}

// An alarm due while the node was off rings when it is back within Grace, and not after.
func TestRunAfterDowntime(t *testing.T) {
	for _, c := range []struct {
		back  string
		rings bool
	}{{"2026-11-24 06:51", true}, {"2026-11-24 07:30", false}} {
		clk := &fakeClock{now: at(t, c.back)}
		st := &store{m: map[string]Alarm{"a": {ID: "a", Time: "06:50", Days: weekdays, Enabled: true}}}
		r, rang, _, ctx, cancel := runner(t, clk, st, Stopped)
		r.Run(ctx)
		cancel()
		first := local((*rang)[0].at, ny(t))
		if late := first == "Tue 2026-11-24 "+c.back[11:]+" EST"; late != c.rings {
			t.Errorf("back at %s: first ring %s", c.back, first)
		}
	}
}

func TestActOnlyWhileRinging(t *testing.T) {
	r := &Runner{}
	if r.Act(Stopped) || r.Ringing() {
		t.Fatal("acted with nothing ringing")
	}
}

// ActOn acts only on the alarm ringing now: a tap on an earlier ring's push does nothing (D13).
func TestActOnOnlyTheRingingAlarm(t *testing.T) {
	clk := &fakeClock{now: at(t, "2026-11-23 22:00")}
	st := &store{m: map[string]Alarm{"a": {ID: "a", Time: "06:50", Days: weekdays, Enabled: true}}}
	r, _, _, ctx, cancel := runner(t, clk, st, Stopped)
	defer cancel()
	var other, mine bool
	r.Ring = func(_ context.Context, a Alarm, ctl <-chan Outcome) (Outcome, error) {
		defer cancel()
		other, mine = r.ActOn("b", Stopped), r.ActOn(a.ID, Snoozed)
		return <-ctl, nil
	}
	r.Run(ctx)
	if other || !mine || r.ActOn("a", Stopped) {
		t.Fatalf("ActOn: another alarm %v, the ringing one %v, after the ring true", other, mine)
	}
	if st.get("a").SnoozeUntil == "" {
		t.Fatalf("not snoozed: %+v", st.get("a"))
	}
}

// "Ten more minutes" (D6): a snooze length said during the ring replaces the default once.
func TestSnoozeForASpokenLength(t *testing.T) {
	clk := &fakeClock{now: at(t, "2026-11-23 22:00")}
	st := &store{m: map[string]Alarm{"a": {ID: "a", Time: "06:50", Days: weekdays, Enabled: true}}}
	r, _, _, ctx, cancel := runner(t, clk, st, Stopped)
	defer cancel()
	r.SnoozeFor(time.Hour) // nothing ringing: ignored
	r.Ring = func(context.Context, Alarm, <-chan Outcome) (Outcome, error) {
		defer cancel()
		r.SnoozeFor(10 * time.Minute)
		return Snoozed, nil
	}
	r.Run(ctx)
	if got, want := st.get("a").SnoozeUntil, clk.Now().Add(10*time.Minute).UTC().Format(time.RFC3339); got != want {
		t.Fatalf("snoozed until %s, want %s", got, want)
	}
}

func TestDays(t *testing.T) {
	for in, want := range map[string]string{"weekdays": "mon,tue,wed,thu,fri", "Saturday, sunday": "sun,sat", "daily": "sun,mon,tue,wed,thu,fri,sat",
		"every day": "sun,mon,tue,wed,thu,fri,sat", "mon wed fri mon": "mon,wed,fri", "": ""} {
		d, err := ParseDays(in)
		if err != nil || d.String() != want {
			t.Errorf("%q: %v %v, want %s", in, d, err, want)
		}
	}
	if _, err := ParseDays("someday"); err == nil {
		t.Error("someday parsed")
	}
	for days, want := range map[string]string{"mon,tue,wed,thu,fri": "weekdays", "fri": "Fridays", "mon,fri": "Monday and Friday", "": ""} {
		d, _ := ParseDays(days)
		if d.Say() != want {
			t.Errorf("%s says %q, want %q", days, d.Say(), want)
		}
	}
	var a Alarm
	if err := json.Unmarshal([]byte(`{"days":[1,3]}`), &a); err != nil || a.Days.String() != "mon,wed" {
		t.Errorf("a number list: %v %v", a.Days, err)
	}
	b, _ := json.Marshal(Alarm{Days: Days{0, 6}})
	if !strings.Contains(string(b), `"days":"sun,sat"`) {
		t.Errorf("stored as %s", b)
	}
}

// "Then the morning briefing": only a stop of an alarm that has it starts the briefing; a
// snooze or an unanswered ring does not.
func TestBriefingAfterStop(t *testing.T) {
	for _, c := range []struct {
		then     bool
		outcomes []Outcome
		want     int
	}{
		{true, []Outcome{Snoozed, Stopped}, 1},
		{true, []Outcome{Snoozed}, 0},
		{true, []Outcome{TimedOut}, 0},
		{false, []Outcome{Stopped}, 0},
	} {
		clk := &fakeClock{now: at(t, "2026-11-23 22:00")}
		st := &store{m: map[string]Alarm{"a": {ID: "a", Time: "06:50", Days: weekdays, Enabled: true, ThenBriefing: c.then}}}
		r, _, _, ctx, cancel := runner(t, clk, st, c.outcomes...)
		var briefed []string
		r.Briefing = func(_ context.Context, a Alarm) { briefed = append(briefed, a.ID) }
		r.Run(ctx)
		cancel()
		if len(briefed) != c.want {
			t.Errorf("then %v, %v: briefed %d times, want %d", c.then, c.outcomes, len(briefed), c.want)
		}
	}
}

// A record saved before then_briefing existed loads with it off.
func TestThenBriefingOldRecord(t *testing.T) {
	var a Alarm
	if err := json.Unmarshal([]byte(`{"alarm_id":"a","time":"06:50","days":"weekdays","enabled":true}`), &a); err != nil || a.ThenBriefing {
		t.Fatalf("%+v %v", a, err)
	}
}
