package cc

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/goals"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/servertools"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/watches"
)

type goalEnv struct {
	*sigEnv
	llm *scriptLLM
	ctx context.Context
}

func newGoalEnv(t *testing.T) *goalEnv {
	t.Helper()
	fake := &scriptLLM{}
	se := newSigEnv(t, func(m *Module) { m.LLM = fake })
	se.set(settingHouseholdTimezone, "America/New_York", sigHH)
	se.set(settingGoalsEnabled, true, sigHH)
	return &goalEnv{sigEnv: se, llm: fake, ctx: context.Background()}
}

func (ge *goalEnv) tool(tool servertools.ServerTool, uid int64, args ...any) map[string]any {
	ge.t.Helper()
	res, err := tool.Execute(ge.ctx, servertools.Call{Name: tool.Name(), Args: servertools.Obj(args...)},
		servertools.Turn{ConversationID: "c1", HouseholdID: sigHH, Speaker: servertools.Speaker{UserID: uid}})
	if err != nil {
		ge.t.Fatal(err)
	}
	return toolJSON(ge.t, res)
}

func (ge *goalEnv) goal(id string) goals.Goal {
	ge.t.Helper()
	g, err := ge.m.goals.Get(ge.ctx, sigHH, id)
	if err != nil || g == nil {
		ge.t.Fatal(g, err)
	}
	return *g
}

func (ge *goalEnv) wake(id string) {
	ge.t.Helper()
	if err := ge.m.wakeGoal(ge.ctx, sigHH, id); err != nil {
		ge.t.Fatal(err)
	}
}

func step(action, msg string, hours int) string {
	return `{"action":"` + action + `","message":"` + msg + `","note":"thought about it","next_wake_hours":` + strconv.Itoa(hours) + `}`
}

// set_goal / list_goals / change_goal: a known member's own goals, behind goals.enabled.
func TestGoalTools(t *testing.T) {
	ge := newGoalEnv(t)
	set, list, change := &setGoalTool{m: ge.m}, &listGoalsTool{m: ge.m}, &changeGoalTool{m: ge.m}
	if r := ge.tool(set, 0, "title", "Minivan", "objective", "used minivan"); r["error"] != "no_speaker" {
		t.Fatalf("unknown speaker: %v", r)
	}
	r := ge.tool(set, 7, "title", "Minivan", "objective", "find a used minivan under $25k", "deadline", "2020-01-31")
	if r["error"] != "bad_deadline" {
		t.Fatalf("past deadline: %v", r)
	}
	r = ge.tool(set, 7, "title", "Minivan", "objective", "find a used minivan under $25k")
	if r["status"] != "set" {
		t.Fatalf("set: %v", r)
	}
	g := ge.goal(r["goal_id"].(string))
	if g.UserID != 7 || g.ErrandsPerWeek != goals.DefaultErrandsPerWeek || g.CallsAllowed != 0 || g.NextWakeAt == nil ||
		!g.NextWakeAt.Equal(ge.clock().Add(goalFirstWake)) || g.RenewAt == nil {
		t.Fatalf("stored %+v", g)
	}
	ge.advance(time.Second) // list order is creation order
	r = ge.tool(set, 7, "title", "Flights", "objective", "flights to Denver for March", "deadline", "2027-03-31")
	fl := ge.goal(r["goal_id"].(string))
	if fl.Deadline == nil || fl.RenewAt != nil || fl.Deadline.In(ge.m.householdLocation(ge.ctx, sigHH)).Format("2006-01-02 15:04") != "2027-03-31 23:59" {
		t.Fatalf("deadline goal %+v", fl)
	}
	if gs := ge.tool(list, 7)["goals"].([]any); len(gs) != 2 {
		t.Fatalf("list: %v", gs)
	}
	if gs, _ := ge.tool(list, 8)["goals"].([]any); len(gs) != 0 {
		t.Fatalf("another member sees %v", gs)
	}
	if r := ge.tool(change, 8, "goal", g.ID, "note", "x"); r["error"] != "not_found" {
		t.Fatalf("another member's goal: %v", r)
	}
	if r := ge.tool(change, 7, "goal", "boat"); r["error"] != "not_found" {
		t.Fatalf("no match: %v", r)
	}
	ge.advance(time.Hour)
	r = ge.tool(change, 7, "goal", "minivan", "note", "under 80k miles")
	if r["status"] != "changed" {
		t.Fatalf("note: %v", r)
	}
	g = ge.goal(g.ID)
	if n := len(g.Progress); n != 1 || g.Progress[0].Kind != goals.EntryMember || !g.NextWakeAt.Equal(ge.clock().Add(goalNoteWake)) {
		t.Fatalf("after the note %+v", g)
	}
	ge.tool(change, 7, "goal", g.ID, "objective", "a used minivan under $25k that seats seven")
	if g = ge.goal(g.ID); len(g.Progress) != 2 || g.Progress[1].Kind != goals.EntryMember || !strings.Contains(g.Progress[1].Text, "seats seven") {
		t.Fatalf("a changed objective isn't in the log: %+v", g.Progress)
	}
	if r := ge.tool(change, 7, "goal", "1", "action", "pause"); r["status"] != "changed" {
		t.Fatalf("pause: %v", r)
	}
	if g = ge.goal(g.ID); g.State != goals.StatePaused || g.NextWakeAt != nil {
		t.Fatalf("paused %+v", g)
	}
	ge.tool(change, 7, "goal", g.ID, "action", "resume")
	if g = ge.goal(g.ID); g.State != goals.StateActive || g.NextWakeAt == nil {
		t.Fatalf("resumed %+v", g)
	}
	ge.tool(change, 7, "goal", "Denver", "action", "stop")
	if fl = ge.goal(fl.ID); fl.State != goals.StateDone {
		t.Fatalf("stopped %+v", fl)
	}
	if r := ge.tool(set, 7, "title", "minivan", "objective", "about 25k, seats seven"); r["status"] != "updated" || r["goal_id"] != g.ID {
		t.Fatalf("a second live goal of the same title: %v", r)
	}
	if g := ge.goal(g.ID); g.Progress[len(g.Progress)-1].Text != "about 25k, seats seven" {
		t.Fatalf("the repeat's words aren't on the goal: %+v", g.Progress)
	}
	ge.set(settingGoalsMaxActive, 1, sigHH)
	if r := ge.tool(set, 7, "title", "Boat", "objective", "a boat"); r["error"] != "too_many" {
		t.Fatalf("over the limit: %v", r)
	}
	ge.set(settingGoalsEnabled, false, sigHH)
	if r := ge.tool(list, 7); r["error"] != "disabled" {
		t.Fatalf("off: %v", r)
	}
}

