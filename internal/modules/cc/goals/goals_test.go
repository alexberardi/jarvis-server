package goals

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/db"
)

func newStore(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "j.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := db.Migrate(ctx, d, "cc", os.DirFS(filepath.Join("..", "migrations"))); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	return &Store{DB: d, Now: func() time.Time { return now }}, &now
}

func TestCreateSaveAppendList(t *testing.T) {
	ctx := context.Background()
	s, now := newStore(t)
	if _, err := s.Create(ctx, Goal{HouseholdID: "hh", UserID: 7, Title: "", Objective: "x"}); err == nil {
		t.Fatal("a goal with no title was stored")
	}
	g, err := s.Create(ctx, Goal{HouseholdID: "hh", UserID: 7, Title: "Minivan", Objective: "find a used minivan under $25k",
		ErrandsPerWeek: DefaultErrandsPerWeek})
	if err != nil {
		t.Fatal(err)
	}
	if g.RenewAt == nil || !g.RenewAt.Equal(now.Add(RenewAfter)) {
		t.Fatalf("no deadline: renew at %v", g.RenewAt)
	}
	dl := now.Add(48 * time.Hour)
	other, err := s.Create(ctx, Goal{HouseholdID: "hh", UserID: 8, Title: "Flights", Objective: "Denver in March", Deadline: &dl})
	if err != nil || other.RenewAt != nil {
		t.Fatalf("deadline goal: renew %v, %v", other.RenewAt, err)
	}
	if err := s.Append(ctx, "hh", g.ID, EntryMember, "  under 80k miles "); err != nil {
		t.Fatal(err)
	}
	if err := s.Append(ctx, "other-hh", g.ID, EntryNote, "not mine"); err != nil {
		t.Fatal(err)
	}
	wake := now.Add(time.Hour)
	g.NextWakeAt, g.Outcome = &wake, ""
	if ok, err := s.Save(ctx, g); !ok || err != nil {
		t.Fatalf("save: %v %v", ok, err)
	}
	got, err := s.Get(ctx, "hh", g.ID)
	if err != nil || got == nil {
		t.Fatalf("get: %v %v", got, err)
	}
	if len(got.Progress) != 1 || got.Progress[0].Text != "under 80k miles" || got.Progress[0].Kind != EntryMember {
		t.Fatalf("progress %+v", got.Progress)
	}
	if got.NextWakeAt == nil || !got.NextWakeAt.Equal(wake) {
		t.Fatalf("wake %v", got.NextWakeAt)
	}
	if g, _ := s.Get(ctx, "other-hh", g.ID); g != nil {
		t.Fatal("another household read the goal")
	}
	mine, _ := s.List(ctx, "hh", &got.UserID, StateActive)
	if len(mine) != 1 || mine[0].ID != g.ID {
		t.Fatalf("member's list %v", mine)
	}
	if n, _ := s.CountLive(ctx, "hh", 7); n != 1 {
		t.Fatalf("live %d", n)
	}
	if ok, _ := s.SetState(ctx, "hh", g.ID, StateDone); !ok {
		t.Fatal("not stopped")
	}
	if ok, _ := s.SetWake(ctx, "hh", g.ID, &wake); ok {
		t.Fatal("a wake was set on a stopped goal")
	}
	if act, _ := s.Active(ctx); len(act) != 1 || act[0].ID != other.ID {
		t.Fatalf("active %v", act)
	}
	if err := s.DB.Tx(ctx, func(tx *sql.Tx) error { return s.PurgeUser(ctx, tx, 8) }); err != nil {
		t.Fatal(err)
	}
	if g, _ := s.Get(ctx, "hh", other.ID); g != nil {
		t.Fatal("purged member's goal is still there")
	}
}

