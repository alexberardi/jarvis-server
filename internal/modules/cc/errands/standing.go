package errands

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/policy"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// Standing tasks (docs/decisions/2026-12-22-standing-tasks.md): a member approves a recurring
// scheduled errand once, on a setup card drafted when the schedule is made, and rules scoped to
// that schedule (policy.ScopeSchedule) let its later runs go without a tap. Risky steps, a
// business counterparty and (unless approved) sending to someone else are never covered
// (policy.scheduleCovers); a step the approval didn't cover asks on the plan card, whose
// "Run, and allow from now on" adds it.

// SettingStanding is the household switch for standing tasks.
const SettingStanding = "errands.standing_tasks"

// standingMaxSteps bounds a standing task's autorun plan (maxAutorunSteps doesn't apply: the
// member approved the plan's tools).
const standingMaxSteps = 10

const (
	CallbackApproveStanding = "approve_standing_task"
	standingTitlePrefix     = "🔁 Standing task: "
)

func standingDefinition() settings.Definition {
	return settings.Definition{Key: SettingStanding, Category: "errands", Screen: settings.ScreenErrands, Type: settings.Bool, Default: true,
		Description: "Let a member approve a repeating scheduled errand once so it runs on its own after that " +
			"(steps they approved only; calls, payments, risky steps and messages to other people still ask). " +
			"Works whether or not errands.autonomous_enabled is on."}
}

// standing reports errands.standing_tasks for a household (off without settings or a policy).
func (s *Service) standing(ctx context.Context, hh string) bool {
	if s.Settings == nil || s.Policy == nil {
		return false
	}
	return s.Settings.Bool(ctx, SettingStanding, settings.Scope{HouseholdID: hh})
}

// scheduleOf is the standing task a run belongs to: the schedule of the plan that launched it,
// when standing tasks are on ("" otherwise).
func (s *Service) scheduleOf(ctx context.Context, hh, workflowID string) string {
	var id sql.NullString
	_ = s.DB.Read.QueryRowContext(ctx, `SELECT schedule_id FROM cc_errand_plans WHERE workflow_id = ?`, workflowID).Scan(&id)
	if id.String == "" || !s.standing(ctx, hh) {
		return ""
	}
	return id.String
}

// decideStep resolves one errand step, in the schedule's scope when it has one (sched ""
// otherwise), else in the skill's (nil otherwise). With errands.autonomous_enabled off only the
// schedule's own rules or the skill's sign-off allow: any other allow asks.
func (s *Service) decideStep(ctx context.Context, hh, sched string, skill *SkillScope, a policy.Action) policy.Verdict {
	switch {
	case sched != "":
		a.Scope = &policy.Scope{Kind: policy.ScopeSchedule, ID: sched}
		a.Self = s.self(ctx, sched)
	case skill.scope() != nil:
		a.Scope = skill.scope()
		if s.UserContacts != nil && skill.UserID != 0 {
			a.Self = s.UserContacts(ctx, skill.UserID)
		}
	}
	v := s.Policy.Decide(ctx, hh, a)
	if v.Effect == policy.Allow && v.Scope != policy.ScopeSchedule && v.Scope != policy.ScopeSkill && !s.autonomous(ctx, hh) {
		why := "only this standing task's approved steps run on their own here"
		if sched == "" {
			why = "only the steps the skill covers run on their own here"
		}
		return policy.Verdict{Effect: policy.Ask, Scope: v.Scope, Reason: why}
	}
	return v
}

// approvable splits a plan's steps into the tools a standing-task approval may cover, and
// whether any step sends to someone else (covered only with "may send to others").
func approvable(steps []Step, others bool, self []string) (tools []string, sends bool) {
	seen := map[string]bool{}
	for _, st := range steps {
		cmd := strings.TrimSpace(st.Command)
		if cmd == "" || controlCommands[cmd] || st.IsRisky || policy.HasBusiness(st.Args) || seen[cmd] {
			continue
		}
		if policy.SendsToOthers(cmd, st.Args, self...) {
			sends = true
			if !others {
				continue
			}
		}
		seen[cmd] = true
		tools = append(tools, cmd)
	}
	return tools, sends
}

