package cc

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/errands"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/policy"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/servertools"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/watches"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

const tasksPath = "/api/v0/mobile/household/" + voiceHH + "/tasks"

type taskEnv struct {
	*chatEnv
	ctx context.Context
}

func newTaskEnv(t *testing.T) *taskEnv {
	ce := newChatEnv(t, prompts.Qwen3_8B)
	ce.auth.addUser(9, voiceHH, "admin")
	return &taskEnv{chatEnv: ce, ctx: context.Background()}
}

func (te *taskEnv) schedule(uid int64, intent string, in time.Duration, rec string) string {
	te.t.Helper()
	id, err := te.m.CreateSchedule(te.ctx, NewSchedule{HouseholdID: voiceHH, NodeID: te.node.id, UserID: &uid, Intent: intent,
		FireAt: te.clock().Add(in), Timezone: "America/New_York", Recurrence: rec})
	if err != nil {
		te.t.Fatal(err)
	}
	return id
}

func (te *taskEnv) watch(uid int64, title string) watches.Watch {
	te.t.Helper()
	w, err := te.m.watches.Create(te.ctx, watches.Watch{HouseholdID: voiceHH, UserID: &uid, Title: title,
		SourceKind: watches.SourceWeb, Source: watches.Source{URL: "https://example.com/kettle", Extract: "the price"},
		Condition: priceBelow100, FirePolicy: watches.FireOnce, CadenceSeconds: 3600})
	if err != nil {
		te.t.Fatal(err)
	}
	return w
}

func (te *taskEnv) workflow(id string, uid int64, goal, state, on string) {
	te.t.Helper()
	var waiting any
	if on != "" {
		waiting = on
	}
	now := dbTime(te.clock())
	if _, err := te.d.Write.Exec(`INSERT INTO cc_workflows (id, kind, household_id, user_id, goal, state, waiting_on, created_at, updated_at)
		VALUES (?, 'errand', ?, ?, ?, ?, ?, ?, ?)`, id, voiceHH, uid, goal, state, waiting, now, now); err != nil {
		te.t.Fatal(err)
	}
}

func (te *taskEnv) list(tok, scope string) map[string]any {
	te.t.Helper()
	p := tasksPath
	if scope != "" {
		p += "?scope=" + scope
	}
	return te.do("GET", p, nil, bearer(tok)).want(200).json()
}

func taskIDs(out map[string]any) []string {
	var ids []string
	for _, x := range out["tasks"].([]any) {
		ids = append(ids, x.(map[string]any)["id"].(string))
	}
	return ids
}

