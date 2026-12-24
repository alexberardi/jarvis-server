package cc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/goals"
	"github.com/alexberardi/jarvis-server/internal/modules/llm"
	"github.com/alexberardi/jarvis-server/internal/platform/queue"
	"github.com/alexberardi/jarvis-server/internal/platform/scheduler"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// Goals (docs/autonomy/PLAN.md §3, ALWAYS-ON.md G4, decision 2026-12-14-goals): long work a
// member gives Jarvis ("make it a goal to …"). Each goal has one KindOnce trigger at its
// next_wake_at; a wake asks the background model for one step (goals.PlannerSystem), posts to
// the member's thread when there is something to say, and sets the next wake. A goal with no
// deadline asks after 30 days whether to keep going, and pauses when that goes unanswered.
const (
	settingGoalsEnabled   = "goals.enabled"
	settingGoalsMaxActive = "goals.max_active"
	SettingGoalsModel     = "goals.model"

	goalWakeJob     = "cc.goal_wake"
	goalSource      = "goal"
	goalCategory    = "goal_update"
	goalCallbackCmd = "goal"

	goalFirstWake    = 2 * time.Minute // the first step comes soon: it may need to ask something
	goalNoteWake     = time.Minute     // the member told it something: think again soon
	goalRetryWake    = 6 * time.Hour   // the model failed: try again later, quietly
	goalOffWake      = 24 * time.Hour  // goals turned off: look again tomorrow
	goalRenewTimeout = 3 * 24 * time.Hour
	goalPlannerLimit = 400
)

func goalDefinitions() []settings.Definition {
	return []settings.Definition{
		{Key: settingGoalsEnabled, Category: "goals", Screen: settings.ScreenHouseRules, Type: settings.Bool, Default: false,
			Description: "Let household members give Jarvis goals it works on over days or weeks, telling them when there's news."},
		{Key: settingGoalsMaxActive, Category: "goals", Screen: settings.ScreenHouseRules, Type: settings.Int, Default: int64(5),
			Description: "Most active or paused goals per member."},
	}
}

func (m *Module) registerGoals(_ *http.ServeMux) {
	m.goals = &goals.Store{DB: m.deps.DB, Now: func() time.Time { return m.now() }}
	if m.deps.Queue != nil {
		m.deps.Queue.Register(goalWakeJob, queue.Handler{Run: m.runGoalWake, Concurrency: 1, MaxAttempts: 1,
			Lease: 5 * time.Minute})
	}
}

// startGoals re-arms every active goal's wake (Put replaces an existing trigger, so this is safe
// when the trigger is already there).
func (m *Module) startGoals(ctx context.Context) error {
	if m.deps.Scheduler == nil {
		return nil
	}
	gs, err := m.goals.Active(ctx)
	if err != nil {
		return err
	}
	for _, g := range gs {
		at := m.now()
		if g.NextWakeAt != nil {
			at = *g.NextWakeAt
		}
		m.armGoal(ctx, g, at)
	}
	return nil
}

func (m *Module) goalsEnabled(ctx context.Context, hh string) bool {
	return m.settings != nil && m.settings.Bool(ctx, settingGoalsEnabled, settings.Scope{HouseholdID: hh})
}

func goalTrigger(id string) string { return "goal:" + id }

func (m *Module) armGoal(ctx context.Context, g goals.Goal, at time.Time) {
	if m.deps.Scheduler == nil {
		return
	}
	payload, _ := json.Marshal(map[string]string{"household_id": g.HouseholdID, "goal_id": g.ID})
	if err := m.deps.Scheduler.Put(ctx, scheduler.Trigger{Name: goalTrigger(g.ID), Kind: scheduler.KindOnce,
		JobType: goalWakeJob, Spec: scheduler.Spec{At: at}, Payload: payload}); err != nil {
		m.deps.Log.Error("cc: arm goal", "id", g.ID, "err", err)
	}
}

func (m *Module) disarmGoal(ctx context.Context, id string) {
	if m.deps.Scheduler == nil {
		return
	}
	if err := m.deps.Scheduler.Delete(ctx, goalTrigger(id)); err != nil {
		m.deps.Log.Error("cc: disarm goal", "id", id, "err", err)
	}
}

// scheduleGoal stores an active goal's next wake and arms it. Only the wake time is written, so
// a wake can't undo what the member changed meanwhile; callers that change more Save first.
func (m *Module) scheduleGoal(ctx context.Context, g goals.Goal, at time.Time) error {
	ok, err := m.goals.SetWake(ctx, g.HouseholdID, g.ID, &at)
	if err != nil || !ok {
		return err
	}
	m.armGoal(ctx, g, at)
	return nil
}

