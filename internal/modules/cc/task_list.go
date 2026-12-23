package cc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/errands"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/goals"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/parse"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/servertools"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/watches"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// Tasks (docs/autonomy/ALWAYS-ON.md G3, slice 4; decision 2026-12-13-one-thread item 7): one
// list over what Jarvis is doing or will do for a member. Errands (running, waiting on them,
// recently finished), drafts waiting for approval, scheduled errands, watches and goals. Each member
// sees their own; a household admin can switch to the whole household's. Stop reuses each
// kind's own stop (the cards' buttons); Edit is a chat turn, pre-filled with edit_prompt, that
// Jarvis answers with its tools (change_scheduled_errand, change_watch, change_goal).

const (
	taskErrand   = "errand"
	taskPlan     = "plan"
	taskSchedule = "schedule"
	taskWatch    = "watch"
	taskGoal     = "goal"

	taskStatusActive    = "active"
	taskStatusWaiting   = "waiting"
	taskStatusScheduled = "scheduled"
	taskStatusPaused    = "paused"
	taskStatusDone      = "done"

	taskDoneFor = 7 * 24 * time.Hour // finished errands and watches stay listed this long
	taskMax     = 200
)

type taskView struct {
	ID         string  `json:"id"`
	Kind       string  `json:"kind"`
	Title      string  `json:"title"`
	Status     string  `json:"status"`
	Detail     string  `json:"detail"`
	NextAt     *string `json:"next_at"`
	UpdatedAt  string  `json:"updated_at"`
	UserID     *int64  `json:"user_id"`
	Owner      string  `json:"owner"`
	CanStop    bool    `json:"can_stop"`
	EditPrompt string  `json:"edit_prompt,omitempty"`
	// GoalID: the goal that started this errand, plan or watch (G4 slice 3: Tasks shows it
	// under its goal).
	GoalID string `json:"goal_id,omitempty"`
	// Timeline: a goal's log, newest first (at most taskTimelineMax entries).
	Timeline []timelineEntry `json:"timeline,omitempty"`
	// Live: an errand open in Jarvis's own browser (its live view); WatchedBy, the household
	// admins watching it (G5 decision 3: the member sees who).
	Live      bool     `json:"live,omitempty"`
	WatchedBy []string `json:"watched_by,omitempty"`
	// HandOff: what the errand waits on its member to do in its live view ("example.com wants you
	// to sign in").
	HandOff string `json:"hand_off,omitempty"`
	// Standing: a scheduled errand its member approved once, so it runs on its own (standing
	// tasks, decision 2026-12-23).
	Standing bool `json:"standing,omitempty"`
}

type timelineEntry struct {
	At   string `json:"at"`
	Kind string `json:"kind"`
	Text string `json:"text"`
}

const taskTimelineMax = 50

func (m *Module) registerTasks(mux *http.ServeMux) {
	const base = "/api/v0/mobile/household/{household_id}/tasks"
	mux.HandleFunc("GET "+base, m.user(m.handleListMemberTasks))
	mux.HandleFunc("POST "+base+"/{kind}/{task_id}/stop", m.user(m.handleStopTask))
}

// canManageTask: the task is the caller's, or the caller is a household admin (household
// tasks, user_id NULL, are admins' only).
func (m *Module) canManageTask(ctx context.Context, uid int64, hh string, owner *int64) bool {
	if owner != nil && *owner == uid {
		return true
	}
	return m.requireRole(ctx, uid, hh, authn.RoleAdmin) == nil
}

func optInt(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	v := n.Int64
	return &v
}

func optStr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// GET …/tasks?scope=mine|household
func (m *Module) handleListMemberTasks(w http.ResponseWriter, r *http.Request, u authn.User) {
	ctx, hh := r.Context(), r.PathValue("household_id")
	if err := m.requireRole(ctx, u.ID, hh, authn.RoleMember); err != nil {
		m.writeErr(w, err)
		return
	}
	admin := m.requireRole(ctx, u.ID, hh, authn.RoleAdmin) == nil
	var only *int64
	switch r.URL.Query().Get("scope") {
	case "", "mine":
		only = &u.ID
	case "household":
		if !admin {
			detail(w, http.StatusForbidden, "Only a household admin can see the household's tasks")
			return
		}
	default:
		detail(w, http.StatusBadRequest, "scope: mine or household")
		return
	}
	tasks, err := m.listTasks(ctx, hh, only)
	if err != nil {
		m.internalError(w, err)
		return
	}
	for i := range tasks {
		tasks[i].CanStop = tasks[i].Status != taskStatusDone && (admin || (tasks[i].UserID != nil && *tasks[i].UserID == u.ID))
	}
	if only == nil {
		m.nameTaskOwners(ctx, tasks)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"tasks": tasks, "can_see_household": admin})
}