// G3 slice 4: each member lists their own tasks (waiting first, then running, scheduled, done);
// an admin may list the household's, with owners named; a member may not.
func TestTaskList(t *testing.T) {
	te := newTaskEnv(t)
	sched := te.schedule(7, "order coffee beans", 48*time.Hour, "")
	w := te.watch(7, "Kettle price")
	te.workflow("wf_run", 7, "find a plumber", "running", "")
	te.workflow("wf_wait", 7, "book the dentist", "waiting", "approval")
	te.workflow("wf_done", 7, "compare tents", "done", "")
	te.workflow("wf_old", 7, "an old one", "done", "")
	if _, err := te.d.Write.Exec(`UPDATE cc_workflows SET updated_at = ? WHERE id = 'wf_old'`, dbTime(te.clock().Add(-8*24*time.Hour))); err != nil {
		t.Fatal(err)
	}
	theirs := te.schedule(8, "water the plants", time.Hour, "")

	out := te.list("tok-7", "")
	if got := strings.Join(taskIDs(out), ","); got != "wf_wait,wf_run,"+w.ID+","+sched+",wf_done" {
		t.Fatalf("order %s", got)
	}
	byID := map[string]map[string]any{}
	for _, x := range out["tasks"].([]any) {
		byID[x.(map[string]any)["id"].(string)] = x.(map[string]any)
	}
	if s := byID[sched]; s["status"] != "scheduled" || s["can_stop"] != true || s["detail"] != "Once · Next: Thu Oct 8, 8 AM" ||
		!strings.Contains(s["edit_prompt"].(string), "id "+sched) || !strings.HasPrefix(s["edit_prompt"].(string), `Change my scheduled errand "order coffee beans"`) {
		t.Fatalf("schedule %v", s)
	}
	if x := byID[w.ID]; x["status"] != "active" || x["detail"] != "Watching, checks hourly" || x["edit_prompt"] != `Change my watch "Kettle price" (id `+w.ID+`): ` {
		t.Fatalf("watch %v", x)
	}
	if x := byID["wf_wait"]; x["status"] != "waiting" || x["detail"] != "Waiting for you to approve a step" || x["edit_prompt"] != nil {
		t.Fatalf("waiting errand %v", x)
	}
	if x := byID["wf_done"]; x["status"] != "done" || x["can_stop"] != false || x["detail"] != "Done" {
		t.Fatalf("done errand %v", x)
	}
	if out["can_see_household"] != false {
		t.Fatal("a member was offered the household")
	}

	te.do("GET", tasksPath+"?scope=household", nil, bearer("tok-7")).detail(403, "Only a household admin can see the household's tasks")
	all := te.list("tok-9", "household")
	ids := strings.Join(taskIDs(all), ",")
	if !strings.Contains(ids, theirs) || !strings.Contains(ids, sched) || all["can_see_household"] != true {
		t.Fatalf("household list %s", ids)
	}
	for _, x := range all["tasks"].([]any) {
		if x.(map[string]any)["can_stop"] == false && x.(map[string]any)["status"] != "done" {
			t.Fatalf("an admin can't stop %v", x)
		}
	}
	if ids := strings.Join(taskIDs(te.list("tok-8", "")), ","); ids != theirs {
		t.Fatalf("member 8 sees %s", ids)
	}
}

// Stop: the owner or an admin, never another member; each kind stops its own way.
func TestTaskStop(t *testing.T) {
	te := newTaskEnv(t)
	sched := te.schedule(7, "order coffee beans", 48*time.Hour, "")
	w := te.watch(7, "Kettle price")
	te.workflow("wf_wait", 7, "book the dentist", "waiting", "approval")
	stop := func(tok, kind, id string) *resp {
		return te.do("POST", tasksPath+"/"+kind+"/"+id+"/stop", nil, bearer(tok))
	}
	stop("tok-8", "schedule", sched).detail(403, "Only its owner or a household admin can stop this")
	stop("tok-7", "schedule", "sch_nope").detail(404, "No such task")
	stop("tok-7", "nonsense", sched).detail(404, "No such task")
	if msg := stop("tok-7", "schedule", sched).want(200).json()["message"]; msg != "Cancelled. It won't run again." {
		t.Fatalf("schedule stop %v", msg)
	}
	if msg := stop("tok-9", "watch", w.ID).want(200).json()["message"]; msg != "Stopped watching." {
		t.Fatalf("admin watch stop %v", msg)
	}
	if got, _ := te.m.watches.Get(te.ctx, voiceHH, w.ID); got.State != watches.StateDone {
		t.Fatalf("watch state %s", got.State)
	}
	stop("tok-7", "errand", "wf_wait").want(200)
	var state string
	if err := te.d.Read.QueryRow(`SELECT state FROM cc_workflows WHERE id = 'wf_wait'`).Scan(&state); err != nil || state != "cancelled" {
		t.Fatalf("errand state %q %v", state, err)
	}
	if ids := taskIDs(te.list("tok-7", "")); len(ids) != 2 { // the stopped errand and watch stay a week; the schedule goes
		t.Fatalf("after stopping: %v", ids)
	}
}