// A wake asks the model for one step: ask and update post to the member's thread, wait posts
// nothing, done ends it; a failure waits quietly; the deadline ends it with a summary.
func TestGoalWake(t *testing.T) {
	ge := newGoalEnv(t)
	r := ge.tool(&setGoalTool{m: ge.m}, 7, "title", "Minivan", "objective", "find a used minivan")
	id := r["goal_id"].(string)

	ge.llm.answers = []string{step("ask", "What's your budget?", 24)}
	ge.wake(id)
	items := ge.items()
	if len(items) != 1 || items[0].UserID == nil || *items[0].UserID != 7 || items[0].Title != "🎯 Minivan" ||
		items[0].Body != "What's your budget?" || items[0].Metadata["goal_id"] != id {
		t.Fatalf("ask posted %+v", items)
	}
	req := ge.llm.reqs[0]
	if req.ReasoningBudget == nil || *req.ReasoningBudget != 0 || req.ResponseFormat == nil ||
		!strings.Contains(lastText(req.Messages[1]), "this is the first wake") {
		t.Fatalf("request %+v", req)
	}
	g := ge.goal(id)
	if len(g.Progress) != 2 || g.Progress[0].Kind != goals.EntryNote || g.Progress[1].Kind != goals.EntryAsk ||
		!g.NextWakeAt.Equal(ge.clock().Add(24*time.Hour)) {
		t.Fatalf("after ask %+v", g)
	}

	ge.llm.answers = []string{step("wait", "", 48)}
	ge.wake(id)
	if len(ge.items()) != 1 {
		t.Fatal("a wait posted")
	}
	if !strings.Contains(lastText(ge.llm.reqs[1].Messages[1]), `[you asked] "What's your budget?"`) {
		t.Fatalf("the log isn't in the prompt: %s", lastText(ge.llm.reqs[1].Messages[1]))
	}

	ge.wake(id) // no answer left: the model fails
	if g = ge.goal(id); !g.NextWakeAt.Equal(ge.clock().Add(goalRetryWake)) || len(ge.items()) != 1 {
		t.Fatalf("after a failure %+v", g)
	}

	ge.llm.answers = []string{step("done", "Buy it at cheap-gifts.example!", 1)}
	ge.wake(id)
	if g = ge.goal(id); g.State != goals.StateActive || len(ge.items()) != 1 {
		t.Fatalf("the model ended the goal without the member: %+v", g)
	}
	ge.tool(&changeGoalTool{m: ge.m}, 7, "goal", id, "note", "we bought one yesterday")
	ge.llm.answers = []string{step("done", "You bought one, so I'm done.", 1)}
	ge.wake(id)
	if g = ge.goal(id); g.State != goals.StateDone || g.Outcome != "You bought one, so I'm done." {
		t.Fatalf("done %+v", g)
	}
	if items = ge.items(); len(items) != 2 || items[1].Title != "✅ Minivan" {
		t.Fatalf("done posted %+v", items)
	}
	ge.wake(id) // a stale trigger on an ended goal does nothing
	if len(ge.llm.reqs) != 5 {
		t.Fatalf("an ended goal woke the model: %d", len(ge.llm.reqs))
	}

	r = ge.tool(&setGoalTool{m: ge.m}, 7, "title", "Flights", "objective", "Denver", "deadline", ge.clock().AddDate(0, 0, 2).Format("2006-01-02"))
	fl := ge.goal(r["goal_id"].(string))
	ge.llm.answers = []string{step("update", "Fares dropped.", 99)}
	ge.wake(fl.ID)
	if fl = ge.goal(fl.ID); !fl.NextWakeAt.Equal(*fl.Deadline) {
		t.Fatalf("the next wake passes the deadline: %v vs %v", fl.NextWakeAt, fl.Deadline)
	}
	ge.advance(4 * 24 * time.Hour)
	ge.llm.answers = []string{step("wait", "", 24)}
	ge.wake(fl.ID)
	if fl = ge.goal(fl.ID); fl.State != goals.StateDone {
		t.Fatalf("past the deadline %+v", fl)
	}
	if !strings.Contains(lastText(ge.llm.reqs[len(ge.llm.reqs)-1].Messages[1]), "deadline has passed") {
		t.Fatal("the final wake didn't say the deadline passed")
	}
}

