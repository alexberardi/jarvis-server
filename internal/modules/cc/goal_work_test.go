package cc

import (
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/errands"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/goals"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/watches"
)

func (ge *goalEnv) planJobs() []string {
	ge.t.Helper()
	rows, err := ge.m.deps.DB.Read.Query(`SELECT CAST(payload AS TEXT) FROM platform_jobs WHERE type = ? ORDER BY id`, errands.JobPlan)
	if err != nil {
		ge.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			ge.t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

func lastKind(g goals.Goal, kind string) *goals.Entry {
	for i := len(g.Progress) - 1; i >= 0; i-- {
		if g.Progress[i].Kind == kind {
			return &g.Progress[i]
		}
	}
	return nil
}

// A wake starts errands within the weekly budget and hears back from them early.
func TestGoalErrands(t *testing.T) {
	ge := newGoalEnv(t)
	withErrandQueue(t, ge.env)
	r := ge.tool(&setGoalTool{m: ge.m}, 7, "title", "Minivan", "objective", "a used minivan under $25k")
	id := r["goal_id"].(string)
	errand := `{"action":"errand","task":"Search used minivan listings under $25k","message":"","note":"start looking","next_wake_hours":24}`

	ge.llm.answers = []string{errand}
	ge.wake(id)
	jobs := ge.planJobs()
	if len(jobs) != 1 || !strings.Contains(jobs[0], `"goal_id":"`+id+`"`) || !strings.Contains(jobs[0], "Search used minivan") ||
		strings.Contains(jobs[0], "make_phone_call") {
		t.Fatalf("plan jobs %v", jobs)
	}
	g := ge.goal(id)
	if e := lastKind(g, goals.EntryErrand); e == nil || e.Text != "Search used minivan listings under $25k" {
		t.Fatalf("log %+v", g.Progress)
	}
	if len(ge.items()) != 0 {
		t.Fatal("an errand step posted a message; the errand's own card does that")
	}

	// The run finishes: the goal logs it and wakes in a minute.
	ge.m.goalErrandDone(ge.ctx, id, sigHH, errands.ChildReport{Title: "Minivan search", Status: "success", Message: "3 listings"})
	if g = ge.goal(id); lastKind(g, goals.EntryResult) == nil || !g.NextWakeAt.Equal(ge.clock().Add(goalNoteWake)) {
		t.Fatalf("after the result %+v", g)
	}
	ge.llm.answers = []string{step("wait", "", 24)}
	ge.wake(id)
	p := lastText(ge.llm.reqs[1].Messages[1])
	if !strings.Contains(p, `[result] "Errand “Minivan search” success: 3 listings"`) || !strings.Contains(p, "Errands left this week: 4 (no phone calls)") {
		t.Fatalf("prompt %s", p)
	}

	// Out of budget: no errand, and the log says why.
	if r := ge.tool(&changeGoalTool{m: ge.m}, 7, "goal", id, "errands_per_week", "500"); r["error"] != "invalid" ||
		strings.Contains(ge.goal(id).Progress[len(ge.goal(id).Progress)-1].Text, "500") {
		t.Fatalf("an out-of-range budget: %v", r)
	}
	ge.tool(&changeGoalTool{m: ge.m}, 7, "goal", id, "errands_per_week", "1")
	ge.llm.answers = []string{errand}
	ge.wake(id)
	if len(ge.planJobs()) != 1 {
		t.Fatal("an errand past the budget was started")
	}
	if g = ge.goal(id); g.ErrandsPerWeek != 1 || !strings.Contains(lastKind(g, goals.EntryNote).Text, "none are left this week") {
		t.Fatalf("over budget %+v", g)
	}
	if !strings.Contains(lastText(ge.llm.reqs[2].Messages[1]), "Errands left this week: none") {
		t.Fatal("the prompt didn't say the budget is spent")
	}
	// A week later the budget is back.
	ge.advance(8 * 24 * time.Hour)
	ge.llm.answers = []string{errand}
	ge.wake(id)
	if len(ge.planJobs()) != 2 {
		t.Fatal("the budget didn't come back after a week")
	}

	// A stopped goal hears nothing more.
	ge.tool(&changeGoalTool{m: ge.m}, 7, "goal", id, "action", "stop")
	ge.m.goalErrandDone(ge.ctx, id, sigHH, errands.ChildReport{Title: "late", Status: "success"})
	if g = ge.goal(id); g.State != goals.StateDone || g.NextWakeAt != nil {
		t.Fatalf("a result woke a stopped goal %+v", g)
	}
}

// A wake sets a web watch tied to the goal, only when watches and web fetches are on; the
// watch's alert wakes the goal, and the goal's end stops the watch.
func TestGoalWatches(t *testing.T) {
	ge := newGoalEnv(t)
	r := ge.tool(&setGoalTool{m: ge.m}, 7, "title", "Flights", "objective", "cheap flights to Denver",
		"deadline", ge.clock().AddDate(0, 0, 20).Format("2006-01-02"))
	id := r["goal_id"].(string)
	watch := `{"action":"watch","watch":{"query":"flights to Denver March","look_for":"the lowest fare","op":"lt","value":"250"},"message":"","note":"","next_wake_hours":48}`

	ge.llm.answers = []string{watch}
	ge.wake(id)
	if g := ge.goal(id); !strings.Contains(lastKind(g, goals.EntryNote).Text, "watches are off") {
		t.Fatalf("watches off %+v", g.Progress)
	}
	if !strings.Contains(lastText(ge.llm.reqs[0].Messages[1]), "You cannot set a watch now.") {
		t.Fatal("the prompt offered a watch")
	}

	ge.set(settingWatchesEnabled, true, sigHH)
	ge.set(settingWebScrapingExternal, true, sigHH)
	ge.llm.answers = []string{watch}
	ge.wake(id)
	uid := int64(7)
	ws, err := ge.m.watches.List(ge.ctx, sigHH, &uid)
	if err != nil || len(ws) != 1 {
		t.Fatal(ws, err)
	}
	w := ws[0]
	g := ge.goal(id)
	if w.GoalID != id || w.Source.Query != "flights to Denver March" || w.Condition.Op != "lt" || w.ExpiresAt == nil ||
		!w.ExpiresAt.Equal(*g.Deadline) || lastKind(g, goals.EntryWatch) == nil {
		t.Fatalf("watch %+v log %+v", w, g.Progress)
	}

	ge.m.fireWatch(ge.ctx, w, "300", watchObservation{Value: "229"}, "229, below 250")
	if g = ge.goal(id); lastKind(g, goals.EntryResult) == nil || !g.NextWakeAt.Equal(ge.clock().Add(goalNoteWake)) {
		t.Fatalf("the alert didn't reach the goal %+v", g)
	}

	ge.tool(&changeGoalTool{m: ge.m}, 7, "goal", id, "action", "stop")
	if x, _ := ge.m.watches.Get(ge.ctx, sigHH, w.ID); x == nil || x.State != watches.StateDone {
		t.Fatalf("the goal's watch outlived it: %+v", x)
	}
}