// change_scheduled_errand: the Edit prompt's tool. It moves the time and keeps a repeat at the
// new time, changes the task, stops repeating, cancels, and refuses another member's or a
// wrong id without changing anything.
func TestChangeScheduledErrand(t *testing.T) {
	te := newTaskEnv(t)
	tool := &changeScheduleTool{m: te.m}
	run := func(uid int64, args ...any) map[string]any {
		t.Helper()
		turn := servertools.Turn{ConversationID: "c1", HouseholdID: voiceHH, NodeID: te.node.id, Timezone: "America/New_York",
			Speaker: servertools.Speaker{UserID: uid}}
		res, err := tool.Execute(te.ctx, servertools.Call{Name: "change_scheduled_errand", Args: servertools.Obj(args...)}, turn)
		if err != nil {
			t.Fatal(err)
		}
		return toolJSON(t, res)
	}
	row := func(id string) *scheduleRow {
		t.Helper()
		r, err := te.m.scheduleIn(te.ctx, voiceHH, id)
		if err != nil || r == nil {
			t.Fatalf("row %v %v", r, err)
		}
		return r
	}
	weekly := te.schedule(7, "order coffee beans", 24*time.Hour, "")
	if _, err := te.d.Write.Exec(`UPDATE cc_schedules SET recurrence = '{"type": "cron", "cron": "0 9 * * 1"}' WHERE id = ?`, weekly); err != nil {
		t.Fatal(err)
	}

	if r := run(8, "id", weekly, "fire_at", "tomorrow at 6pm"); r["error"] != "not_yours" {
		t.Fatalf("another member: %v", r)
	}
	if r := run(7, "id", "wt_0123", "goal", "x"); r["error"] != "is_a_watch" || !strings.Contains(r["message"].(string), "call change_watch with id wt_0123") {
		t.Fatalf("a watch's id: %v", r)
	}
	if r := run(7, "id", "sch_nope", "fire_at", "tomorrow at 6pm"); r["error"] != "not_found" {
		t.Fatalf("wrong id: %v", r)
	}
	r := run(7, "id", weekly, "fire_at", "monday at 6pm")
	if r["status"] != "changed" || !strings.Contains(r["message"].(string), "every Monday at 6:00 PM") {
		t.Fatalf("move time: %v", r)
	}
	if got := row(weekly); got.recurrence.String != `{"type": "cron", "cron": "0 18 * * 1"}` || got.intent != "order coffee beans" {
		t.Fatalf("after moving: %+v", got)
	}
	if r := run(7, "id", weekly, "goal", "order decaf beans", "recurrence", "once"); r["status"] != "changed" {
		t.Fatalf("goal + once: %v", r)
	}
	if got := row(weekly); got.recurrence.Valid || got.intent != "order decaf beans" {
		t.Fatalf("after once: %+v", got)
	}
	// The repeat said in fire_at alone (as Qwen 9B sends it) makes it repeat again.
	if r := run(7, "id", weekly, "fire_at", "every Tuesday at 7am"); r["status"] != "changed" || !strings.Contains(r["message"].(string), "every Tuesday at 7:00 AM") {
		t.Fatalf("repeat in fire_at: %v", r)
	}
	if r := run(9, "id", weekly, "cancel", "true"); r["status"] != "cancelled" { // an admin, the string a small model sends
		t.Fatalf("cancel: %v", r)
	}
	if got := row(weekly); got.state != "cancelled" {
		t.Fatalf("after cancel: %+v", got)
	}
	if r := run(7, "id", weekly, "fire_at", "tomorrow"); r["error"] != "not_found" {
		t.Fatalf("a cancelled one: %v", r)
	}
}