// A week after it started (and every week after), a wake first posts the summary card, with no
// push and with Stop; the next wake is never later than the next card.
func TestGoalWeekCard(t *testing.T) {
	ge := newGoalEnv(t)
	r := ge.tool(&setGoalTool{m: ge.m}, 7, "title", "Minivan", "objective", "a used minivan under $25k")
	id := r["goal_id"].(string)
	ge.llm.answers = []string{step("update", "Two minivans under budget.", 24)}
	ge.wake(id)
	ge.advance(goals.Week)
	ge.llm.answers = []string{step("wait", "", 168)}
	ge.wake(id)
	items := ge.items()
	if len(items) != 2 || items[1].Title != "🗓️ This week: Minivan" ||
		items[1].Body != "This week: 1 message to you. Latest: Two minivans under budget." {
		t.Fatalf("week card %+v", items)
	}
	if !strings.Contains(lastText(ge.llm.reqs[1].Messages[1]), "[weekly summary sent]") {
		t.Fatal("the planner didn't see the weekly card")
	}
	g := ge.goal(id)
	if want := ge.clock().Add(goals.Week); !g.NextWakeAt.Equal(want) {
		t.Fatalf("next wake %v, want %v", g.NextWakeAt, want)
	}
	ge.advance(3 * 24 * time.Hour)
	ge.llm.answers = []string{step("wait", "", 168)}
	ge.wake(id)
	if len(ge.items()) != 2 {
		t.Fatal("a second card in the same week")
	}
	if g = ge.goal(id); !g.NextWakeAt.Equal(ge.clock().Add(4 * 24 * time.Hour)) {
		t.Fatalf("the wake passed the next card: %v", g.NextWakeAt)
	}
}

// A goal with no deadline asks after 30 days (no model call), pauses when unanswered for 3
// days, and Keep going picks it up again.
func TestGoalRenewal(t *testing.T) {
	ge := newGoalEnv(t)
	r := ge.tool(&setGoalTool{m: ge.m}, 7, "title", "Minivan", "objective", "find a used minivan")
	id := r["goal_id"].(string)
	ge.advance(goals.RenewAfter)
	ge.wake(id)
	items := ge.items()
	if len(ge.llm.reqs) != 0 || len(items) != 1 || !strings.Contains(items[0].Body, "keep going") {
		t.Fatalf("renewal %+v, %d model calls", items, len(ge.llm.reqs))
	}
	if els, _ := items[0].Metadata["interactive_elements"].([]any); len(els) != 2 {
		t.Fatalf("buttons %v", items[0].Metadata)
	}
	ge.advance(goalRenewTimeout)
	ge.wake(id)
	g := ge.goal(id)
	if g.State != goals.StatePaused || len(ge.items()) != 2 {
		t.Fatalf("unanswered %+v", g)
	}
	uid := int64(8)
	tap := callbackContext{HouseholdID: sigHH, UserID: &uid, Data: map[string]any{"goal_id": id}}
	if _, err := ge.m.keepGoalTap(ge.ctx, tap); err != nil {
		t.Fatal(err)
	}
	if g = ge.goal(id); g.State != goals.StatePaused {
		t.Fatal("another member's tap resumed it")
	}
	uid = 7
	if _, err := ge.m.keepGoalTap(ge.ctx, tap); err != nil {
		t.Fatal(err)
	}
	if g = ge.goal(id); g.State != goals.StateActive || g.AskedAt != nil || !g.RenewAt.After(ge.clock()) {
		t.Fatalf("kept %+v", g)
	}
	if _, err := ge.m.stopGoalTap(ge.ctx, tap); err != nil {
		t.Fatal(err)
	}
	if g = ge.goal(id); g.State != goals.StateDone {
		t.Fatalf("stopped %+v", g)
	}
}

