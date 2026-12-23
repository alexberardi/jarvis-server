package errands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/policy"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
	"github.com/alexberardi/jarvis-server/internal/platform/queue"
)

// Planning: goal → draft row → plan card (§3.2), as a durable queue job so the card the voice
// ack promised survives a restart (D27; legacy lost the detached asyncio task).

// Job types.
const (
	JobPlan     = "cc.errand.plan"
	JobResume   = "cc.errand.resume"
	JobReplan   = "cc.errand.replan"
	JobDeadline = "cc.errand.deadline"
	JobExpire   = "cc.errand.expire"
)

// ErrDisabled is returned when errands.enabled is off for the household.
var ErrDisabled = errors.New("errands: disabled for this household")

// ErrUnavailable is returned when the runner has no queue or database.
var ErrUnavailable = errors.New("errands: unavailable")

// DraftRequest is one planning request (draft_errand_plan_detached's arguments).
type DraftRequest struct {
	HouseholdID string
	NodeID      string
	UserID      *int64
	Goal        string
	// Menu is the menu built from the live conversation; nil re-sources it from the node.
	Menu []MenuEntry
	// TurnAt is when the user asked for it on NodeID (a live turn); zero when nobody did (a
	// schedule fired it). A desktop computer task runs on its own only right after a turn on
	// that computer (attended, C9).
	TurnAt time.Time
	// Live: the user asked by voice at NodeID, a computer (user, 2026-11-13). Work in an app
	// (a note, a document) is then done in the app's window while they watch, at once, and not
	// written to a file behind a plan card; a request typed in chat keeps the plan card. Only
	// while the turn is recent and that computer has computer control on (attended).
	Live bool
	// GoalID is the goal that asked for it (cc_goals.id): the plan and its run report back to it.
	GoalID string
	// ScheduleID is the schedule that fired it, or the new standing task being set up: its
	// rules decide the plan (standing tasks).
	ScheduleID string
	// SetupEvery, when set, makes this a standing task's setup draft: the plan is shown with
	// "Run this <SetupEvery>" and never runs now.
	SetupEvery string
	// Skill is the member's skill it runs (S6): its steps carry the skill's policy scope.
	Skill *SkillScope
}

// SkillScope is the skill a plan runs: ID is cc_skills.id, MaySend its "may send to others"
// (only ever set for the skill's owner), UserID the member it runs as.
type SkillScope struct {
	ID      string `json:"id"`
	MaySend bool   `json:"may_send,omitempty"`
	UserID  int64  `json:"user_id,omitempty"`
}

// scope is the skill's inline policy scope (S6): allow, except what policy.skillCovers leaves out.
func (k *SkillScope) scope() *policy.Scope {
	if k == nil || k.ID == "" {
		return nil
	}
	return &policy.Scope{Kind: policy.ScopeSkill, ID: k.ID, Effect: policy.Allow, MaySend: k.MaySend}
}

type planJob struct {
	HouseholdID string          `json:"household_id"`
	NodeID      string          `json:"node_id"`
	UserID      *int64          `json:"user_id"`
	Goal        string          `json:"goal"`
	Menu        json.RawMessage `json:"menu,omitempty"`
	TurnAt      time.Time       `json:"turn_at,omitzero"`
	Live        bool            `json:"live,omitempty"`
	GoalID      string          `json:"goal_id,omitempty"`
	ScheduleID  string          `json:"schedule_id,omitempty"`
	SetupEvery  string          `json:"setup_every,omitempty"`
	Skill       *SkillScope     `json:"skill,omitempty"`
}

func planDedupPrefix(uid *int64) string {
	if uid == nil {
		return JobPlan + ":0:"
	}
	return JobPlan + ":" + strconv.FormatInt(*uid, 10) + ":"
}

func menuJSON(menu []MenuEntry) json.RawMessage {
	if len(menu) == 0 {
		return nil
	}
	list := make([]any, len(menu))
	for i, c := range menu {
		o := pyjson.NewObject()
		o.Set("command", c.Command)
		o.Set("description", c.Description)
		args := c.Args
		if args == nil {
			args = pyjson.NewObject()
		}
		o.Set("args", args)
		o.Set("is_risky", c.IsRisky)
		if c.RunWithoutConfirmation {
			o.Set("run_without_confirmation", true)
		}
		list[i] = o
	}
	return json.RawMessage(pyjson.Compact(list))
}

