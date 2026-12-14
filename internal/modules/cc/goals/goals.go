// Package goals stores the household's goals (cc_goals; docs/autonomy/PLAN.md §3,
// ALWAYS-ON.md G4): long work a member gives Jarvis that wakes itself, takes one small step and
// sets its next wake. The cc module owns the wake loop, the tools and the posts.
package goals

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/db"
)

const (
	StateActive = "active"
	StatePaused = "paused"
	StateDone   = "done"

	// Entry kinds in a goal's progress log.
	EntryNote   = "note"   // the planner's own note: what it learned or decided
	EntryUpdate = "update" // posted to the member's thread
	EntryAsk    = "ask"    // a question posted to the member
	EntryMember = "member" // what the member told Jarvis about the goal
	EntryEnd    = "end"    // how it ended
	EntryErrand = "errand" // an errand it started (the task)
	EntryWatch  = "watch"  // a watch it set (what it watches)
	EntryResult = "result" // what one of its errands or watches reported
	EntryWeek   = "week"   // the weekly summary card it sent

	DefaultErrandsPerWeek = 5 // decision 2026-12-14-goals item 3
	RenewAfter            = 30 * 24 * time.Hour
	MaxLog                = 100 // entries kept; the oldest go first

	maxTitle     = 120
	maxObjective = 2000
	maxEntry     = 1000
)

const timeFormat = "2006-01-02T15:04:05.000Z"

// Goal is one row of cc_goals.
type Goal struct {
	ID, HouseholdID string
	UserID          int64
	Title           string
	Objective       string
	Deadline        *time.Time
	State           string
	ErrandsPerWeek  int
	CallsAllowed    int
	NextWakeAt      *time.Time
	RenewAt         *time.Time // a goal with no deadline asks whether to keep going then
	AskedAt         *time.Time // when that was asked; unanswered for long, the goal pauses
	Progress        []Entry
	Outcome         string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// Entry is one line of a goal's timeline.
type Entry struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
	Text string    `json:"text"`
}

// Validate checks what a member or the model can set.
func (g Goal) Validate() error {
	switch {
	case strings.TrimSpace(g.HouseholdID) == "" || g.UserID == 0:
		return errors.New("a goal needs a household and its member")
	case strings.TrimSpace(g.Title) == "":
		return errors.New("a goal needs a title")
	case strings.TrimSpace(g.Objective) == "":
		return errors.New("a goal needs an objective")
	case len([]rune(g.Title)) > maxTitle:
		return fmt.Errorf("a goal's title is at most %d characters", maxTitle)
	case len([]rune(g.Objective)) > maxObjective:
		return fmt.Errorf("a goal's objective is at most %d characters", maxObjective)
	case g.ErrandsPerWeek < 0 || g.ErrandsPerWeek > 50:
		return errors.New("errands per week is 0 to 50")
	case g.CallsAllowed < 0 || g.CallsAllowed > 20:
		return errors.New("phone calls allowed is 0 to 20")
	}
	return nil
}

// Live reports whether the goal is still going (active or paused).
func (g Goal) Live() bool { return g.State == StateActive || g.State == StatePaused }

// Store is the household's goals.
type Store struct {
	DB  *db.DB
	Now func() time.Time
}

func (s *Store) now() time.Time {
	if s.Now == nil {
		return time.Now().UTC().Truncate(time.Millisecond)
	}
	return s.Now().UTC().Truncate(time.Millisecond)
}

const columns = `id, household_id, user_id, title, objective, deadline, state, errands_per_week, calls_allowed,
	next_wake_at, renew_at, asked_at, progress, outcome, created_at, updated_at`

// Create validates and stores a new, active goal with an empty log. It fills the id, and
// RenewAt for a goal with no deadline. The caller sets the budget (DefaultErrandsPerWeek).
func (s *Store) Create(ctx context.Context, g Goal) (Goal, error) {
	if err := g.Validate(); err != nil {
		return Goal{}, err
	}
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return Goal{}, err
	}
	now := s.now()
	g.ID = "gl_" + hex.EncodeToString(b)
	g.State, g.CreatedAt, g.UpdatedAt, g.Progress = StateActive, now, now, nil
	if g.Deadline == nil {
		r := now.Add(RenewAfter)
		g.RenewAt = &r
	}
	_, err := s.DB.Write.ExecContext(ctx, `INSERT INTO cc_goals
		(id, household_id, user_id, title, objective, deadline, state, errands_per_week, calls_allowed,
		 next_wake_at, renew_at, asked_at, progress, outcome, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, '[]', '', ?, ?)`,
		g.ID, g.HouseholdID, g.UserID, g.Title, g.Objective, optTime(g.Deadline), g.State, g.ErrandsPerWeek,
		g.CallsAllowed, optTime(g.NextWakeAt), optTime(g.RenewAt), fmtTime(now), fmtTime(now))
	if err != nil {
		return Goal{}, err
	}
	return g, nil
}