func (m *Module) nameTaskOwners(ctx context.Context, tasks []taskView) {
	if m.Names == nil {
		return
	}
	var ids []int64
	for _, t := range tasks {
		if t.UserID != nil {
			ids = append(ids, *t.UserID)
		}
	}
	names, err := m.Names.UserNames(ctx, ids)
	if err != nil {
		return
	}
	for i := range tasks {
		if tasks[i].UserID == nil {
			tasks[i].Owner = "Household"
		} else {
			tasks[i].Owner = names[*tasks[i].UserID]
		}
	}
}

// listTasks is the household's tasks (one member's when only is set): live ones first, by when
// they next act, then finished ones, newest first.
func (m *Module) listTasks(ctx context.Context, hh string, only *int64) ([]taskView, error) {
	var out []taskView
	for _, f := range []func(context.Context, string, *int64) ([]taskView, error){
		m.errandTasks, m.planTasks, m.scheduleTasks, m.watchTasks, m.goalTasks,
	} {
		ts, err := f(ctx, hh, only)
		if err != nil {
			return nil, err
		}
		out = append(out, ts...)
	}
	rank := map[string]int{taskStatusWaiting: 0, taskStatusActive: 1, taskStatusScheduled: 2, taskStatusPaused: 3, taskStatusDone: 4}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if rank[a.Status] != rank[b.Status] {
			return rank[a.Status] < rank[b.Status]
		}
		if a.Status == taskStatusDone {
			return a.UpdatedAt > b.UpdatedAt
		}
		if a.NextAt != nil && b.NextAt != nil && *a.NextAt != *b.NextAt {
			return *a.NextAt < *b.NextAt
		}
		return a.UpdatedAt > b.UpdatedAt
	})
	if len(out) > taskMax {
		out = out[:taskMax]
	}
	if out == nil {
		out = []taskView{}
	}
	return out, nil
}

func ownerClause(only *int64, args []any) (string, []any) {
	if only == nil {
		return "", args
	}
	return " AND user_id = ?", append(args, *only)
}

var errandDoneWords = map[string]string{"done": "Done", "partial": "Partly done", "failed": "Failed", "timeout": "Timed out", "cancelled": "Stopped"}

func (m *Module) errandTasks(ctx context.Context, hh string, only *int64) ([]taskView, error) {
	where, args := ownerClause(only, []any{hh, dbTime(m.now().Add(-taskDoneFor))})
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT id, user_id, goal, COALESCE(title, ''), state,
		COALESCE(waiting_on, ''), COALESCE(wake_at, ''), COALESCE(error, ''), updated_at,
		COALESCE((SELECT goal_id FROM cc_errand_plans p WHERE p.workflow_id = cc_workflows.id), '') FROM cc_workflows
		WHERE household_id = ? AND (state IN ('running', 'waiting') OR updated_at > ?)`+where+`
		ORDER BY updated_at DESC LIMIT 200`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []taskView
	for rows.Next() {
		var (
			t                                     taskView
			uid                                   sql.NullInt64
			goal, title, state, on, wake, errText string
		)
		if err := rows.Scan(&t.ID, &uid, &goal, &title, &state, &on, &wake, &errText, &t.UpdatedAt, &t.GoalID); err != nil {
			return nil, err
		}
		t.Kind, t.UserID, t.Title = taskErrand, optInt(uid), firstNonEmptyStr(title, goal)
		switch state {
		case "running":
			t.Status, t.Detail = taskStatusActive, "Running"
			t.Live, t.WatchedBy, _ = m.liveErrand(ctx, t.ID)
		case "waiting":
			t.Status = taskStatusWaiting
			var handOff string
			t.Live, t.WatchedBy, handOff = m.liveErrand(ctx, t.ID)
			switch on {
			case "approval":
				t.Detail, t.HandOff = "Waiting for you to approve a step", handOff
				if handOff != "" {
					t.Detail = "Paused: " + handOff + ". Take it over in its live view"
				}
			case "phone_call":
				t.Detail = "Waiting on a phone call"
			case "timer":
				t.Detail, t.NextAt = "Waiting until its next step", optStr(wake)
			default:
				t.Detail = "Waiting"
			}
		default:
			t.Status, t.Detail = taskStatusDone, errandDoneWords[state]
			if errText != "" && (state == "failed" || state == "timeout") {
				t.Detail += ": " + truncateRunes(errText, 160)
			}
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (m *Module) planTasks(ctx context.Context, hh string, only *int64) ([]taskView, error) {
	where, args := ownerClause(only, []any{hh, dbTime(m.now())})
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT id, user_id, goal, COALESCE(summary, ''), updated_at, COALESCE(goal_id, '') FROM cc_errand_plans
		WHERE household_id = ? AND state = 'draft' AND (expires_at IS NULL OR expires_at > ?)`+where+`
		ORDER BY updated_at DESC LIMIT 100`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []taskView
	for rows.Next() {
		var (
			t             taskView
			uid           sql.NullInt64
			goal, summary string
		)
		if err := rows.Scan(&t.ID, &uid, &goal, &summary, &t.UpdatedAt, &t.GoalID); err != nil {
			return nil, err
		}
		t.Kind, t.UserID, t.Title = taskPlan, optInt(uid), firstNonEmptyStr(summary, goal)
		t.Status, t.Detail = taskStatusWaiting, "A plan waiting for you to approve"
		out = append(out, t)
	}
	return out, rows.Err()
}

