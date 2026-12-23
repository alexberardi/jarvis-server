package errands

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/dates"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/parse"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/servertools"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
)

// The voice server tools (docs/cc/09 §2): run_errand, schedule_errand, list_scheduled_errands.
// Definitions are the legacy bytes. Errands are household broadcasts when the speaker is
// unknown (legacy; D21 leaves approvals untightened), so none of them refuses an unknown
// speaker; a known speaker gets user-targeted cards.

// ToolNames are the errand tools errands.enabled gates (D40 09.Q12).
var ToolNames = []string{"run_errand", "schedule_errand", "list_scheduled_errands"}

// CommandsFunc returns the conversation's merged available commands (the node's menu source).
type CommandsFunc func(conversationID string) []*pyjson.Object

func errObj(code, msg string) *pyjson.Object { return servertools.Obj("error", code, "message", msg) }

func speakerPtr(t servertools.Turn) *int64 {
	if !t.Speaker.Known() {
		return nil
	}
	id := t.Speaker.UserID
	return &id
}

func disabledResult() *pyjson.Object {
	return errObj("errands_disabled", "Errands are turned off for this household.")
}

// RunErrandTool is run_errand: queue the planning job and speak the ack.
type RunErrandTool struct {
	Svc      func() *Service
	Commands CommandsFunc
	// ComputerOff, when set, says why goal can't run in the household: it needs a computer and
	// none has computer control on (COMPUTER-CONTROL.md C11). "" lets it through.
	ComputerOff func(ctx context.Context, householdID string, userID *int64, goal string) string
	// NeedsComputer, when set, says whether goal is a task on a computer: with computer_task on
	// the menu, such an errand starts at once (startComputerPlan) and the ack says so.
	NeedsComputer func(goal string) bool
	// MeansOpenPage, when set, says whether words mean the page open in the user's browser
	// ("this page"): the goal of such a request keeps no address the user didn't give.
	MeansOpenPage func(s string) bool
}

// hintEchoRE is a turn hint the model copied into the goal ("… save it as Velmora. [computer
// control: on.]"): the goal then ended on "on" and read as cut off (Gemma 4 26B, 2026-11-14).
var hintEchoRE = regexp.MustCompile(`\s*\[[a-z][a-z ]*:[^\]]*\]`)

var goalURLRE = regexp.MustCompile(`https?://\S+`)

// relayedGoal is the model's goal for run_errand without what it added to the user's request:
// a turn hint it echoed, and, when the user meant the page they have open and gave no address,
// an address it made up ("Summarize this wiki page" became "…: https://en.wikipedia.org/wiki/
// Velmora", a page that doesn't exist; the document step fetched it and got a 404, Gemma 4 26B,
// 2026-11-14). The server reads the open page itself; the model only has to pass the words on.
func (t *RunErrandTool) relayedGoal(goal, utterance string) string {
	goal = strings.TrimSpace(hintEchoRE.ReplaceAllString(goal, ""))
	if t.MeansOpenPage == nil || !t.MeansOpenPage(utterance) || strings.Contains(utterance, "://") {
		return goal
	}
	if cleaned := goalURLRE.ReplaceAllString(goal, ""); cleaned != goal {
		goal = strings.TrimRight(strings.Join(strings.Fields(cleaned), " "), " :;,-(")
	}
	return goal
}

// cutOffRE is a goal STT clipped mid-sentence: a trailing ellipsis, or one ending on a word
// that can't end a request ("start the…" became an errand plan pushed to the phone).
var cutOffRE = regexp.MustCompile(`(?i)(\.\.\.|…|\b(the|a|an|to|and|or|of|for|with|my|on|in|at))\W*$`)

func cutOffGoal(goal string) bool { return cutOffRE.MatchString(goal) }

// computerAck is run_errand's ack for a computer errand. It is said before the plan exists, so
// it is true either way (on a computer or in Jarvis's own browser): a browser-only plan runs
// without a plan card, one that mixes in other commands or a desktop task still posts one.
const computerAck = "On it — I'll do that and check with you on your phone before " +
	"anything that needs your OK. If it needs more than the browser, I'll send you the plan to review first."

// liveAck is run_errand's ack for a request spoken at a computer with computer control on: work
// in an app starts in its window at once (DraftRequest.Live). True whatever the plan turns out
// to be: anything else still sends its plan.
const liveAck = "On it. If it's something in an app, I'll do it on your screen now: say stop or take the mouse " +
	"any time. Anything else, I'll send you the plan first."

func (*RunErrandTool) Name() string { return "run_errand" }