func menuFromJSON(raw json.RawMessage) []MenuEntry {
	if len(raw) == 0 {
		return nil
	}
	v, err := pyjson.Loads(string(raw))
	if err != nil {
		return nil
	}
	list, _ := v.([]any)
	var out []MenuEntry
	for _, e := range list {
		o, ok := e.(*pyjson.Object)
		if !ok {
			continue
		}
		args := objObj(o, "args")
		if args == nil {
			args = pyjson.NewObject()
		}
		out = append(out, MenuEntry{Command: objStr(o, "command"), Description: objStr(o, "description"),
			Args: args, IsRisky: objTruthy(o, "is_risky"), RunWithoutConfirmation: objTruthy(o, "run_without_confirmation")})
	}
	return out
}

// DraftErrand queues the planning of a goal (run_errand, and doc 08's schedule fire). The plan
// card — or an honest couldn't-plan card — follows from the job.
func (s *Service) DraftErrand(ctx context.Context, r DraftRequest) error {
	if !s.Available() {
		return ErrUnavailable
	}
	if !s.Enabled(ctx, r.HouseholdID) {
		return ErrDisabled
	}
	payload, err := json.Marshal(planJob{HouseholdID: r.HouseholdID, NodeID: r.NodeID, UserID: r.UserID,
		Goal: r.Goal, Menu: menuJSON(r.Menu), TurnAt: r.TurnAt, Live: r.Live, GoalID: r.GoalID,
		ScheduleID: r.ScheduleID, SetupEvery: r.SetupEvery, Skill: r.Skill})
	if err != nil {
		return err
	}
	_, err = s.Queue.Enqueue(ctx, JobPlan, payload, queue.Options{DedupKey: planDedupPrefix(r.UserID) + hexID("")})
	return err
}

// resolveNodeMenu is _resolve_node_menu: the node's live commands (report_tools round trip)
// ∪ the enabled server tools; nil when nothing is available (the planner then uses its
// fallback menu).
func (s *Service) resolveNodeMenu(ctx context.Context, nodeID, hh string, uid *int64) []MenuEntry {
	var available []*pyjson.Object
	if s.Nodes != nil && nodeID != "" {
		if cmds, ok := s.Nodes.ReportCommands(ctx, nodeID, s.MenuTimeout); ok {
			available = cmds
		} else {
			s.log().Warn("errands: couldn't fetch node commands; server tools only", "node", nodeID)
		}
	}
	return s.FullMenu(ctx, available, hh, uid)
}