func (m *Module) scheduleTasks(ctx context.Context, hh string, only *int64) ([]taskView, error) {
	where, args := ownerClause(only, []any{hh})
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT `+scheduleCols+`, updated_at, EXISTS (SELECT 1 FROM cc_tool_rules r
		WHERE r.household_id = cc_schedules.household_id AND r.scope_kind = 'schedule' AND r.scope_id = cc_schedules.id
		AND r.effect = 'allow') FROM cc_schedules
		WHERE household_id = ? AND state = 'active'`+where+` ORDER BY next_fire_at LIMIT 100`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []taskView
	for rows.Next() {
		var (
			r        scheduleRow
			updated  string
			standing bool
		)
		if err := rows.Scan(&r.id, &r.householdID, &r.userID, &r.nodeID, &r.intent, &r.timezone, &r.nextFireAt,
			&r.recurrence, &r.state, &r.lastFiredAt, &updated, &standing); err != nil {
			return nil, err
		}
		var rec any
		if r.recurrence.Valid {
			rec = r.recurrence.String
		}
		when := localWhen(naiveTS(r.nextFireAt), r.timezone)
		detail := "Next: " + fmt.Sprint(when)
		if c := describeRecurrence(rec); c != "" {
			detail = strings.ToUpper(c[:1]) + c[1:] + " · " + detail // "Every Monday…", "Once · …": a row's detail starts a sentence
		}
		if standing {
			detail += " · Runs on its own"
		}
		out = append(out, taskView{ID: r.id, Kind: taskSchedule, Title: r.intent, Status: taskStatusScheduled, Detail: detail,
			NextAt: optStr(r.nextFireAt), UpdatedAt: updated, UserID: optInt(r.userID), Standing: standing,
			EditPrompt: fmt.Sprintf("Change my scheduled errand %q (%s, id %s): ", r.intent, strings.ToLower(detail[:1])+detail[1:], r.id)})
	}
	return out, rows.Err()
}

func (m *Module) watchTasks(ctx context.Context, hh string, only *int64) ([]taskView, error) {
	if m.watches == nil {
		return nil, nil
	}
	ws, err := m.watches.List(ctx, hh, only)
	if err != nil {
		return nil, err
	}
	cut := m.now().Add(-taskDoneFor)
	var out []taskView
	for _, w := range ws {
		t := taskView{ID: w.ID, Kind: taskWatch, Title: w.Title, UpdatedAt: dbTime(w.UpdatedAt), UserID: w.UserID, GoalID: w.GoalID}
		switch w.State {
		case watches.StateActive:
			t.Status, t.Detail = taskStatusActive, "Watching"
		case watches.StatePaused:
			t.Status, t.Detail = taskStatusPaused, "Paused"
		default:
			if w.UpdatedAt.Before(cut) {
				continue
			}
			t.Status, t.Detail = taskStatusDone, "Stopped watching"
		}
		if w.CadenceSeconds > 0 && t.Status != taskStatusDone {
			t.Detail += ", " + cadenceWords(w.CadenceSeconds)
		}
		if w.LastError != "" && t.Status != taskStatusDone {
			t.Detail += ". Last check failed: " + truncateRunes(w.LastError, 120)
		}
		if t.Status != taskStatusDone {
			t.EditPrompt = fmt.Sprintf("Change my watch %q (id %s): ", w.Title, w.ID)
		}
		out = append(out, t)
	}
	return out, nil
}

// goalTasks is the household's goals (ALWAYS-ON.md G4): live ones with their deadline and
// latest news, finished ones for a week.
func (m *Module) goalTasks(ctx context.Context, hh string, only *int64) ([]taskView, error) {
	if m.goals == nil {
		return nil, nil
	}
	gs, err := m.goals.List(ctx, hh, only)
	if err != nil {
		return nil, err
	}
	cut := m.now().Add(-taskDoneFor)
	loc := m.householdLocation(ctx, hh)
	var out []taskView
	for _, g := range gs {
		uid := g.UserID
		t := taskView{ID: g.ID, Kind: taskGoal, Title: g.Title, UpdatedAt: dbTime(g.UpdatedAt), UserID: &uid}
		var parts []string
		switch g.State {
		case goals.StateActive:
			t.Status = taskStatusActive
			if g.NextWakeAt != nil {
				s := dbTime(*g.NextWakeAt)
				t.NextAt = &s
			}
			parts = append(parts, "Working on it")
		case goals.StatePaused:
			t.Status = taskStatusPaused
			parts = append(parts, "Paused")
		default:
			if g.UpdatedAt.Before(cut) {
				continue
			}
			t.Status = taskStatusDone
			parts = append(parts, "Ended")
		}
		if g.Deadline != nil && t.Status != taskStatusDone {
			parts = append(parts, "until "+g.Deadline.In(loc).Format("Jan 2"))
		}
		detail := strings.Join(parts, ", ")
		if n := len(g.Progress); n > 0 {
			detail += ". " + truncateRunes(g.Progress[n-1].Text, 160)
		}
		t.Detail = detail
		if t.Status != taskStatusDone {
			t.EditPrompt = fmt.Sprintf("Change my goal %q (id %s): ", g.Title, g.ID)
		}
		for i := len(g.Progress) - 1; i >= 0 && len(t.Timeline) < taskTimelineMax; i-- {
			e := g.Progress[i]
			if e.Text != "" {
				t.Timeline = append(t.Timeline, timelineEntry{At: dbTime(e.At), Kind: e.Kind, Text: e.Text})
			}
		}
		out = append(out, t)
	}
	return out, nil
}

func cadenceWords(sec int) string {
	switch {
	case sec%86400 == 0:
		if sec == 86400 {
			return "checks daily"
		}
		return fmt.Sprintf("checks every %d days", sec/86400)
	case sec%3600 == 0:
		if sec == 3600 {
			return "checks hourly"
		}
		return fmt.Sprintf("checks every %d hours", sec/3600)
	}
	return fmt.Sprintf("checks every %d minutes", (sec+59)/60)
}

// POST …/tasks/{kind}/{task_id}/stop: the kind's own stop, by its owner or a household admin.
func (m *Module) handleStopTask(w http.ResponseWriter, r *http.Request, u authn.User) {
	ctx, hh, kind, id := r.Context(), r.PathValue("household_id"), r.PathValue("kind"), r.PathValue("task_id")
	if err := m.requireRole(ctx, u.ID, hh, authn.RoleMember); err != nil {
		m.writeErr(w, err)
		return
	}
	owner, found, err := m.taskOwner(ctx, hh, kind, id)
	if err != nil {
		m.internalError(w, err)
		return
	}
	if !found {
		detail(w, http.StatusNotFound, "No such task")
		return
	}
	if !m.canManageTask(ctx, u.ID, hh, owner) {
		detail(w, http.StatusForbidden, "Only its owner or a household admin can stop this")
		return
	}
	msg, err := m.stopTask(ctx, hh, kind, id, u.ID)
	if err != nil {
		var refused taskRefusal
		if errors.As(err, &refused) {
			detail(w, http.StatusConflict, string(refused))
			return
		}
		m.internalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"message": msg})
}

type taskRefusal string

func (e taskRefusal) Error() string { return string(e) }

func (m *Module) taskOwner(ctx context.Context, hh, kind, id string) (*int64, bool, error) {
	table := map[string]string{taskErrand: "cc_workflows", taskPlan: "cc_errand_plans", taskSchedule: "cc_schedules", taskWatch: "cc_watches", taskGoal: "cc_goals"}[kind]
	if table == "" {
		return nil, false, nil
	}
	var uid sql.NullInt64
	err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT user_id FROM `+table+` WHERE id = ? AND household_id = ?`, id, hh).Scan(&uid)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return optInt(uid), err == nil, err
}