func (m *Module) runGoalWake(ctx context.Context, job queue.Job) ([]byte, error) {
	f, err := scheduler.DecodeFire(job.Payload)
	if err != nil {
		return nil, queue.Permanent(err)
	}
	var p struct {
		HouseholdID string `json:"household_id"`
		GoalID      string `json:"goal_id"`
	}
	if err := json.Unmarshal(f.Payload, &p); err != nil {
		return nil, queue.Permanent(err)
	}
	return nil, m.wakeGoal(ctx, p.HouseholdID, p.GoalID)
}

// wakeGoal is one wake: the renewal check, then one planner step.
func (m *Module) wakeGoal(ctx context.Context, hh, id string) error {
	g, err := m.goals.Get(ctx, hh, id)
	if err != nil || g == nil || g.State != goals.StateActive {
		return err
	}
	now := m.now()
	if !m.goalsEnabled(ctx, hh) {
		return m.scheduleGoal(ctx, *g, now.Add(goalOffWake))
	}
	final := g.Deadline != nil && !now.Before(*g.Deadline)
	if !final && g.Deadline == nil && g.RenewAt != nil && !now.Before(*g.RenewAt) {
		if g.AskedAt == nil {
			return m.askRenewGoal(ctx, *g, now)
		}
		if !now.Before(g.AskedAt.Add(goalRenewTimeout)) {
			return m.pauseUnansweredGoal(ctx, *g)
		}
	}
	if !final && !now.Before(goals.WeekDue(*g)) {
		if err := m.sendGoalWeek(ctx, g, now); err != nil {
			return err
		}
	}
	work, callsLeft := m.goalWork(ctx, *g, now)
	step, err := m.planGoal(ctx, *g, now, final, work)
	if err != nil {
		m.deps.Log.Warn("cc: goal step failed", "id", g.ID, "err", err)
		if !final {
			return m.scheduleGoal(ctx, *g, now.Add(goalRetryWake))
		}
		step = goals.Step{Action: goals.ActDone, Message: "The deadline for “" + g.Title + "” has passed, so I've stopped working on it."}
	}
	// Only the member ends a goal early (a page or a note that says "done" can't), and a
	// question waits for its answer.
	step, why := goals.Guard(*g, step, now, final, work)
	if why != "" {
		m.deps.Log.Warn("cc: goal step changed", "id", g.ID, "why", why)
		step.Note = strings.TrimSpace(step.Note + " (" + why + ")")
	}
	// The member may have changed or stopped it while the model thought: act on the stored goal.
	cur, err := m.goals.Get(ctx, hh, id)
	if err != nil || cur == nil || cur.State != goals.StateActive {
		return err
	}
	switch step.Action {
	case goals.ActErrand:
		if note := m.startGoalErrand(ctx, *cur, step.Task, work, callsLeft); note != "" {
			step.Note = strings.TrimSpace(step.Note + " " + note)
		} else if err := m.goals.Append(ctx, hh, id, goals.EntryErrand, step.Task); err != nil {
			return err
		}
	case goals.ActWatch:
		desc, note := m.startGoalWatch(ctx, *cur, *step.Watch)
		if note != "" {
			step.Note = strings.TrimSpace(step.Note + " " + note)
		} else if err := m.goals.Append(ctx, hh, id, goals.EntryWatch, desc); err != nil {
			return err
		}
	}
	if err := m.goals.Append(ctx, hh, id, goals.EntryNote, step.Note); err != nil {
		return err
	}
	switch step.Action {
	case goals.ActAsk, goals.ActUpdate:
		kind := goals.EntryUpdate
		if step.Action == goals.ActAsk {
			kind = goals.EntryAsk
		}
		m.postGoal(ctx, *cur, "🎯 "+cur.Title, step.Message)
		if err := m.goals.Append(ctx, hh, id, kind, step.Message); err != nil {
			return err
		}
	case goals.ActDone:
		return m.endGoal(ctx, *cur, step.Message)
	}
	// It wakes by the weekly card's due time, whatever the model asked for.
	at := goals.NextWake(now, step.NextWakeHours, cur.Deadline)
	if due := goals.WeekDue(*cur); due.Before(at) && due.After(now) {
		at = due
	}
	return m.scheduleGoal(ctx, *cur, at)
}