func TestAppendKeepsTheNewest(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	g, err := s.Create(ctx, Goal{HouseholdID: "hh", UserID: 7, Title: "t", Objective: "o"})
	if err != nil {
		t.Fatal(err)
	}
	for i := range MaxLog + 5 {
		if err := s.Append(ctx, "hh", g.ID, EntryNote, string(rune('a'+i%26))+time.Duration(i).String()); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := s.Get(ctx, "hh", g.ID)
	if len(got.Progress) != MaxLog || got.Progress[MaxLog-1].Text != string(rune('a'+(MaxLog+4)%26))+time.Duration(MaxLog+4).String() {
		t.Fatalf("%d entries, last %+v", len(got.Progress), got.Progress[len(got.Progress)-1])
	}
}

func TestParseStepAndNextWake(t *testing.T) {
	for _, c := range []struct {
		in, act string
		bad     bool
	}{
		{`{"action":"wait","message":"x","note":"","next_wake_hours":24}`, ActWait, false},
		{`{"action":"ask","message":"What's your budget?","note":"","next_wake_hours":24}`, ActAsk, false},
		{`{"action":"update","message":"  ","note":"","next_wake_hours":24}`, "", true},
		{`{"action":"buy","message":"x","note":"","next_wake_hours":24}`, "", true},
		{`not json`, "", true},
	} {
		s, err := ParseStep(c.in)
		if (err != nil) != c.bad || s.Action != c.act {
			t.Errorf("%s: %+v %v", c.in, s, err)
		}
		if s.Action == ActWait && s.Message != "" {
			t.Errorf("wait kept its message")
		}
	}
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	if got := NextWake(now, 0, nil); !got.Equal(now.Add(MinWake)) {
		t.Errorf("0 hours: %v", got)
	}
	if got := NextWake(now, 1000, nil); !got.Equal(now.Add(MaxWake)) {
		t.Errorf("1000 hours: %v", got)
	}
	dl := now.Add(3 * time.Hour)
	if got := NextWake(now, 24, &dl); !got.Equal(dl) {
		t.Errorf("past the deadline: %v", got)
	}
	g := Goal{Title: "Minivan", Objective: "used minivan", CreatedAt: now, Progress: []Entry{{At: now, Kind: EntryMember, Text: "under 80k miles"}}}
	p := PlannerPrompt(g, now, nil, true, Work{ErrandsLeft: 2, Calls: "no phone calls", Errands: []Child{{Title: "Search listings", State: "running", At: now}}})
	for _, want := range []string{`Goal: "Minivan"`, "Deadline: none.", `[the member said] "under 80k miles"`, "deadline has passed",
		`"Search listings": running`, "Errands left this week: 2 (no phone calls)", "You cannot set a watch now.", "Watches you set: none."} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}

	for txt, ok := range map[string]bool{
		`{"action":"errand","task":"search listings","message":"","note":"","next_wake_hours":24}`:                         true,
		`{"action":"errand","task":" ","message":"","note":"","next_wake_hours":24}`:                                       false,
		`{"action":"watch","watch":{"query":"fares","op":"lt","value":"250"},"message":"","note":"","next_wake_hours":24}`: true,
		`{"action":"watch","watch":{"op":"lt"},"message":"","note":"","next_wake_hours":24}`:                               false,
		`{"action":"watch","message":"","note":"","next_wake_hours":24}`:                                                   false,
		`{"action":"wait","watch":"","task":"","message":"","note":"","next_wake_hours":24}`:                               true,
		`{"action":"watch","watch":"","message":"","note":"","next_wake_hours":24}`:                                        false,
	} {
		if _, err := ParseStep(txt); (err == nil) != ok {
			t.Errorf("ParseStep(%s) err = %v", txt, err)
		}
	}
	g.Progress = append(g.Progress, Entry{Kind: EntryErrand, Text: "search"}, Entry{Kind: EntryResult, Text: "found 2"})
	if MemberSpoke(g) {
		t.Error("an errand's result counted as the member speaking")
	}
}

func TestGuard(t *testing.T) {
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	asked := Goal{Progress: []Entry{{Kind: EntryAsk, Text: "budget?"}, {Kind: EntryNote, Text: "waiting"}}}
	if s, why := Guard(asked, Step{Action: ActAsk, Message: "budget??", NextWakeHours: 24}, now, false, Work{}); s.Action != ActWait || s.Message != "" || why == "" {
		t.Errorf("a second ask before an answer: %+v", s)
	}
	asked.Progress = append(asked.Progress, Entry{Kind: EntryMember, Text: "25k"})
	if s, _ := Guard(asked, Step{Action: ActAsk, Message: "colour?", NextWakeHours: 24}, now, false, Work{}); s.Action != ActAsk {
		t.Errorf("an ask after the answer was dropped: %+v", s)
	}
	if s, _ := Guard(Goal{}, Step{Action: ActDone, Message: "done"}, now, false, Work{}); s.Action != ActWait {
		t.Errorf("done without the member: %+v", s)
	}
	if s, _ := Guard(Goal{}, Step{Action: ActWait}, now, true, Work{}); s.Action != ActDone {
		t.Errorf("final: %+v", s)
	}
	running := Work{Errands: []Child{{Title: "Search", State: "running"}}}
	if s, why := Guard(Goal{}, Step{Action: ActErrand, Task: "search again"}, now, false, running); s.Action != ActWait || s.Task != "" || why == "" {
		t.Errorf("a second errand while one runs: %+v", s)
	}
	for _, st := range []string{"done", "failed", "cancelled", "expired", "partial"} {
		w := Work{Errands: []Child{{Title: "Search", State: st}}}
		if s, _ := Guard(Goal{}, Step{Action: ActErrand, Task: "search again"}, now, false, w); s.Action != ActErrand {
			t.Errorf("an errand after one %s was dropped", st)
		}
	}
	dl := now.Add(30 * time.Hour)
	if s, _ := Guard(Goal{Deadline: &dl}, Step{Action: ActWait, NextWakeHours: 48}, now, false, Work{}); s.NextWakeHours != 30 {
		t.Errorf("wake past the deadline: %+v", s)
	}
}

func TestWeek(t *testing.T) {
	start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	g := Goal{Title: "Minivan", CreatedAt: start}
	if !WeekDue(g).Equal(start.Add(Week)) {
		t.Fatalf("first due %v", WeekDue(g))
	}
	now := start.Add(Week)
	if s := WeekSummary(g, now); !strings.HasPrefix(s, "A quiet week") {
		t.Errorf("quiet: %s", s)
	}
	g.Progress = []Entry{
		{At: start.Add(-time.Hour), Kind: EntryUpdate, Text: "too old"},
		{At: start.Add(24 * time.Hour), Kind: EntryErrand, Text: "search"},
		{At: start.Add(25 * time.Hour), Kind: EntryResult, Text: "2 listings"},
		{At: start.Add(26 * time.Hour), Kind: EntryUpdate, Text: "Two minivans under budget."},
		{At: start.Add(27 * time.Hour), Kind: EntryNote, Text: "thinking"},
	}
	if s := WeekSummary(g, now); s != "This week: 1 errand, 1 result, 1 message to you. Latest: Two minivans under budget." {
		t.Errorf("summary: %s", s)
	}
	g.Progress = append(g.Progress, Entry{At: now, Kind: EntryWeek, Text: "sent"})
	if !WeekDue(g).Equal(now.Add(Week)) {
		t.Errorf("next due %v", WeekDue(g))
	}
}