func (m *Module) stopTask(ctx context.Context, hh, kind, id string, uid int64) (string, error) {
	switch kind {
	case taskErrand, taskPlan:
		name, key := errands.CallbackStop, "workflow_id"
		if kind == taskPlan {
			name, key = errands.CallbackDiscard, "plan_id"
		}
		f, ok := m.serverCallbacks()[callbackKey(errands.CallbackCommand, name)]
		if !ok {
			return "", taskRefusal("Errands are unavailable right now.")
		}
		res, err := f(ctx, callbackContext{HouseholdID: hh, UserID: &uid, Data: map[string]any{key: id}, NavigationType: "stack"})
		if err != nil {
			return "", err
		}
		if !res.Success {
			return "", taskRefusal(firstNonEmptyStr(res.Error, "Couldn't stop it."))
		}
		if in, _ := res.ContextData["inbox"].(map[string]any); in != nil {
			if s, _ := in["summary"].(string); s != "" {
				return s, nil
			}
		}
		return "Stopped.", nil
	case taskSchedule:
		ok, err := m.cancelSchedule(ctx, id, hh)
		if err != nil || !ok {
			return "Already stopped.", err
		}
		return "Cancelled. It won't run again.", nil
	case taskWatch:
		if _, err := m.watches.SetState(ctx, hh, id, watches.StateDone); err != nil {
			return "", err
		}
		m.disarmWatch(ctx, id)
		return "Stopped watching.", nil
	case taskGoal:
		g, err := m.goals.Get(ctx, hh, id)
		if err != nil || g == nil || g.State == goals.StateDone {
			return "Already stopped.", err
		}
		if err := m.stopGoal(ctx, *g); err != nil {
			return "", err
		}
		return "Stopped. Jarvis won't work on it any more.", nil
	}
	return "", taskRefusal("Unknown task kind")
}