// allowForSchedule stores the schedule-scoped allow rules for p's approvable steps.
func (s *Service) allowForSchedule(ctx context.Context, p *planRow, by int64, others bool) error {
	if s.Rules == nil {
		return fmt.Errorf("errands: no rule store")
	}
	tools, _ := approvable(p.Steps, others, s.self(ctx, p.ScheduleID))
	if others {
		tools = append(tools, policy.ToolSendToOthers)
	}
	for _, t := range tools {
		if _, err := s.Rules.PutRule(ctx, policy.Rule{HouseholdID: p.HouseholdID, ScopeKind: policy.ScopeSchedule,
			ScopeID: p.ScheduleID, Tool: t, Effect: policy.Allow, Note: "approved for this standing task", UpdatedBy: &by}); err != nil {
			return err
		}
	}
	return nil
}

// postSetupCard stores a standing task's setup plan as a draft and asks for the one approval.
// Nothing in the plan approvable (every step risky, say): no card, the schedule asks each time.
func (s *Service) postSetupCard(ctx context.Context, p *planRow, every string) (*planRow, error) {
	self := s.self(ctx, p.ScheduleID)
	tools, sends := approvable(p.Steps, false, self)
	summary := firstNonEmpty(p.Summary, p.Goal)
	if len(tools) == 0 && !sends {
		// The tool's reply promised a plan: say why there's nothing to approve.
		s.log().Info("errands: standing task has nothing to approve; it asks each time", "schedule", p.ScheduleID)
		if s.Cards != nil {
			s.Cards.Post(ctx, Card{
				HouseholdID: p.HouseholdID, UserID: p.UserID, Title: standingTitlePrefix + summary, Summary: summary,
				Body: "I'll do this " + every + ", but every step in it needs your OK each time (" + stepLabels(p.Steps) +
					"), so I'll send you the plan to approve before each run.",
				Category: planCategory, Metadata: map[string]any{"household_id": p.HouseholdID, "schedule_id": p.ScheduleID},
				Push: true, TargetType: targetType(p.UserID),
			})
		}
		return p, nil
	}
	if err := s.insertPlan(ctx, p); err != nil {
		return nil, err
	}
	if s.Cards == nil {
		return p, nil
	}
	lines := []string{"I'll do this " + every + ". Here's what each run will do:", ""}
	for i, st := range p.Steps {
		line := fmt.Sprintf("%d. %s", i+1, stepLabel(st))
		cmd := strings.TrimSpace(st.Command)
		switch {
		case controlCommands[cmd]:
		case st.IsRisky || policy.HasBusiness(st.Args):
			line += " (asks every time)"
		case policy.SendsToOthers(cmd, st.Args, self...):
			line += " (sends to someone else: asks every time unless you allow it)"
		}
		lines = append(lines, line)
	}
	lines = append(lines, "", "Approve once and it runs on its own; each run's result comes to you here. "+
		"If a later run needs something new, I'll ask first. Tap **Not now** and I'll ask before each run.")
	ident := func(others bool) map[string]any {
		return map[string]any{"plan_id": p.ID, "revision": p.Revision, "others": others}
	}
	elements := []any{element("approve-standing", "Run this "+every, CallbackApproveStanding, ident(false))}
	if sends {
		elements = append(elements, element("approve-standing-others", "Run this "+every+", sending included",
			CallbackApproveStanding, ident(true)))
	}
	elements = append(elements, element("not-now-standing", "Not now", CallbackDiscard, ident(false)))
	id := s.Cards.Post(ctx, Card{
		HouseholdID: p.HouseholdID, UserID: p.UserID, Title: standingTitlePrefix + summary, Summary: summary,
		Body: strings.Join(lines, "\n"), Category: planCategory,
		Metadata: map[string]any{"household_id": p.HouseholdID, "plan_id": p.ID, "revision": p.Revision,
			"schedule_id": p.ScheduleID, "standing": true, "steps": stepsOrEmpty(p.Steps), "interactive_elements": elements},
		Push: true, TargetType: targetType(p.UserID),
	})
	if id != "" {
		p.InboxItemID = id
		s.setPlanInbox(ctx, p.ID, id)
	}
	s.enqueueExpire(ctx, p)
	s.log().Info("errands: standing task drafted", "plan", p.ID, "schedule", p.ScheduleID, "steps", stepNames(p.Steps))
	return p, nil
}

