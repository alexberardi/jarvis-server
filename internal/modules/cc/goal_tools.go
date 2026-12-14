package cc

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/goals"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/servertools"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// set_goal / list_goals / change_goal (ALWAYS-ON.md G4, A8): offered with goals.enabled on and a
// known speaker (prompts.ServerToolAllowed), acting only on the speaker's own goals.

func (m *Module) goalToolPrecheck(ctx context.Context, turn servertools.Turn) *pyjson.Object {
	if e := toolSpeakerError(turn); e != nil {
		return e
	}
	if !m.goalsEnabled(ctx, turn.HouseholdID) {
		return servertools.Obj("error", "disabled", "message",
			"Goals are turned off for this household. A household admin can turn them on.")
	}
	return nil
}

// goalDeadline reads a YYYY-MM-DD deadline as the end of that day in the household's time zone.
func (m *Module) goalDeadline(ctx context.Context, hh, s string) (*time.Time, error) {
	if s == "" {
		return nil, nil
	}
	loc := m.householdLocation(ctx, hh)
	d, err := time.ParseInLocation(time.DateOnly, s, loc)
	if err != nil {
		return nil, fmt.Errorf("the deadline %q is not a date like 2027-03-31", s)
	}
	end := d.AddDate(0, 0, 1).Add(-time.Minute).UTC()
	if !end.After(m.now()) {
		return nil, fmt.Errorf("the deadline %s has already passed", s)
	}
	return &end, nil
}

func goalView(g goals.Goal, n int) *pyjson.Object {
	last := ""
	if len(g.Progress) > 0 {
		last = g.Progress[len(g.Progress)-1].Text
	}
	return servertools.Obj("n", n, "goal_id", g.ID, "title", g.Title, "objective", g.Objective, "state", g.State,
		"deadline", watchTime(g.Deadline), "latest", last)
}

type setGoalTool struct{ m *Module }

func (*setGoalTool) Name() string { return "set_goal" }

func (*setGoalTool) Definition() *pyjson.Object {
	return watchToolDefinition("set_goal",
		"Make something a goal: longer work Jarvis keeps at over days or weeks and reports on, e.g. "+
			"'make it a goal to find a used minivan under $25k this month'. Only when the user asks for a goal "+
			"or for ongoing work, not for a one-off question or a reminder. It is set only when this returns "+
			"status set (or updated, for a goal they already have); tell the user its message.",
		servertools.Obj(
			"title", strProp("A short name, e.g. 'Used minivan'"),
			"objective", strProp("What the user wants, in their words, with every detail they gave (budget, size, dates, places)"),
			"deadline", strProp("The last day, as YYYY-MM-DD, when they gave one ('this month' = its last day); omit when there is none"),
		), "title", "objective")
}

func (t *setGoalTool) Execute(ctx context.Context, call servertools.Call, turn servertools.Turn) (any, error) {
	m := t.m
	if e := m.goalToolPrecheck(ctx, turn); e != nil {
		return e, nil
	}
	hh, uid := turn.HouseholdID, turn.Speaker.UserID
	limit := int(m.settings.Int(ctx, settingGoalsMaxActive, settings.Scope{HouseholdID: hh}))
	if n, err := m.goals.CountLive(ctx, hh, uid); err != nil {
		return nil, err
	} else if limit > 0 && n >= limit {
		return servertools.Obj("error", "too_many", "message",
			fmt.Sprintf("You already have %d goals going, the most allowed. Stop one first.", n)), nil
	}
	dl, err := m.goalDeadline(ctx, hh, argText(call, "deadline"))
	if err != nil {
		return servertools.Obj("error", "bad_deadline", "message", err.Error()), nil
	}
	title := argText(call, "title")
	live, err := m.goals.List(ctx, hh, &uid, goals.StateActive, goals.StatePaused)
	if err != nil {
		return nil, err
	}
	for _, g := range live {
		if strings.EqualFold(strings.TrimSpace(g.Title), title) {
			// The same goal again (often an answer to its question, sent as a fresh set_goal): what
			// was said goes to that goal, which thinks again soon.
			if err := m.goals.Append(ctx, hh, g.ID, goals.EntryMember, argText(call, "objective")); err != nil {
				return nil, err
			}
			if g.State == goals.StateActive {
				if err := m.scheduleGoal(ctx, g, m.now().Add(goalNoteWake)); err != nil {
					return nil, err
				}
			}
			return servertools.Obj("status", "updated", "goal_id", g.ID, "title", g.Title,
				"message", "You already have the goal "+g.Title+", so I've added that to it."), nil
		}
	}
	g, err := m.goals.Create(ctx, goals.Goal{HouseholdID: hh, UserID: uid, Title: title,
		Objective: argText(call, "objective"), Deadline: dl, ErrandsPerWeek: goals.DefaultErrandsPerWeek})
	if err != nil {
		return servertools.Obj("error", "invalid", "message", err.Error()), nil
	}
	if err := m.scheduleGoal(ctx, g, m.now().Add(goalFirstWake)); err != nil {
		return nil, err
	}
	m.deps.Log.Info("cc: goal set", "id", g.ID, "user_id", uid)
	return servertools.Obj("status", "set", "goal_id", g.ID, "title", g.Title,
		"message", "Okay, it's a goal: "+g.Title+". I'll keep at it and message you when there's news. It's in Tasks."), nil
}