// --- change_scheduled_errand: Edit's tool for a scheduled errand ---

// changeScheduleTool changes or cancels one scheduled errand, named by its exact id. Only the
// Tasks page's Edit prompt carries ids (list_scheduled_errands speaks a count), so a misheard
// voice request can't reach one: cancelling a schedule otherwise stays a tap.
type changeScheduleTool struct{ m *Module }

func (*changeScheduleTool) Name() string { return "change_scheduled_errand" }

func (*changeScheduleTool) Definition() *pyjson.Object {
	return watchToolDefinition("change_scheduled_errand",
		"Change or cancel one of the user's scheduled errands, named by its id (sch_…) as given in their message. "+
			"Not for watches (wt_…): use change_watch. "+
			"Give only what changes. It is changed only when this returns status changed or cancelled; tell the user its message.",
		servertools.Obj(
			"id", strProp("The scheduled errand's id, e.g. sch_0123abcd…, exactly as the user gave it"),
			"goal", strProp("The new task, without the time; omit to keep it"),
			"fire_at", strProp("When it should next run, as said, e.g. 'tomorrow at 6pm'; omit to keep the time"),
			"recurrence", strProp("daily, weekdays, weekly, monthly, hourly, 'every N minutes', or 'once' to stop repeating; omit to keep it"),
			"cancel", servertools.Obj("type", "boolean", "description", "true to cancel it instead of changing it"),
		), "id")
}