func (*RunErrandTool) Definition() *pyjson.Object { return servertools.LegacyDefinition("run_errand") }

func (t *RunErrandTool) Execute(ctx context.Context, call servertools.Call, turn servertools.Turn) (any, error) {
	goal := t.relayedGoal(parse.PyStrip(call.Str("goal")), turn.Utterance)
	if goal == "" {
		return errObj("missing_goal", "I need to know what the errand should do."), nil
	}
	if cutOffGoal(goal) {
		return errObj("unclear_goal", "That sounded cut off — what should I do?"), nil
	}
	if turn.ConversationID == "" {
		return errObj("no_conversation", "No conversation context available"), nil
	}
	if turn.HouseholdID == "" || turn.NodeID == "" {
		return errObj("no_context", "I couldn't tell which node to run this on."), nil
	}
	if t.ComputerOff != nil {
		if msg := t.ComputerOff(ctx, turn.HouseholdID, speakerPtr(turn), goal); msg != "" {
			// No errand, and nothing else in its place: the user turns it on, or doesn't.
			return errObj("computer_control_off", msg), nil
		}
	}
	s := t.Svc()
	if s == nil {
		return errObj("task_failed", "I couldn't start planning that errand: errands are unavailable"), nil
	}
	if !s.Enabled(ctx, turn.HouseholdID) {
		return disabledResult(), nil
	}
	// A date the user gave that the model's goal dropped goes back in, worked out: "do my
	// budget for last month" became "download bank and card statements", and the task downloaded
	// every month (suite on Qwen3.5-9B, 2026-11-13).
	if dc := dates.New(s.now(), turn.Timezone); dc.Explain(goal) == "" {
		if said := dc.Explain(turn.Utterance); said != "" {
			goal += " (" + said + ")"
		}
	}
	speaker := speakerPtr(turn)
	var available []*pyjson.Object
	if t.Commands != nil {
		available = t.Commands(turn.ConversationID)
	}
	menu := s.FullMenu(ctx, available, turn.HouseholdID, speaker)
	if err := s.DraftErrand(ctx, DraftRequest{HouseholdID: turn.HouseholdID, NodeID: turn.NodeID, UserID: speaker,
		Goal: goal, Menu: menu, TurnAt: s.now(), Live: turn.DesktopVoice}); err != nil {
		return errObj("task_failed", "I couldn't start planning that errand: "+err.Error()), nil
	}
	s.log().Info("errands: draft started", "household", turn.HouseholdID, "node", turn.NodeID, "goal", goal)
	if turn.DesktopVoice && menuHas(menu, cmdComputer) {
		return servertools.Obj("status", "accepted", "message", liveAck), nil
	}
	if t.NeedsComputer != nil && t.NeedsComputer(goal) && menuHas(menu, cmdComputer) {
		return servertools.Obj("status", "accepted", "message", computerAck), nil
	}
	return servertools.Obj("status", "accepted", "message",
		"On it — I'm putting together a plan for that errand and I'll send "+
			"it to your phone to review. Tap Run when you're ready."), nil
}

// ScheduleErrandTool is schedule_errand: parse the time in the node's zone and create the
// schedule. The insert is synchronous (legacy fired it after acking, so a failure was
// invisible: D8).
type ScheduleErrandTool struct {
	Svc func() *Service
}

func (*ScheduleErrandTool) Name() string { return "schedule_errand" }

func (*ScheduleErrandTool) Definition() *pyjson.Object {
	return servertools.LegacyDefinition("schedule_errand")
}