// ownsPlan reports whether the tapping member may approve for p's schedule (its owner; anyone
// in the household for an ownerless one).
func ownsPlan(p *planRow, uid int64) bool { return p.UserID == nil || *p.UserID == uid }

// handleApproveStanding is the setup card's approval: the schedule's rules are stored and the
// setup plan is done (nothing runs now; the schedule runs it).
func (s *Service) handleApproveStanding(ctx context.Context, c CallbackContext) CallbackResult {
	if !s.Available() || !s.standing(ctx, c.HouseholdID) {
		return fail("Standing tasks are off in this household.")
	}
	p, err := s.getPlan(ctx, dataStr(c.Data, "plan_id"), c.HouseholdID)
	switch {
	case err != nil:
		return fail("Couldn't load the plan.")
	case p == nil || p.ScheduleID == "":
		return fail("Plan not found")
	case !ownsPlan(p, c.UserID):
		return fail("Only the member who set this up can approve it.")
	case p.State != "draft":
		return handled(c.HouseholdID, "This is already "+p.State+".")
	case !revisionsMatch(c.Data["revision"], p.Revision):
		return fail("This plan was updated — open the latest card.")
	}
	others := c.Data["others"] == true
	if err := s.allowForSchedule(ctx, p, c.UserID, others); err != nil {
		s.log().Error("errands: standing task rules", "plan", p.ID, "err", err)
		return fail("I couldn't save that — try again in a bit.")
	}
	now := dbTime(s.now())
	if _, err := s.DB.Write.ExecContext(ctx, `UPDATE cc_errand_plans SET state = 'launched', confirmed_at = ?, updated_at = ?
		WHERE id = ? AND state = 'draft'`, now, now, p.ID); err != nil {
		return fail("I couldn't save that — try again in a bit.")
	}
	s.log().Info("errands: standing task approved", "plan", p.ID, "schedule", p.ScheduleID, "others", others)
	return CallbackResult{Success: true, ContextData: inbox(c.HouseholdID, "🔁 It runs on its own now",
		firstNonEmpty(p.Summary, p.Goal)+": you'll get each result here. Stop or change it in Tasks.")}
}

// newSince is, for a standing task's plan card, the steps its approval doesn't cover, and the
// reasons auto-review held back a step it does cover ("" each when none).
func newSince(steps []Step, verdicts []policy.Verdict) (uncovered, held string) {
	var out, why []string
	for i, st := range steps {
		switch v := verdicts[i]; {
		case v.Effect == policy.Allow:
		case v.Scope == policy.ScopeReview:
			why = append(why, stepLabel(st)+": "+strings.TrimPrefix(v.Reason, "auto-review: "))
		default:
			out = append(out, stepLabel(st))
		}
	}
	return strings.Join(out, ", "), strings.Join(why, "; ")
}

// RedoSetup asks again for a standing task whose goal changed (Tasks' Edit): the old approval
// was for other steps, so the caller dropped it; with standing tasks on, a fresh setup card is
// drafted for the new goal. It reports whether one was.
func (s *Service) RedoSetup(ctx context.Context, r DraftRequest, recurrence string) bool {
	if !s.standing(ctx, r.HouseholdID) || r.UserID == nil || recurrence == "" {
		return false
	}
	r.SetupEvery = friendlyRecurrence(recurrence)
	if err := s.DraftErrand(ctx, r); err != nil {
		s.log().Warn("errands: standing task redo", "schedule", r.ScheduleID, "err", err)
		return false
	}
	return true
}

func stepLabels(steps []Step) string {
	out := make([]string, len(steps))
	for i, st := range steps {
		out[i] = stepLabel(st)
	}
	return strings.Join(out, ", ")
}

func (s *Service) self(ctx context.Context, sched string) []string {
	if s.SelfContacts == nil || sched == "" {
		return nil
	}
	return s.SelfContacts(ctx, sched)
}