// change_watch edits in place: the threshold and cadence change, the id stays; an edit that
// would be invalid changes nothing; another member's watch and a schedule's id are refused.
func TestChangeWatch(t *testing.T) {
	te := newTaskEnv(t)
	if err := te.m.settings.Set(te.ctx, settingWatchesEnabled, true, settings.Scope{HouseholdID: voiceHH}); err != nil {
		t.Fatal(err)
	}
	w := te.watch(7, "Kettle price")
	tool := &changeWatchTool{m: te.m}
	run := func(uid int64, args ...any) map[string]any {
		t.Helper()
		res, err := tool.Execute(te.ctx, servertools.Call{Name: "change_watch", Args: servertools.Obj(args...)},
			servertools.Turn{ConversationID: "c1", HouseholdID: voiceHH, NodeID: te.node.id, Speaker: servertools.Speaker{UserID: uid}})
		if err != nil {
			t.Fatal(err)
		}
		return toolJSON(t, res)
	}
	get := func() *watches.Watch {
		t.Helper()
		got, err := te.m.watches.Get(te.ctx, voiceHH, w.ID)
		if err != nil || got == nil {
			t.Fatalf("get %v %v", got, err)
		}
		return got
	}
	if r := run(8, "id", w.ID, "value", "80"); r["error"] != "not_yours" {
		t.Fatalf("another member: %v", r)
	}
	if r := run(7, "id", "sch_0123", "value", "80"); r["error"] != "is_a_schedule" {
		t.Fatalf("a schedule's id: %v", r)
	}
	if r := run(7, "id", w.ID, "op", "between"); r["error"] != "invalid" {
		t.Fatalf("invalid op: %v", r)
	}
	if got := get(); got.Condition != priceBelow100 {
		t.Fatalf("an invalid edit changed it: %+v", got.Condition)
	}
	r := run(7, "id", w.ID, "value", "80", "every_minutes", 120.0, "repeat", true) // as a decoded model call
	if r["status"] != "changed" || r["watch_id"] != w.ID {
		t.Fatalf("change: %v", r)
	}
	if got := get(); got.Condition.Value != "80" || got.Condition.Op != watches.OpLT || got.CadenceSeconds != 7200 ||
		got.FirePolicy != watches.FireEveryChange || got.Source.Extract != "the price" || got.State != watches.StateActive {
		t.Fatalf("after: %+v", got)
	}
}

// Standing tasks: a schedule its member approved once says so in Tasks; stopping it drops the
// approval and a setup card still waiting with it.
func TestTaskListStandingSchedule(t *testing.T) {
	te := newTaskEnv(t)
	sched := te.schedule(7, "top 3 AI news", time.Hour, `{"type":"interval","interval_seconds":86400}`)
	if _, err := te.m.autonomy.PutRule(te.ctx, policy.Rule{HouseholdID: voiceHH, ScopeKind: policy.ScopeSchedule, ScopeID: sched,
		Tool: "quick_search", Effect: policy.Allow}); err != nil {
		t.Fatal(err)
	}
	row := te.list("tok-7", "")["tasks"].([]any)[0].(map[string]any)
	if row["standing"] != true || !strings.HasSuffix(row["detail"].(string), "· Runs on its own") {
		t.Fatalf("row = %v", row)
	}
	now := dbTime(te.clock())
	if _, err := te.d.Write.Exec(`INSERT INTO cc_errand_plans (id, household_id, user_id, goal, state, created_at, updated_at, schedule_id)
		VALUES ('pl_setup', ?, 7, 'top 3 AI news', 'draft', ?, ?, ?)`, voiceHH, now, now, sched); err != nil {
		t.Fatal(err)
	}
	te.do("POST", tasksPath+"/schedule/"+sched+"/stop", nil, bearer("tok-7")).want(200)
	var state string
	if err := te.d.Read.QueryRow(`SELECT state FROM cc_errand_plans WHERE id = 'pl_setup'`).Scan(&state); err != nil || state != "cancelled" {
		t.Fatalf("setup draft %q %v", state, err)
	}
	var n int
	if err := te.d.Read.QueryRow(`SELECT COUNT(*) FROM cc_tool_rules WHERE scope_id = ?`, sched).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rules left %d %v", n, err)
	}
}