// planGoal asks the goals slot (the background model by default) for one step. Thinking is off:
// a step is a small, schema-shaped answer.
func (m *Module) planGoal(ctx context.Context, g goals.Goal, now time.Time, final bool, work goals.Work) (goals.Step, error) {
	if m.LLM == nil {
		return goals.Step{}, errors.New("no model")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	temp, maxTokens, budget := 0.2, goalPlannerLimit, 0
	resp, err := m.LLM.Chat(ctx, llm.ChatRequest{Label: m.featureSlot(ctx, SettingGoalsModel, llm.LabelBackground),
		Temperature: &temp, MaxTokens: &maxTokens, ReasoningBudget: &budget,
		ResponseFormat: &llm.ResponseFormat{Type: llm.ResponseSchema, JSONSchema: goals.PlannerSchema},
		Messages: []llm.Message{
			{Role: "system", Content: llm.TextContent(goals.PlannerSystem)},
			{Role: "user", Content: llm.TextContent(goals.PlannerPrompt(g, now, m.householdLocation(ctx, g.HouseholdID), final, work))},
		}})
	if err != nil {
		return goals.Step{}, err
	}
	return goals.ParseStep(resp.Content)
}

// sendGoalWeek posts g's weekly summary card (thread and inbox, no push: it's a digest) and
// logs it, so the planner sees it too.
func (m *Module) sendGoalWeek(ctx context.Context, g *goals.Goal, now time.Time) error {
	msg := goals.WeekSummary(*g, now)
	n := goalNote(*g, "🗓️ This week: "+g.Title, msg, goalElement("stop-goal", "Stop", "stop_goal", *g))
	n.Push = false
	m.notifyGated(ctx, n)
	if err := m.goals.Append(ctx, g.HouseholdID, g.ID, goals.EntryWeek, msg); err != nil {
		return err
	}
	g.Progress = append(g.Progress, goals.Entry{At: now, Kind: goals.EntryWeek, Text: msg})
	return nil
}

// postGoal sends a goal's message to its member (their thread, and a push), with Stop.
func (m *Module) postGoal(ctx context.Context, g goals.Goal, title, msg string, elems ...map[string]any) {
	m.notifyGated(ctx, goalNote(g, title, msg, elems...))
}

func goalNote(g goals.Goal, title, msg string, elems ...map[string]any) gatedNote {
	uid := g.UserID
	md := map[string]any{"household_id": g.HouseholdID, "card_type": goalCategory, "goal_id": g.ID}
	if len(elems) > 0 {
		list := make([]any, len(elems))
		for i, e := range elems {
			list[i] = e
		}
		md["interactive_elements"] = list
	}
	return gatedNote{HouseholdID: g.HouseholdID, UserID: &uid, Source: goalSource, Category: goalCategory,
		Title: title, Summary: truncateRunes(msg, 160), Body: msg, Metadata: md,
		DedupeKey: "goal:" + g.ID + ":" + shortHash(msg), Push: true}
}

// endGoal posts the outcome and stops the goal.
func (m *Module) endGoal(ctx context.Context, g goals.Goal, msg string) error {
	g.State, g.Outcome, g.NextWakeAt = goals.StateDone, msg, nil
	if _, err := m.goals.Save(ctx, g); err != nil {
		return err
	}
	m.disarmGoal(ctx, g.ID)
	m.stopGoalWatches(ctx, g)
	if err := m.goals.Append(ctx, g.HouseholdID, g.ID, goals.EntryEnd, msg); err != nil {
		return err
	}
	m.postGoal(ctx, g, "✅ "+g.Title, msg)
	return nil
}

// askRenewGoal is the 30-day check of a goal with no deadline: keep going or stop, with buttons.
func (m *Module) askRenewGoal(ctx context.Context, g goals.Goal, now time.Time) error {
	g.AskedAt = &now
	if _, err := m.goals.Save(ctx, g); err != nil {
		return err
	}
	msg := "I've been working on “" + g.Title + "” for a while. Should I keep going?"
	if err := m.goals.Append(ctx, g.HouseholdID, g.ID, goals.EntryAsk, msg); err != nil {
		return err
	}
	m.postGoal(ctx, g, "🎯 "+g.Title, msg,
		goalElement("keep-goal", "Keep going", "keep_goal", g),
		goalElement("stop-goal", "Stop", "stop_goal", g))
	return m.scheduleGoal(ctx, g, now.Add(goalRenewTimeout))
}

// pauseUnansweredGoal pauses a goal whose 30-day check went unanswered.
func (m *Module) pauseUnansweredGoal(ctx context.Context, g goals.Goal) error {
	g.State, g.NextWakeAt = goals.StatePaused, nil
	if _, err := m.goals.Save(ctx, g); err != nil {
		return err
	}
	m.disarmGoal(ctx, g.ID)
	msg := "I didn't hear back, so I've paused “" + g.Title + "”. Tell me to pick it up again whenever you like."
	if err := m.goals.Append(ctx, g.HouseholdID, g.ID, goals.EntryUpdate, msg); err != nil {
		return err
	}
	m.postGoal(ctx, g, "⏸️ "+g.Title, msg, goalElement("keep-goal", "Keep going", "keep_goal", g))
	return nil
}

// resumeGoal makes a goal active again with a fresh 30 days, waking it after delay.
func (m *Module) resumeGoal(ctx context.Context, g goals.Goal, delay time.Duration) error {
	now := m.now()
	g.State, g.AskedAt = goals.StateActive, nil
	if g.Deadline == nil {
		r := now.Add(goals.RenewAfter)
		g.RenewAt = &r
	}
	if _, err := m.goals.Save(ctx, g); err != nil {
		return err
	}
	return m.scheduleGoal(ctx, g, now.Add(delay))
}

// stopGoal ends the goal by the member's hand.
func (m *Module) stopGoal(ctx context.Context, g goals.Goal) error {
	g.State, g.NextWakeAt = goals.StateDone, nil
	if _, err := m.goals.Save(ctx, g); err != nil {
		return err
	}
	m.disarmGoal(ctx, g.ID)
	m.stopGoalWatches(ctx, g)
	return m.goals.Append(ctx, g.HouseholdID, g.ID, goals.EntryEnd, "Stopped by its owner.")
}

func goalElement(id, label, callback string, g goals.Goal) map[string]any {
	return map[string]any{"id": id, "label": label, "command": goalCallbackCmd, "callback": callback,
		"target": "server", "data": map[string]any{"goal_id": g.ID}}
}

// --- callbacks: Keep going, Stop ---

func (m *Module) goalCallbacks() map[string]serverCallbackFunc {
	return map[string]serverCallbackFunc{
		callbackKey(goalCallbackCmd, "keep_goal"): m.keepGoalTap,
		callbackKey(goalCallbackCmd, "stop_goal"): m.stopGoalTap,
	}
}

// tappedGoal is the goal the tap names, if the tapper may manage it (its owner or an admin).
func (m *Module) tappedGoal(ctx context.Context, c callbackContext) (*goals.Goal, error) {
	id, _ := c.Data["goal_id"].(string)
	if id == "" || m.goals == nil {
		return nil, nil
	}
	g, err := m.goals.Get(ctx, c.HouseholdID, id)
	if err != nil || g == nil {
		return nil, err
	}
	if c.UserID != nil && !m.canManageTask(ctx, *c.UserID, c.HouseholdID, &g.UserID) {
		return nil, nil
	}
	return g, nil
}

func (m *Module) keepGoalTap(ctx context.Context, c callbackContext) (callbackResult, error) {
	g, err := m.tappedGoal(ctx, c)
	if err != nil || g == nil {
		return callbackResult{Success: true}, err
	}
	if g.State == goals.StateDone {
		return watchReply(c.HouseholdID, "Goal already ended", "“"+g.Title+"” has ended. Ask me to set it again."), nil
	}
	if err := m.resumeGoal(ctx, *g, time.Hour); err != nil {
		return callbackResult{}, err
	}
	_ = m.goals.Append(ctx, g.HouseholdID, g.ID, goals.EntryMember, "Keep going.")
	return watchReply(c.HouseholdID, "🎯 Keeping at it", "I'll keep working on “"+g.Title+"”."), nil
}

func (m *Module) stopGoalTap(ctx context.Context, c callbackContext) (callbackResult, error) {
	g, err := m.tappedGoal(ctx, c)
	if err != nil || g == nil {
		return callbackResult{Success: true}, err
	}
	if g.State == goals.StateDone {
		return watchReply(c.HouseholdID, "Goal already ended", "“"+g.Title+"” has already ended."), nil
	}
	if err := m.stopGoal(ctx, *g); err != nil {
		return callbackResult{}, err
	}
	return watchReply(c.HouseholdID, "🛑 Goal stopped", "I've stopped working on “"+g.Title+"”."), nil
}