type listGoalsTool struct{ m *Module }

func (*listGoalsTool) Name() string { return "list_goals" }

func (*listGoalsTool) Definition() *pyjson.Object {
	return watchToolDefinition("list_goals", "List the user's goals that are still going, with the latest on each.",
		servertools.Obj())
}

func (t *listGoalsTool) Execute(ctx context.Context, _ servertools.Call, turn servertools.Turn) (any, error) {
	m := t.m
	if e := m.goalToolPrecheck(ctx, turn); e != nil {
		return e, nil
	}
	uid := turn.Speaker.UserID
	gs, err := m.goals.List(ctx, turn.HouseholdID, &uid, goals.StateActive, goals.StatePaused)
	if err != nil {
		return nil, err
	}
	out := make([]any, len(gs))
	for i, g := range gs {
		out[i] = goalView(g, i+1)
	}
	return servertools.Obj("goals", out), nil
}

type changeGoalTool struct{ m *Module }

func (*changeGoalTool) Name() string { return "change_goal" }

func (*changeGoalTool) Definition() *pyjson.Object {
	return watchToolDefinition("change_goal",
		"Change one of the user's goals, pass on what they told you about it, or pause, resume or stop it. "+
			"When the user answers a question a goal asked, or adds a detail, give it as note. "+
			"It is changed only when this returns status changed; tell the user its message.",
		servertools.Obj(
			"goal", strProp("Which goal: its goal_id (gl_…) or n from list_goals, else words from its title"),
			"note", strProp("What the user said about the goal, e.g. an answer to its question"),
			"objective", strProp("The new objective, only when they change what they want"),
			"deadline", strProp("A new last day as YYYY-MM-DD, or 'none' to drop it"),
			"action", enumProp("Only to pause it, resume it, or stop it for good", "pause", "resume", "stop"),
			"errands_per_week", servertools.Obj("type", "integer", "description",
				"Only when the user changes how many errands it may run a week (default 5)"),
			"calls_per_week", servertools.Obj("type", "integer", "description",
				"Only when the user changes how many phone calls it may make a week (default 0: none)"),
		), "goal")
}