func (t *ScheduleErrandTool) Execute(ctx context.Context, call servertools.Call, turn servertools.Turn) (any, error) {
	goal := parse.PyStrip(call.Str("goal"))
	fireRaw := parse.PyStrip(call.Str("fire_at"))
	if goal == "" {
		return errObj("missing_goal", "I need to know what to schedule."), nil
	}
	if fireRaw == "" {
		return errObj("missing_time", "When would you like me to do that?"), nil
	}
	if turn.ConversationID == "" {
		return errObj("no_conversation", "No conversation context available"), nil
	}
	if turn.HouseholdID == "" || turn.NodeID == "" {
		return errObj("no_context", "I couldn't tell which node to schedule this on."), nil
	}
	s := t.Svc()
	if s == nil || s.Schedules == nil {
		return errObj("task_failed", "I couldn't schedule that: scheduling is unavailable"), nil
	}
	if !s.Enabled(ctx, turn.HouseholdID) {
		return disabledResult(), nil
	}
	tz := turn.Timezone
	if tz == "" {
		tz = "UTC"
	}
	now := s.now().UTC()
	fire, ok := ResolveFireAt(fireRaw, tz, now)
	recRaw := RecurrenceFrom(fireRaw, call.Str("recurrence"))
	recDesc := parse.PyStrip(recRaw)
	if !ok && recDesc != "" {
		fire, ok = DefaultRecurringFire(tz, now), true
	}
	if !ok {
		return errObj("bad_time", "I couldn't work out when to run that — tell me a day and a time, like 'tomorrow at 9am'."), nil
	}
	rec := BuildRecurrence(recDesc, fire, tz)
	fire = FirstFire(rec, fire, tz)
	if !fire.After(now) {
		if rec == "" {
			return errObj("past_time", "That time has already passed — give me a future time."), nil
		}
		rolled, ok := NextFire(rec, now, tz)
		if !ok {
			return errObj("bad_time", "I couldn't work out the schedule — try 'every day at 9am'."), nil
		}
		fire = rolled
	}
	id, err := s.Schedules.CreateSchedule(ctx, NewSchedule{HouseholdID: turn.HouseholdID, NodeID: turn.NodeID,
		UserID: speakerPtr(turn), Intent: goal, FireAt: fire, Timezone: tz, Recurrence: rec})
	if err != nil {
		return errObj("task_failed", "I couldn't schedule that: "+err.Error()), nil
	}
	s.log().Info("errands: schedule created", "household", turn.HouseholdID, "fire_at", fire, "recurrence", rec)
	when := friendlyWhen(fire, tz)
	if rec != "" && speakerPtr(turn) != nil && s.standing(ctx, turn.HouseholdID) {
		// A standing task: the plan is drafted now, for one approval (standing.go).
		every := friendlyRecurrence(recRaw)
		if err := s.DraftErrand(ctx, DraftRequest{HouseholdID: turn.HouseholdID, NodeID: turn.NodeID, UserID: speakerPtr(turn),
			Goal: goal, ScheduleID: id, SetupEvery: every}); err == nil {
			return servertools.Obj("status", "accepted", "message", fmt.Sprintf(
				"Okay — I'll do that %s, starting %s. I'm sending you the plan now: approve it once and it runs on its own after that.",
				every, when)), nil
		}
		s.log().Warn("errands: standing task draft", "schedule", id, "err", err)
	}
	if rec != "" {
		return servertools.Obj("status", "accepted", "message", fmt.Sprintf(
			"Okay — I'll do that %s, starting %s. Each time, I'll send a plan to your phone to approve first.",
			friendlyRecurrence(recRaw), when)), nil
	}
	return servertools.Obj("status", "accepted", "message", fmt.Sprintf(
		"Okay — I'll get to that %s. I'll send a plan to your phone to approve when the time comes.", when)), nil
}

// ListScheduledErrandsTool is list_scheduled_errands: speak a count and post the management
// card (Cancel is a tap, never a voice action).
type ListScheduledErrandsTool struct {
	Svc func() *Service
}

func (*ListScheduledErrandsTool) Name() string { return "list_scheduled_errands" }

func (*ListScheduledErrandsTool) Definition() *pyjson.Object {
	return servertools.LegacyDefinition("list_scheduled_errands")
}

func (t *ListScheduledErrandsTool) Execute(ctx context.Context, _ servertools.Call, turn servertools.Turn) (any, error) {
	if turn.ConversationID == "" {
		return errObj("no_conversation", "No conversation context available"), nil
	}
	if turn.HouseholdID == "" {
		return errObj("no_context", "I couldn't tell which household to check."), nil
	}
	s := t.Svc()
	if s == nil || s.Schedules == nil {
		return errObj("unavailable", "I can't check your scheduled errands right now."), nil
	}
	n, err := s.Schedules.PostListCard(ctx, turn.HouseholdID, speakerPtr(turn))
	if err != nil {
		return nil, err
	}
	switch n {
	case 0:
		return servertools.Obj("status", "ok", "message", "You don't have any errands scheduled right now."), nil
	case 1:
		return servertools.Obj("status", "ok", "message",
			"You have one errand scheduled. I've put it on your phone, where you can cancel it."), nil
	}
	return servertools.Obj("status", "ok", "message", fmt.Sprintf(
		"You have %d errands scheduled. I've sent the full list to your phone, where you can cancel any of them.", n)), nil
}

func menuHas(menu []MenuEntry, cmd string) bool {
	for _, c := range menu {
		if c.Command == cmd {
			return true
		}
	}
	return false
}
