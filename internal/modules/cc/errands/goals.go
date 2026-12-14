package errands

import (
	"context"
	"time"
)

// ChildReport is what a goal hears about one of its errands.
type ChildReport struct {
	Title, Status, Message string
}

// GoalErrand is one errand a goal started, as the goal's planner sees it.
type GoalErrand struct {
	Title, State string // plan state (draft, launched, cancelled, failed, expired) or, once launched, the run's
	Calls        bool   // it has a phone call step
	CreatedAt    time.Time
}

func (s *Service) tellGoal(ctx context.Context, goalID, hh string, r ChildReport) {
	if goalID != "" && s.GoalChild != nil {
		s.GoalChild(context.WithoutCancel(ctx), goalID, hh, r)
	}
}

// GoalErrands lists the errands a goal started since a time, newest first.
func (s *Service) GoalErrands(ctx context.Context, hh, goalID string, since time.Time) ([]GoalErrand, error) {
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT COALESCE(NULLIF(p.summary, ''), p.goal), COALESCE(w.state, p.state),
		p.steps, p.created_at FROM cc_errand_plans p LEFT JOIN cc_workflows w ON w.id = p.workflow_id
		WHERE p.household_id = ? AND p.goal_id = ? AND p.created_at >= ? ORDER BY p.created_at DESC`, hh, goalID, dbTime(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GoalErrand
	for rows.Next() {
		var e GoalErrand
		var steps, at string
		if err := rows.Scan(&e.Title, &e.State, &steps, &at); err != nil {
			return nil, err
		}
		for _, st := range parseSteps(steps) {
			e.Calls = e.Calls || st.Command == cmdPhone
		}
		e.CreatedAt, _ = time.Parse("2006-01-02T15:04:05.000Z", at)
		out = append(out, e)
	}
	return out, rows.Err()
}

// WithoutCalls is the menu without phone calls: a goal out of call budget plans without them.
func WithoutCalls(menu []MenuEntry) []MenuEntry {
	var out []MenuEntry
	for _, e := range menu {
		if e.Command != cmdPhone {
			out = append(out, e)
		}
	}
	return out
}