// Save stores a goal's changeable fields (not its log: Append adds to that). false when the
// household has no such goal.
func (s *Store) Save(ctx context.Context, g Goal) (bool, error) {
	if err := g.Validate(); err != nil {
		return false, err
	}
	if err := checkState(g.State); err != nil {
		return false, err
	}
	res, err := s.DB.Write.ExecContext(ctx, `UPDATE cc_goals SET title = ?, objective = ?, deadline = ?, state = ?,
		errands_per_week = ?, calls_allowed = ?, next_wake_at = ?, renew_at = ?, asked_at = ?, outcome = ?, updated_at = ?
		WHERE household_id = ? AND id = ?`,
		g.Title, g.Objective, optTime(g.Deadline), g.State, g.ErrandsPerWeek, g.CallsAllowed, optTime(g.NextWakeAt),
		optTime(g.RenewAt), optTime(g.AskedAt), g.Outcome, fmtTime(s.now()), g.HouseholdID, g.ID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// Append adds one entry to the goal's log (at now), dropping the oldest past MaxLog. Empty
// text adds nothing.
func (s *Store) Append(ctx context.Context, hh, id, kind, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if r := []rune(text); len(r) > maxEntry {
		text = string(r[:maxEntry]) + "…"
	}
	now := s.now()
	e, err := json.Marshal(Entry{At: now, Kind: kind, Text: text})
	if err != nil {
		return err
	}
	_, err = s.DB.Write.ExecContext(ctx, `UPDATE cc_goals SET progress = json_insert(
		CASE WHEN json_array_length(progress) >= ? THEN json_remove(progress, '$[0]') ELSE progress END,
		'$[#]', json(?)), updated_at = ? WHERE household_id = ? AND id = ?`,
		MaxLog, string(e), fmtTime(now), hh, id)
	return err
}

// SetWake stores when an active goal next wakes (nil: none); false when it is not active, so a
// wake never undoes a pause or a stop made while it ran.
func (s *Store) SetWake(ctx context.Context, hh, id string, at *time.Time) (bool, error) {
	res, err := s.DB.Write.ExecContext(ctx, `UPDATE cc_goals SET next_wake_at = ?, updated_at = ?
		WHERE household_id = ? AND id = ? AND state = 'active'`, optTime(at), fmtTime(s.now()), hh, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SetState moves the household's goal to state; false when there is no such goal.
func (s *Store) SetState(ctx context.Context, hh, id, state string) (bool, error) {
	if err := checkState(state); err != nil {
		return false, err
	}
	res, err := s.DB.Write.ExecContext(ctx, `UPDATE cc_goals SET state = ?, updated_at = ?
		WHERE household_id = ? AND id = ?`, state, fmtTime(s.now()), hh, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// Get returns the household's goal, or nil, nil when it is missing or another household's.
func (s *Store) Get(ctx context.Context, hh, id string) (*Goal, error) {
	gs, err := s.query(ctx, `SELECT `+columns+` FROM cc_goals WHERE household_id = ? AND id = ?`, hh, id)
	if err != nil || len(gs) == 0 {
		return nil, err
	}
	return &gs[0], nil
}

// List returns the household's goals in creation order: one member's when userID is set, in
// the given states when any are given.
func (s *Store) List(ctx context.Context, hh string, userID *int64, states ...string) ([]Goal, error) {
	q := `SELECT ` + columns + ` FROM cc_goals WHERE household_id = ?`
	args := []any{hh}
	if userID != nil {
		q += ` AND user_id = ?`
		args = append(args, *userID)
	}
	if len(states) > 0 {
		q += ` AND state IN (?` + strings.Repeat(", ?", len(states)-1) + `)`
		for _, st := range states {
			args = append(args, st)
		}
	}
	return s.query(ctx, q+` ORDER BY created_at, id`, args...)
}

// Active is every household's active goals (startup re-arms their wakes).
func (s *Store) Active(ctx context.Context) ([]Goal, error) {
	return s.query(ctx, `SELECT `+columns+` FROM cc_goals WHERE state = 'active' ORDER BY created_at, id`)
}

// CountLive counts the member's active and paused goals.
func (s *Store) CountLive(ctx context.Context, hh string, userID int64) (int, error) {
	var n int
	err := s.DB.Read.QueryRowContext(ctx, `SELECT COUNT(*) FROM cc_goals
		WHERE household_id = ? AND user_id = ? AND state IN ('active', 'paused')`, hh, userID).Scan(&n)
	return n, err
}

// PurgeUser deletes the user's goals inside the caller's account-deletion transaction (D20).
func (s *Store) PurgeUser(ctx context.Context, tx *sql.Tx, userID int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM cc_goals WHERE user_id = ?`, userID)
	return err
}

func checkState(state string) error {
	switch state {
	case StateActive, StatePaused, StateDone:
		return nil
	}
	return fmt.Errorf("unknown goal state %q", state)
}

func (s *Store) query(ctx context.Context, q string, args ...any) ([]Goal, error) {
	rows, err := s.DB.Read.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Goal
	for rows.Next() {
		var (
			g                            Goal
			deadline, wake, renew, asked sql.NullString
			progress, ca, ua             string
		)
		if err := rows.Scan(&g.ID, &g.HouseholdID, &g.UserID, &g.Title, &g.Objective, &deadline, &g.State,
			&g.ErrandsPerWeek, &g.CallsAllowed, &wake, &renew, &asked, &progress, &g.Outcome, &ca, &ua); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(progress), &g.Progress); err != nil {
			return nil, fmt.Errorf("goal %s: progress: %w", g.ID, err)
		}
		if g.CreatedAt, err = time.Parse(timeFormat, ca); err != nil {
			return nil, err
		}
		if g.UpdatedAt, err = time.Parse(timeFormat, ua); err != nil {
			return nil, err
		}
		for _, t := range []struct {
			src sql.NullString
			dst **time.Time
		}{{deadline, &g.Deadline}, {wake, &g.NextWakeAt}, {renew, &g.RenewAt}, {asked, &g.AskedAt}} {
			if !t.src.Valid {
				continue
			}
			v, err := time.Parse(timeFormat, t.src.String)
			if err != nil {
				return nil, fmt.Errorf("goal %s: bad time: %w", g.ID, err)
			}
			*t.dst = &v
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func fmtTime(t time.Time) string { return t.UTC().Format(timeFormat) }

func optTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return fmtTime(*t)
}