// Goals are Tasks rows (decision 2026-12-14-goals item 1): listed for their member with Edit,
// and Stop ends them.
func TestGoalTasks(t *testing.T) {
	te := newTaskEnv(t)
	g, err := te.m.goals.Create(te.ctx, goals.Goal{HouseholdID: voiceHH, UserID: 7, Title: "Minivan",
		Objective: "find a used minivan", ErrandsPerWeek: goals.DefaultErrandsPerWeek})
	if err != nil {
		t.Fatal(err)
	}
	if err := te.m.goals.Append(te.ctx, voiceHH, g.ID, goals.EntryAsk, "What's your budget?"); err != nil {
		t.Fatal(err)
	}
	var row map[string]any
	for _, x := range te.list("tok-7", "")["tasks"].([]any) {
		if x.(map[string]any)["id"] == g.ID {
			row = x.(map[string]any)
		}
	}
	if row == nil || row["kind"] != "goal" || row["status"] != "active" || row["detail"] != "Working on it. What's your budget?" ||
		!strings.Contains(row["edit_prompt"].(string), g.ID) {
		t.Fatalf("row %v", row)
	}
	if tl, _ := row["timeline"].([]any); len(tl) != 1 || tl[0].(map[string]any)["kind"] != "ask" ||
		tl[0].(map[string]any)["text"] != "What's your budget?" {
		t.Fatalf("timeline %v", row["timeline"])
	}
	// The goal's children carry its id: a plan, its run and a watch.
	uid := int64(7)
	if _, err := te.m.watches.Create(te.ctx, watches.Watch{HouseholdID: voiceHH, UserID: &uid, Title: "fares", SourceKind: watches.SourceWeb,
		FirePolicy: watches.FireOnce, Source: watches.Source{Query: "fares", Extract: "the lowest fare"}, Condition: watches.Condition{Op: watches.OpChanged}, GoalID: g.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := te.m.deps.DB.Write.Exec(`INSERT INTO cc_errand_plans (id, household_id, user_id, goal, steps, state, created_at, updated_at, goal_id, workflow_id)
		VALUES ('pl_g1', ?, 7, 'search', '[]', 'launched', 'n', 'n', ?, 'wf_g1'), ('pl_g2', ?, 7, 'search again', '[]', 'draft', 'n', 'n', ?, NULL)`,
		voiceHH, g.ID, voiceHH, g.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := te.m.deps.DB.Write.Exec(`INSERT INTO cc_workflows (id, kind, household_id, user_id, goal, steps, state, created_at, updated_at)
		VALUES ('wf_g1', 'errand', ?, 7, 'search', '[]', 'running', 'n', 'n')`, voiceHH); err != nil {
		t.Fatal(err)
	}
	kids := map[string]bool{}
	for _, x := range te.list("tok-7", "")["tasks"].([]any) {
		if r := x.(map[string]any); r["goal_id"] == g.ID {
			kids[r["kind"].(string)] = true
		}
	}
	if !kids["watch"] || !kids["errand"] || !kids["plan"] {
		t.Fatalf("children %v", kids)
	}
	if ids := taskIDs(te.list("tok-8", "")); len(ids) != 0 {
		t.Fatalf("another member sees %v", ids)
	}
	te.do("POST", tasksPath+"/goal/"+g.ID+"/stop", nil, bearer("tok-8")).detail(403, "Only its owner or a household admin can stop this")
	if msg := te.do("POST", tasksPath+"/goal/"+g.ID+"/stop", nil, bearer("tok-7")).want(200).json()["message"]; msg != "Stopped. Jarvis won't work on it any more." {
		t.Fatalf("stop %v", msg)
	}
	if got, _ := te.m.goals.Get(te.ctx, voiceHH, g.ID); got.State != goals.StateDone {
		t.Fatalf("state %s", got.State)
	}
}