func (t *changeScheduleTool) Execute(ctx context.Context, call servertools.Call, turn servertools.Turn) (any, error) {
	m := t.m
	if e := toolSpeakerError(turn); e != nil {
		return e, nil
	}
	id := parse.PyStrip(call.Str("id"))
	if strings.HasPrefix(id, "wt_") {
		return errObjCC("is_a_watch", "That id is a watch, not a scheduled errand. Nothing was changed: call change_watch "+
			"with id "+id+"."), nil
	}
	row, err := m.scheduleIn(ctx, turn.HouseholdID, id)
	if err != nil {
		return nil, err
	}
	if row == nil || row.state != "active" {
		return errObjCC("not_found", "I couldn't find an active scheduled errand with that id. Nothing was changed."), nil
	}
	if !m.canManageTask(ctx, turn.Speaker.UserID, turn.HouseholdID, optInt(row.userID)) {
		return errObjCC("not_yours", "That scheduled errand isn't yours to change. Nothing was changed."), nil
	}
	if v, _ := call.Arg("cancel"); v == true || v == "true" { // small models send the string
		if _, err := m.cancelSchedule(ctx, row.id, turn.HouseholdID); err != nil {
			return nil, err
		}
		return servertools.Obj("status", "cancelled", "message", fmt.Sprintf("Cancelled “%s”. It won't run again.", row.intent)), nil
	}
	goal := firstNonEmptyStr(parse.PyStrip(call.Str("goal")), row.intent)
	tz := row.timezone
	now := m.now().UTC()
	fire := parseTS(row.nextFireAt)
	rec := row.recurrence.String
	recRaw := parse.PyStrip(errands.RecurrenceFrom(call.Str("fire_at"), call.Str("recurrence")))
	if fireRaw := parse.PyStrip(call.Str("fire_at")); fireRaw != "" {
		f, ok := errands.ResolveFireAt(fireRaw, tz, now)
		if !ok {
			return errObjCC("bad_time", "I couldn't work out that time. Nothing was changed: tell me a day and a time, like 'tomorrow at 6pm'."), nil
		}
		fire = f
	}
	switch strings.ToLower(recRaw) {
	case "":
		if rec != "" && call.Str("fire_at") != "" {
			rec = errands.BuildRecurrence(describeRecurrence(rec), fire, tz) // the same repeat ("every weekday at 9 AM"), from the new time
		}
	case "once", "none", "no", "never":
		rec = ""
	default:
		rec = errands.BuildRecurrence(recRaw, fire, tz)
	}
	if rec != "" {
		fire = errands.FirstFire(rec, fire, tz)
	}
	if !fire.After(now) {
		if rec == "" {
			return errObjCC("past_time", "That time has already passed. Nothing was changed: give me a future time."), nil
		}
		next, ok := errands.NextFire(rec, now, tz)
		if !ok {
			return errObjCC("bad_time", "I couldn't work out that schedule. Nothing was changed."), nil
		}
		fire = next
	}
	var recVal any
	if rec != "" {
		recVal = rec
	}
	res, err := m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_schedules SET intent = ?, next_fire_at = ?, recurrence = ?, updated_at = ?
		WHERE id = ? AND household_id = ? AND state = 'active'`, goal, dbTime(fire), recVal, dbTime(m.now()), row.id, turn.HouseholdID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errObjCC("not_found", "That scheduled errand just finished or was cancelled. Nothing was changed."), nil
	}
	m.disarmSchedule(ctx, row.id)
	m.armSchedule(ctx, row.id, fire)
	desc := describeSchedule(map[string]any{"intent": goal, "recurrence": recVal, "next_fire_at": naiveTS(dbTime(fire)), "timezone": tz})
	msg := "Changed. Now: " + desc + "."
	// A standing task's approval was for the old goal's steps (and maybe another member's
	// choice): a new goal drops it and asks its owner again.
	if goal != row.intent && m.dropStanding(ctx, turn.HouseholdID, row.id) {
		msg += " It no longer runs on its own: its old approval was for the old task."
		if m.errands != nil && m.errands.RedoSetup(ctx, errands.DraftRequest{HouseholdID: turn.HouseholdID,
			NodeID: row.nodeID.String, UserID: optInt(row.userID), Goal: goal, ScheduleID: row.id}, describeRecurrence(recVal)) {
			msg += " I'm sending its owner the new plan to approve once."
		}
	}
	return servertools.Obj("status", "changed", "message", msg), nil
}

func errObjCC(code, msg string) *pyjson.Object { return servertools.Obj("error", code, "message", msg) }

func (m *Module) scheduleIn(ctx context.Context, hh, id string) (*scheduleRow, error) {
	if id == "" {
		return nil, nil
	}
	r, err := scanSchedule(m.deps.DB.Read.QueryRowContext(ctx, `SELECT `+scheduleCols+` FROM cc_schedules
		WHERE id = ? AND household_id = ?`, id, hh))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return r, err
}

// --- change_watch: Edit's tool for a watch ---

// changeWatchTool changes one watch in place, named by its exact id (the Tasks page's Edit
// prompt). An edit never cancels first: a cancel-then-create could leave the user with no watch
// when the new one failed validation (seen with Qwen 9B).
type changeWatchTool struct{ m *Module }

func (*changeWatchTool) Name() string { return "change_watch" }

func (*changeWatchTool) Definition() *pyjson.Object {
	return watchToolDefinition("change_watch",
		"Change one of the user's watches, named by its id (wt_…) as given in their message: its threshold, what it "+
			"looks for, how often it checks or whether it keeps alerting. Give only what changes. It is changed only "+
			"when this returns status changed; tell the user its message. To stop a watch, use cancel_watch.",
		servertools.Obj(
			"id", strProp("The watch's id, e.g. wt_0123abcd…, exactly as the user gave it"),
			"title", strProp("A new name for it; omit to keep it"),
			"op", enumProp("lt: below a number, gt: above a number, changed: any change, equals, contains; omit to keep it",
				watches.OpLT, watches.OpGT, watches.OpChanged, watches.OpEquals, watches.OpContains),
			"value", strProp("The new number or text to compare with, e.g. '80'; omit to keep it"),
			"look_for", strProp("For a web watch: the value to read, e.g. 'the price'; omit to keep it"),
			"every_minutes", servertools.Obj("type", "integer", "description", "For a web watch: how often to check, in minutes; omit to keep it"),
			"repeat", servertools.Obj("type", "boolean", "description", "true: keep alerting on every change; false: stop after one alert; omit to keep it"),
		), "id")
}

func (t *changeWatchTool) Execute(ctx context.Context, call servertools.Call, turn servertools.Turn) (any, error) {
	m := t.m
	if e := m.watchToolPrecheck(ctx, turn); e != nil {
		return e, nil
	}
	id := argText(call, "id")
	if strings.HasPrefix(id, "sch_") {
		return errObjCC("is_a_schedule", "That id is a scheduled errand, not a watch. Nothing was changed: call change_scheduled_errand with id "+id+"."), nil
	}
	w, err := m.watches.Get(ctx, turn.HouseholdID, id)
	if err != nil {
		return nil, err
	}
	if w == nil || w.State == watches.StateDone {
		return errObjCC("not_found", "I couldn't find a live watch with that id. Nothing was changed."), nil
	}
	if !m.canManageTask(ctx, turn.Speaker.UserID, turn.HouseholdID, w.UserID) {
		return errObjCC("not_yours", "That watch isn't yours to change. Nothing was changed."), nil
	}
	if v := argText(call, "title"); v != "" {
		w.Title = v
	}
	if v := argText(call, "op"); v != "" {
		w.Condition.Op = v
	}
	if v := argText(call, "value"); v != "" {
		w.Condition.Value = v
	}
	if v := argText(call, "look_for"); v != "" && w.SourceKind == watches.SourceWeb {
		w.Source.Extract = v
	}
	if n := argInt(call, "every_minutes"); n > 0 && w.SourceKind == watches.SourceWeb {
		n = max(n, int(m.settings.Int(ctx, settingWatchesMinCadence, settings.Scope{HouseholdID: turn.HouseholdID})))
		w.CadenceSeconds = n * 60
	}
	if _, present := call.Arg("repeat"); present {
		w.FirePolicy = watches.FireOnce
		if argBool(call, "repeat") {
			w.FirePolicy = watches.FireEveryChange
		}
	}
	ok, err := m.watches.Update(ctx, *w)
	if err != nil {
		return errObjCC("invalid", err.Error()+". Nothing was changed."), nil
	}
	if !ok {
		return errObjCC("not_found", "That watch just ended. Nothing was changed."), nil
	}
	if w.SourceKind == watches.SourceWeb && w.State == watches.StateActive {
		m.disarmWatch(ctx, w.ID)
		m.armWatch(ctx, *w, m.now()) // check against the new condition now
	}
	m.deps.Log.Info("cc: watch changed", "id", w.ID, "user_id", turn.Speaker.UserID)
	return servertools.Obj("status", "changed", "watch_id", w.ID, "message", "Changed. Now watching "+watches.Describe(*w)+"."), nil
}
