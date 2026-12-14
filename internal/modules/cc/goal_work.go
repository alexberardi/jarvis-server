package cc

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/errands"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/goals"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/watches"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// Goals act (ALWAYS-ON.md G4, slice 2): a wake may start an errand or set a web watch. Both go
// through their normal paths, so the household's rules decide whether an errand asks first
// (A7), and each reports back to the goal, which then wakes early.

const goalBudgetWindow = 7 * 24 * time.Hour

// goalWork is what g has under way and may still start, for its planner. errandsUsed and
// calls count the last 7 days.
func (m *Module) goalWork(ctx context.Context, g goals.Goal, now time.Time) (w goals.Work, callsLeft int) {
	calls := 0
	// The log counts errands, so one still being planned (no row yet) counts too.
	used := 0
	for _, e := range g.Progress {
		if e.Kind == goals.EntryErrand && !e.At.Before(now.Add(-goalBudgetWindow)) {
			used++
		}
	}
	if m.errands != nil && m.errands.Available() {
		list, err := m.errands.GoalErrands(ctx, g.HouseholdID, g.ID, now.Add(-2*goalBudgetWindow))
		if err != nil {
			m.deps.Log.Warn("cc: goal errands", "id", g.ID, "err", err)
		}
		for _, e := range list {
			w.Errands = append(w.Errands, goals.Child{Title: e.Title, State: e.State, At: e.CreatedAt})
			if e.Calls && !e.CreatedAt.Before(now.Add(-goalBudgetWindow)) {
				calls++
			}
		}
		if m.errands.Enabled(ctx, g.HouseholdID) {
			w.ErrandsLeft = max(g.ErrandsPerWeek-used, 0)
		}
	}
	callsLeft = max(g.CallsAllowed-calls, 0)
	switch callsLeft {
	case 0:
		w.Calls = "no phone calls"
	case 1:
		w.Calls = "1 phone call left"
	default:
		w.Calls = strconv.Itoa(callsLeft) + " phone calls left"
	}
	uid := g.UserID
	if ws, err := m.watches.List(ctx, g.HouseholdID, &uid); err == nil {
		for _, x := range ws {
			if x.GoalID == g.ID {
				w.Watches = append(w.Watches, goals.Child{Title: watches.Describe(x), State: x.State, At: x.CreatedAt})
			}
		}
	}
	w.CanWatch = m.goalCanWatch(ctx, g.HouseholdID) == ""
	return w, callsLeft
}

// goalCanWatch is why a goal can't set a web watch now ("" = it can).
func (m *Module) goalCanWatch(ctx context.Context, hh string) string {
	switch {
	case !m.watchesEnabled(ctx, hh):
		return "watches are off"
	case !m.householdBool(ctx, settingWebScrapingExternal, hh):
		return "outside web fetches are off"
	}
	live, err := m.watches.CountLive(ctx, hh)
	if err != nil || live >= int(m.settings.Int(ctx, settingWatchesMaxActive, settings.Scope{HouseholdID: hh})) {
		return "the household has as many watches as it may"
	}
	return ""
}

// startGoalErrand drafts an errand for g, within its budget; the returned note goes in the log.
func (m *Module) startGoalErrand(ctx context.Context, g goals.Goal, task string, w goals.Work, callsLeft int) string {
	if w.ErrandsLeft <= 0 {
		return "Wanted to start an errand, but none are left this week: " + task
	}
	uid := g.UserID
	menu := m.errands.FullMenu(ctx, nil, g.HouseholdID, &uid)
	if callsLeft <= 0 {
		menu = errands.WithoutCalls(menu)
	}
	if len(menu) == 0 {
		return "Wanted to start an errand, but there's nothing to run it with: " + task
	}
	if err := m.errands.DraftErrand(ctx, errands.DraftRequest{HouseholdID: g.HouseholdID, UserID: &uid, Goal: task,
		Menu: menu, GoalID: g.ID}); err != nil {
		m.deps.Log.Warn("cc: goal errand", "id", g.ID, "err", err)
		return "Couldn't start an errand (" + err.Error() + "): " + task
	}
	return ""
}

// startGoalWatch sets a web watch for g, ending at its deadline; the returned note goes in the
// log, and desc describes the watch when it was set.
func (m *Module) startGoalWatch(ctx context.Context, g goals.Goal, spec goals.Watch) (desc, note string) {
	if why := m.goalCanWatch(ctx, g.HouseholdID); why != "" {
		return "", "Wanted to set a watch, but " + why + "."
	}
	uid := g.UserID
	sc := settings.Scope{HouseholdID: g.HouseholdID}
	title := firstNonEmptyStr(spec.LookFor, spec.Query, spec.URL)
	if spec.LookFor != "" {
		title += " (" + g.Title + ")"
	}
	x := watches.Watch{HouseholdID: g.HouseholdID, UserID: &uid, Title: truncateRunes(title, 120),
		SourceKind: watches.SourceWeb, FirePolicy: watches.FireEveryChange, GoalID: g.ID,
		Source:         watches.Source{URL: strings.TrimSpace(spec.URL), Query: strings.TrimSpace(spec.Query), Extract: spec.LookFor},
		Condition:      watches.Condition{Op: spec.Op, Value: spec.Value},
		CadenceSeconds: max(defaultWatchEveryMinutes, int(m.settings.Int(ctx, settingWatchesMinCadence, sc))) * 60,
		ExpiresAt:      g.Deadline}
	if err := x.Validate(); err != nil {
		return "", "Wanted to set a watch, but it wasn't valid: " + err.Error()
	}
	x, err := m.watches.Create(ctx, x)
	if err != nil {
		m.deps.Log.Warn("cc: goal watch", "id", g.ID, "err", err)
		return "", "Couldn't set a watch: " + err.Error()
	}
	m.armWatch(ctx, x, m.now())
	return watches.Describe(x), ""
}

// goalHeard logs what one of g's errands or watches reported and wakes the goal soon.
func (m *Module) goalHeard(ctx context.Context, hh, goalID, text string) {
	if m.goals == nil {
		return
	}
	g, err := m.goals.Get(ctx, hh, goalID)
	if err != nil || g == nil || g.State != goals.StateActive {
		return
	}
	if err := m.goals.Append(ctx, hh, goalID, goals.EntryResult, text); err != nil {
		m.deps.Log.Warn("cc: goal result", "id", goalID, "err", err)
		return
	}
	if err := m.scheduleGoal(ctx, *g, m.now().Add(goalNoteWake)); err != nil {
		m.deps.Log.Warn("cc: goal early wake", "id", goalID, "err", err)
	}
}

func (m *Module) goalErrandDone(ctx context.Context, goalID, hh string, r errands.ChildReport) {
	text := "Errand “" + r.Title + "” " + r.Status
	if r.Message != "" {
		text += ": " + r.Message
	}
	m.goalHeard(ctx, hh, goalID, text)
}

// stopGoalWatches ends the live watches a goal set, when the goal ends.
func (m *Module) stopGoalWatches(ctx context.Context, g goals.Goal) {
	uid := g.UserID
	ws, err := m.watches.List(ctx, g.HouseholdID, &uid, watches.StateActive, watches.StatePaused)
	if err != nil {
		return
	}
	for _, x := range ws {
		if x.GoalID != g.ID {
			continue
		}
		if _, err := m.watches.SetState(ctx, g.HouseholdID, x.ID, watches.StateDone); err == nil {
			m.disarmWatch(ctx, x.ID)
		}
	}
}