// CreatePlan is create_errand_plan: plan, persist the DRAFT, post its card. A planning failure
// wraps ErrPlan (rephrase); anything else is infra.
func (s *Service) CreatePlan(ctx context.Context, r DraftRequest) (*planRow, error) {
	menu := r.Menu
	if menu == nil {
		menu = s.resolveNodeMenu(ctx, r.NodeID, r.HouseholdID, r.UserID)
	}
	// Asked by voice at a computer a moment ago: work in an app is done in its window.
	live := r.Live && menuHas(menu, cmdComputer) && s.attended(ctx, r)
	if live {
		menu = liveMenu(menu)
	}
	plan, err := s.planErrand(ctx, r.Goal, menu, live)
	if err != nil {
		return nil, err
	}
	if r.Skill != nil && s.SkillLive != nil && !s.SkillLive(ctx, r.HouseholdID, r.Skill.ID, r.Skill.UserID) {
		r.Skill = nil // deleted or unshared since it was asked for: no sign-off, the plan asks
	}
	markWatched(plan.Steps, !r.TurnAt.IsZero())
	row := &planRow{ID: hexID("pl_"), HouseholdID: r.HouseholdID, UserID: r.UserID, NodeID: r.NodeID,
		Goal: r.Goal, Summary: plan.Summary, Steps: plan.Steps, GoalID: r.GoalID, ScheduleID: r.ScheduleID,
		Skill: r.Skill}
	sched := ""
	if r.ScheduleID != "" && s.standing(ctx, r.HouseholdID) {
		if r.SetupEvery != "" {
			return s.postSetupCard(ctx, row, r.SetupEvery)
		}
		sched = r.ScheduleID
	}
	// Checkpoint 1 (autonomy PLAN §1): with autonomy on, the household's rules decide the plan;
	// a standing task's own rules decide its runs either way.
	var asked *policy.Event
	autonomous := s.autonomous(ctx, r.HouseholdID)
	// A skill run is the member's sign-off (S6): its plan is decided like an autonomous one
	// even with autonomy off, under the skill's scope.
	decided := autonomous || sched != "" || (r.Skill.scope() != nil && s.Policy != nil)
	var verdicts []policy.Verdict
	if decided {
		verdicts = s.decideSteps(ctx, r.HouseholdID, sched, plan.Steps, policy.SourceErrandPlan, r.Goal, r.Skill)
		for _, v := range verdicts {
			if v.Effect == policy.Block {
				return s.blockPlan(ctx, row, verdicts)
			}
		}
	}
	desktop := s.hasDesktopReplay(ctx, r.HouseholdID, r.UserID, plan.Steps)
	if isComputerPlan(plan.Steps) && !desktop {
		// A desktop task runs on its own only when attended (C9), below.
		return s.startComputerPlan(ctx, row)
	}
	if live && !autonomous && isComputerPlan(plan.Steps) {
		// No rules decide plans here (autonomy off): the user asked for it aloud at this
		// computer and is watching. The task's own actions still go through the household's
		// rules, and a risky moment still asks (C2, C8).
		return s.autorunPlan(ctx, row, "asked for by voice at this computer")
	}
	if decided {
		maxSteps := maxAutorunSteps
		switch {
		case sched != "":
			maxSteps = standingMaxSteps
		case r.Skill != nil:
			maxSteps = maxSkillSteps
		}
		ok, reason := autorunEligible(plan.Steps, verdicts, maxSteps)
		if ok && desktop && !s.attended(ctx, r) {
			ok, reason = false, "a desktop task runs on its own only when you ask for it at that computer"
		}
		if ok {
			why := "every step is allowed by the household's rules"
			switch {
			case sched != "":
				why = "every step is allowed by this standing task's approval"
			case r.Skill != nil:
				why = "the member's skill covers every step"
			}
			return s.autorunPlan(ctx, row, why)
		}
		if sched != "" {
			row.NewSince, row.Held = newSince(plan.Steps, verdicts)
		}
		asked = &policy.Event{Effect: policy.Ask, Outcome: policy.OutcomeAsked, Reason: reason}
		for i, v := range verdicts {
			if v.Effect != policy.Allow {
				asked.Tool, asked.Reason, asked.RuleID = strings.TrimSpace(plan.Steps[i].Command), v.Reason, ruleID(v)
				break
			}
		}
	}
	if err := s.insertPlan(ctx, row); err != nil {
		return nil, err
	}
	if asked != nil {
		asked.HouseholdID, asked.UserID, asked.Source, asked.SourceID = row.HouseholdID, row.UserID, policy.SourceErrandPlan, row.ID
		s.record(ctx, *asked)
	}
	if id := s.postPlanCard(ctx, row); id != "" && id != row.InboxItemID {
		row.InboxItemID = id
		s.setPlanInbox(ctx, row.ID, id)
	}
	s.enqueueExpire(ctx, row)
	s.log().Info("errands: plan drafted", "plan", row.ID, "household", r.HouseholdID, "node", r.NodeID, "steps", len(row.Steps), "plan_steps", stepNames(row.Steps))
	return row, nil
}

func ruleID(v policy.Verdict) *int64 {
	if v.Rule == nil {
		return nil
	}
	id := v.Rule.ID
	return &id
}

// blockPlan stores a plan a household rule blocks as cancelled and says so on a card.
func (s *Service) blockPlan(ctx context.Context, p *planRow, verdicts []policy.Verdict) (*planRow, error) {
	if err := s.insertPlan(ctx, p); err != nil {
		return nil, err
	}
	if _, err := s.DB.Write.ExecContext(ctx, `UPDATE cc_errand_plans SET state = 'cancelled', error = 'blocked by a household rule',
		updated_at = ? WHERE id = ?`, dbTime(s.now()), p.ID); err != nil {
		return nil, err
	}
	p.State = "cancelled"
	summary := firstNonEmpty(p.Summary, p.Goal)
	var lines []string
	for i, v := range verdicts {
		if v.Effect != policy.Block {
			continue
		}
		st := p.Steps[i]
		cmd := strings.TrimSpace(st.Command)
		line := "- " + firstNonEmpty(st.Label, cmd) + " (" + cmd + ")"
		if v.Rule != nil && v.Rule.Note != "" {
			line += ": " + v.Rule.Note
		}
		lines = append(lines, line)
		s.record(ctx, policy.Event{HouseholdID: p.HouseholdID, UserID: p.UserID, Source: policy.SourceErrandPlan, SourceID: p.ID,
			Tool: cmd, Effect: policy.Block, Outcome: policy.OutcomeBlocked, RuleID: ruleID(v), Reason: v.Reason})
	}
	if s.Cards != nil {
		s.Cards.Post(ctx, Card{
			HouseholdID: p.HouseholdID, UserID: p.UserID, Title: "🚫 Errand blocked: " + summary,
			Summary: "Your household's rules block this errand.", Category: planCategory,
			Body: "I didn't run this errand because your household's rules block:\n\n" + strings.Join(lines, "\n") +
				"\n\nA household admin can change the rules.",
			Metadata: map[string]any{"household_id": p.HouseholdID, "plan_id": p.ID, "state": "blocked",
				"steps": stepsOrEmpty(p.Steps)},
			Push: true, TargetType: targetType(p.UserID),
		})
	}
	s.log().Info("errands: plan blocked by a household rule", "plan", p.ID, "household", p.HouseholdID)
	return p, nil
}