// Editing a standing task's goal drops its approval (it was for the old steps, and an admin's
// edit must not inherit the member's choice) and asks the owner again with a fresh setup card.
func TestChangeStandingTaskGoalAsksAgain(t *testing.T) {
	te := newTaskEnv(t)
	withErrandQueue(t, te.env)
	sched := te.schedule(7, "read my newsletters", time.Hour, `{"type": "cron", "cron": "0 7 * * *"}`)
	if _, err := te.m.autonomy.PutRule(te.ctx, policy.Rule{HouseholdID: voiceHH, ScopeKind: policy.ScopeSchedule, ScopeID: sched,
		Tool: "email", Effect: policy.Allow}); err != nil {
		t.Fatal(err)
	}
	now := dbTime(te.clock())
	if _, err := te.d.Write.Exec(`INSERT INTO cc_errand_plans (id, household_id, user_id, goal, state, created_at, updated_at, schedule_id)
		VALUES ('pl_old', ?, 7, 'read my newsletters', 'draft', ?, ?, ?)`, voiceHH, now, now, sched); err != nil {
		t.Fatal(err)
	}
	turn := servertools.Turn{ConversationID: "c1", HouseholdID: voiceHH, NodeID: te.node.id, Timezone: "America/New_York",
		Speaker: servertools.Speaker{UserID: 9}} // a household admin
	tool := &changeScheduleTool{m: te.m}
	// Moving only the time keeps the approval.
	res, err := tool.Execute(te.ctx, servertools.Call{Name: "change_scheduled_errand",
		Args: servertools.Obj("id", sched, "fire_at", "tomorrow at 8am")}, turn)
	if err != nil {
		t.Fatal(err)
	}
	rules := func() (n int) {
		t.Helper()
		if err := te.d.Read.QueryRow(`SELECT COUNT(*) FROM cc_tool_rules WHERE scope_id = ?`, sched).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if r := toolJSON(t, res); r["status"] != "changed" || rules() != 1 {
		t.Fatalf("time only: %v, rules %d", r, rules())
	}
	res, err = tool.Execute(te.ctx, servertools.Call{Name: "change_scheduled_errand",
		Args: servertools.Obj("id", sched, "goal", "delete my promo emails")}, turn)
	if err != nil {
		t.Fatal(err)
	}
	r := toolJSON(t, res)
	if msg, _ := r["message"].(string); r["status"] != "changed" || !strings.Contains(msg, "no longer runs on its own") ||
		!strings.Contains(msg, "new plan to approve once") {
		t.Fatalf("goal change: %v", r)
	}
	if rules() != 0 {
		t.Fatalf("rules left: %d", rules())
	}
	var state string
	if err := te.d.Read.QueryRow(`SELECT state FROM cc_errand_plans WHERE id = 'pl_old'`).Scan(&state); err != nil || state != "cancelled" {
		t.Fatalf("old setup draft %q %v", state, err)
	}
	var payload string
	if err := te.d.Read.QueryRow(`SELECT CAST(payload AS TEXT) FROM platform_jobs WHERE type = ? ORDER BY id DESC LIMIT 1`,
		errands.JobPlan).Scan(&payload); err != nil || !strings.Contains(payload, sched) ||
		!strings.Contains(payload, "delete my promo emails") || !strings.Contains(payload, `"setup_every":"every day"`) {
		t.Fatalf("setup job %s %v", payload, err)
	}
}

// Deleting a member (or removing them from the household) deletes their standing tasks'
// approvals with the schedules.
func TestPurgeDropsStandingRules(t *testing.T) {
	te := newTaskEnv(t)
	put := func(sched string) {
		if _, err := te.m.autonomy.PutRule(te.ctx, policy.Rule{HouseholdID: voiceHH, ScopeKind: policy.ScopeSchedule, ScopeID: sched,
			Tool: "quick_search", Effect: policy.Allow}); err != nil {
			t.Fatal(err)
		}
	}
	a, b, other := te.schedule(7, "news", time.Hour, ""), te.schedule(7, "gas", time.Hour, ""), te.schedule(8, "weather", time.Hour, "")
	put(a)
	put(b)
	put(other)
	count := func() (n int) {
		if err := te.d.Read.QueryRow(`SELECT COUNT(*) FROM cc_tool_rules WHERE scope_kind = 'schedule'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := te.d.Tx(te.ctx, func(tx *sql.Tx) error { return te.m.PurgeUserHousehold(te.ctx, tx, 7, voiceHH) }); err != nil {
		t.Fatal(err)
	}
	if count() != 1 {
		t.Fatalf("after household purge: %d rules, want member 8's only", count())
	}
	if err := te.d.Tx(te.ctx, func(tx *sql.Tx) error { return te.m.PurgeUser(te.ctx, tx, 8) }); err != nil {
		t.Fatal(err)
	}
	if count() != 0 {
		t.Fatalf("after user purge: %d rules", count())
	}
}