func (t *changeGoalTool) Execute(ctx context.Context, call servertools.Call, turn servertools.Turn) (any, error) {
	m := t.m
	if e := m.goalToolPrecheck(ctx, turn); e != nil {
		return e, nil
	}
	hh, uid := turn.HouseholdID, turn.Speaker.UserID
	gs, err := m.goals.List(ctx, hh, &uid, goals.StateActive, goals.StatePaused)
	if err != nil {
		return nil, err
	}
	q := argText(call, "goal")
	hits := pickGoals(gs, q)
	switch {
	case len(gs) == 0:
		return servertools.Obj("error", "not_found", "message", "You have no goals going, so nothing changed."), nil
	case len(hits) == 0:
		return servertools.Obj("error", "not_found", "message", "I couldn't find a goal matching "+strconv.Quote(q)+
			". Nothing changed. Your goals: "+goalTitles(gs)+"."), nil
	case len(hits) > 1:
		return servertools.Obj("error", "ambiguous", "message", "Nothing changed yet: which one, "+goalTitles(hits)+"?"), nil
	}
	g := hits[0]
	if argText(call, "action") == "stop" {
		if err := m.stopGoal(ctx, g); err != nil {
			return nil, err
		}
		return servertools.Obj("status", "changed", "goal_id", g.ID, "message", "Stopped the goal "+g.Title+"."), nil
	}
	var said []string
	if o := argText(call, "objective"); o != "" {
		g.Objective = o
		said = append(said, "the objective is now: "+o)
	}
	for _, b := range []struct {
		arg, what string
		dst       *int
	}{{"errands_per_week", "errands a week", &g.ErrandsPerWeek}, {"calls_per_week", "phone calls a week", &g.CallsAllowed}} {
		if argText(call, b.arg) != "" {
			*b.dst = argInt(call, b.arg)
			said = append(said, strconv.Itoa(*b.dst)+" "+b.what)
		}
	}
	switch d := argText(call, "deadline"); {
	case strings.EqualFold(d, "none"):
		g.Deadline = nil
		if g.RenewAt == nil {
			r := m.now().Add(goals.RenewAfter)
			g.RenewAt = &r
		}
		said = append(said, "no deadline")
	case d != "":
		dl, err := m.goalDeadline(ctx, hh, d)
		if err != nil {
			return servertools.Obj("error", "bad_deadline", "message", err.Error()), nil
		}
		g.Deadline, g.RenewAt = dl, nil
		said = append(said, "deadline "+d)
	}
	if err := g.Validate(); err != nil { // before the log records a change that won't stand
		return servertools.Obj("error", "invalid", "message", err.Error()), nil
	}
	// What the member changed is also something they said: the planner reads the log, so a
	// question answered by a new objective shows as answered.
	note := argText(call, "note")
	for _, text := range append([]string{note}, said...) {
		if err := m.goals.Append(ctx, hh, g.ID, goals.EntryMember, text); err != nil {
			return nil, err
		}
	}
	switch argText(call, "action") {
	case "pause":
		g.State, g.NextWakeAt = goals.StatePaused, nil
		if _, err := m.goals.Save(ctx, g); err != nil {
			return servertools.Obj("error", "invalid", "message", err.Error()), nil
		}
		m.disarmGoal(ctx, g.ID)
		return servertools.Obj("status", "changed", "goal_id", g.ID, "message", "Paused the goal "+g.Title+"."), nil
	case "resume":
		if err := m.resumeGoal(ctx, g, goalNoteWake); err != nil {
			return nil, err
		}
		return servertools.Obj("status", "changed", "goal_id", g.ID, "message", "Picked the goal "+g.Title+" up again."), nil
	}
	if len(said) == 0 && note == "" {
		return servertools.Obj("error", "nothing", "message", "Nothing to change: say what to change, or pass on a note."), nil
	}
	if _, err := m.goals.Save(ctx, g); err != nil {
		return servertools.Obj("error", "invalid", "message", err.Error()), nil
	}
	if g.State == goals.StateActive { // it thinks again soon with what changed
		if err := m.scheduleGoal(ctx, g, m.now().Add(goalNoteWake)); err != nil {
			return nil, err
		}
	}
	msg := "Got it. I've added that to " + g.Title + "."
	if len(said) > 0 {
		msg = "Changed " + g.Title + ": " + strings.Join(said, ", ") + "."
	}
	return servertools.Obj("status", "changed", "goal_id", g.ID, "message", msg), nil
}

// pickGoals is the goals q names: the one with that id or place n (1-based), else those whose
// title and objective hold every word of q; with no q, the only goal there is.
func pickGoals(gs []goals.Goal, q string) []goals.Goal {
	q = strings.TrimSpace(q)
	if q == "" {
		if len(gs) == 1 {
			return gs
		}
		return nil
	}
	for _, g := range gs {
		if g.ID == q {
			return []goals.Goal{g}
		}
	}
	if n, err := strconv.Atoi(strings.TrimPrefix(q, "#")); err == nil {
		if n >= 1 && n <= len(gs) {
			return []goals.Goal{gs[n-1]}
		}
		return nil
	}
	var out []goals.Goal
	for _, g := range gs {
		text := strings.ToLower(g.Title + " " + g.Objective)
		all := true
		for _, w := range strings.Fields(strings.ToLower(q)) {
			if w = strings.Trim(w, ".,!?'\"“”"); w != "" && w != "the" && w != "my" && w != "goal" && !strings.Contains(text, w) {
				all = false
				break
			}
		}
		if all {
			out = append(out, g)
		}
	}
	return out
}

func goalTitles(gs []goals.Goal) string {
	t := make([]string, len(gs))
	for i, g := range gs {
		t[i] = "“" + g.Title + "”"
	}
	return strings.Join(t, ", ")
}