// autorunPlan launches a plan the household's rules allow at once, reporting on a "Ran on its
// own" card (through the attention gate, which may withhold it; the run goes ahead either way).
func (s *Service) autorunPlan(ctx context.Context, p *planRow, reason string) (*planRow, error) {
	if err := s.insertPlan(ctx, p); err != nil {
		return nil, err
	}
	wfID := hexID("wf_")
	w := &workflowRow{ID: wfID, Kind: KindAutorun, HouseholdID: p.HouseholdID, UserID: p.UserID, NodeID: p.NodeID,
		Goal: firstNonEmpty(p.Goal, p.Summary), Title: firstNonEmpty(p.Summary, p.Goal), Steps: p.Steps, Revision: 1}
	rc := s.ranCard(ctx, w, nil, "running")
	rc.PlanID = p.ID
	cardID := ""
	if s.Cards != nil {
		card := s.ranCardOf(w, rc, "")
		card.Gated, card.DedupeKey = true, "autorun:"+wfID
		cardID = s.Cards.Post(ctx, card)
	}
	// The plan carries its card before the run can start: launch may run the first step at once,
	// and anything reading the plan meanwhile (a Stop tap, the app) must find the card.
	if cardID != "" {
		p.InboxItemID = cardID
		s.setPlanInbox(ctx, p.ID, cardID)
	}
	cmds := make([]any, 0, len(p.Steps))
	for _, st := range p.Steps {
		cmds = append(cmds, strings.TrimSpace(st.Command))
	}
	raced, err := s.launch(ctx, p, wfID, KindAutorun, cardID, &policy.Event{HouseholdID: p.HouseholdID, UserID: p.UserID,
		Source: policy.SourceErrandPlan, SourceID: p.ID, Effect: policy.Allow, Outcome: policy.OutcomeLaunched,
		Reason: reason, Detail: map[string]any{"workflow_id": wfID, "steps": cmds}})
	if err != nil {
		w.InboxItemID = cardID
		rc.State = "failed"
		s.putRanCard(ctx, w, rc, "I couldn't start that errand.")
		return nil, err
	}
	if raced {
		return p, nil
	}
	p.State, p.WorkflowID = "launched", wfID
	s.log().Info("errands: plan autorun", "plan", p.ID, "workflow", wfID, "household", p.HouseholdID, "steps", len(p.Steps))
	return p, nil
}

// computerPlanCommands are the steps of a computer errand: computer tasks, taught workflows'
// replays, the computer's file tools and the replan checkpoint between them.
var computerPlanCommands = map[string]bool{cmdComputer: true, cmdRunWorkflow: true, cmdReadFile: true, cmdWriteSheet: true, cmdWriteDoc: true, cmdReplan: true}

// isComputerPlan reports whether steps are a computer errand: at least one computer task or
// replay, and nothing but computerPlanCommands, none risky.
func isComputerPlan(steps []Step) bool {
	computer := false
	for _, st := range steps {
		cmd := strings.TrimSpace(st.Command)
		if !computerPlanCommands[cmd] || st.IsRisky {
			return false
		}
		computer = computer || isComputerStep(cmd)
	}
	return computer
}

// startComputerPlan runs a computer errand at once, without a plan card (user, 2026-10-20): the
// computer task asks for what it needs itself (the checkout confirmation, a question), through
// the household's rules whatever started it, and its progress card reports the run.
func (s *Service) startComputerPlan(ctx context.Context, p *planRow) (*planRow, error) {
	if err := s.insertPlan(ctx, p); err != nil {
		return nil, err
	}
	wfID := hexID("wf_")
	raced, err := s.launch(ctx, p, wfID, "errand", "", nil)
	if err != nil || raced {
		return p, err
	}
	p.State, p.WorkflowID = "launched", wfID
	s.log().Info("errands: computer errand started", "plan", p.ID, "workflow", wfID, "household", p.HouseholdID, "steps", len(p.Steps))
	return p, nil
}

type expireJob struct {
	PlanID      string `json:"plan_id"`
	HouseholdID string `json:"household_id"`
}

func (s *Service) enqueueExpire(ctx context.Context, p *planRow) {
	b, _ := json.Marshal(expireJob{PlanID: p.ID, HouseholdID: p.HouseholdID})
	if _, err := s.Queue.Enqueue(ctx, JobExpire, b, queue.Options{
		DedupKey: JobExpire + ":" + p.ID, RunAt: s.now().Add(s.DraftTTL),
	}); err != nil && !errors.Is(err, queue.ErrDuplicate) {
		s.log().Warn("errands: schedule draft expiry", "plan", p.ID, "err", err)
	}
}

// runPlanJob drafts one plan. Never-vanish: any failure posts a couldn't-plan card.
func (s *Service) runPlanJob(ctx context.Context, job queue.Job) ([]byte, error) {
	var r planJob
	if err := json.Unmarshal(job.Payload, &r); err != nil {
		return nil, queue.Permanent(err)
	}
	_, err := s.CreatePlan(ctx, DraftRequest{HouseholdID: r.HouseholdID, NodeID: r.NodeID, UserID: r.UserID,
		Goal: r.Goal, Menu: menuFromJSON(r.Menu), TurnAt: r.TurnAt, Live: r.Live, GoalID: r.GoalID,
		ScheduleID: r.ScheduleID, SetupEvery: r.SetupEvery, Skill: r.Skill})
	switch {
	case err == nil:
	case ctx.Err() != nil:
		return nil, err // shutting down: the queue retries it after the restart
	case errors.Is(err, ErrPlan):
		s.log().Info("errands: no usable plan", "goal", r.Goal, "err", err)
		s.tellGoal(ctx, r.GoalID, r.HouseholdID, ChildReport{Title: r.Goal, Status: "failed", Message: "couldn't be planned"})
		s.postCouldntPlanCard(context.WithoutCancel(ctx), r.HouseholdID, r.UserID,
			fmt.Sprintf(`I couldn't turn "%s" into a plan I can run.`, r.Goal),
			fmt.Sprintf(`I couldn't turn "%s" into a plan I can run — try rephrasing it.`, r.Goal))
	default:
		s.log().Error("errands: draft failed", "goal", r.Goal, "err", err)
		s.postCouldntPlanCard(context.WithoutCancel(ctx), r.HouseholdID, r.UserID,
			"I hit a snag planning that errand.",
			"I hit a snag putting that errand together — try again in a bit.")
	}
	return nil, nil
}

// runExpireJob is the 24 h draft TTL (D40 09.Q6): a still-draft plan becomes expired and its
// card loses its buttons.
func (s *Service) runExpireJob(ctx context.Context, job queue.Job) ([]byte, error) {
	var r expireJob
	if err := json.Unmarshal(job.Payload, &r); err != nil {
		return nil, queue.Permanent(err)
	}
	res, err := s.DB.Write.ExecContext(ctx, `UPDATE cc_errand_plans SET state = 'expired', updated_at = ?
		WHERE id = ? AND household_id = ? AND state = 'draft'`, dbTime(s.now()), r.PlanID, r.HouseholdID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, nil
	}
	p, err := s.getPlan(ctx, r.PlanID, r.HouseholdID)
	if err == nil && p != nil {
		s.expirePlanCard(ctx, p)
	}
	return nil, nil
}

// markWatched marks a plan's workflow replays as watched when someone asked for the plan just now
// (a live turn), and clears the mark otherwise: a schedule's fire is nobody watching, and the mark
// is never the planning model's to set. An unproven workflow runs only as its owner's watched
// run (taughtStep).
func markWatched(steps []Step, live bool) {
	for i := range steps {
		cmd := strings.TrimSpace(steps[i].Command)
		if cmd != cmdRunWorkflow && !isComputerStep(cmd) {
			continue
		}
		if steps[i].Args == nil {
			if !live {
				continue
			}
			steps[i].Args = pyjson.NewObject()
		}
		if live {
			steps[i].Args.Set(ArgWatched, "yes")
		} else if _, has := steps[i].Args.Get(ArgWatched); has {
			steps[i].Args.Set(ArgWatched, "") // not the model's to set
		}
	}
}
