package cc

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/dates"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/parse"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/servertools"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/textfilter"
	lldates "github.com/alexberardi/jarvis-server/internal/modules/llm/dates"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
	"github.com/alexberardi/jarvis-server/internal/modules/stt"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// One voice turn (ConversationHandler.process_voice_command_with_tools, docs/cc/01 §3.3 C):
// the only path left after D9. Both /voice/command and /voice/command/stream run it.

// errPrecondition is ConversationPreconditionError: no (or an expired) conversation.
var errPrecondition = errors.New("conversation not found or expired")

// errConversationBusy: the caller gave up while another turn held the conversation.
var errConversationBusy = errors.New("conversation is busy with another turn")

// turnWaitKey carries the context a turn waits for the conversation on, when it differs from
// the one the turn runs on (withTurnWait).
type turnWaitKey struct{}

// withTurnWait makes the turn run on ctx wait for the conversation only as long as wait lives:
// mobile chat runs its turn on a detached context so history commits after a hang-up (§11),
// but a turn still queued when the client leaves gives up.
func withTurnWait(ctx, wait context.Context) context.Context {
	return context.WithValue(ctx, turnWaitKey{}, wait)
}

// lockTurn takes conv's turn lock, waiting no longer than the caller (withTurnWait, else ctx).
func lockTurn(ctx context.Context, conv *conversation) error {
	if wait, ok := ctx.Value(turnWaitKey{}).(context.Context); ok {
		ctx = wait
	}
	return conv.mu.lock(ctx)
}

// wakeVerifyWait is the longest a wake turn waits for the wake-clip verdict (fails open).
const wakeVerifyWait = 1200 * time.Millisecond

// turnInput is VoiceCommandRequest (speaker_user_id is accepted and ignored, D2, unless
// Module.DevSpeakerHints).
type turnInput struct {
	RoutineName, RoutineUtterance string
	VoiceCommand                  string
	ConversationID                string
	SpeakerHint                   int64 // speaker_user_id
	PreWakeSeconds                *float64
	Affect                        map[string]any
	Source                        string // turn_source ("" = not sent)
	WakeConfidence                *float64
	FollowUpIteration             *int
	SelfPlayback                  *bool
	SelfPlaybackKind              string
	// LevelVsWake is the node's measure of a follow-up's speech level against the wake
	// request's, in dB (level_vs_wake_db; the follow-up gate's level signal).
	LevelVsWake *float64
	// SpeechLevel is a wake turn's speech level in dBFS (speech_level_db; wake arbitration).
	SpeechLevel *float64
	// Images are a mobile chat turn's attached images (chat_images.go).
	Images []chatImage
	// SameDevice: a web chat typed on the computer whose agent is this node (sameDeviceHint).
	SameDevice bool
	// Computer is what a desktop agent says Jarvis is doing with its computer
	// (computer_activity, computer_activity.go); nil when idle or not sent.
	Computer *computerActivity
}

// photoOnly: a chat message of photos and no words. Nothing was asked, so the model describes
// and offers (CI8): it gets PhotoOnlyHint and is never forced to call a tool.
func (in turnInput) photoOnly() bool {
	return len(in.Images) > 0 && strings.TrimSpace(in.VoiceCommand) == ""
}

// turnState is the per-turn context legacy carried in turn_context.
type turnState struct {
	wakeVerified            *bool
	conversationWakeVerdict string
	doubtRound              *int
	doubtMaxRounds          *int
}

// turnOutcome is a finished turn.
type turnOutcome struct {
	res  engineResult
	conv *conversation
	// imageMsgID is the id of the turn's user message when it carried images (the description
	// job finds it by this), else 0.
	imageMsgID uint64
}

// processTurn runs one turn. It returns errPrecondition when the conversation is unknown and
// errConversationBusy when the caller gives up waiting for another turn of it.
func (m *Module) processTurn(ctx context.Context, n *nodeCtx, in turnInput) (turnOutcome, error) {
	tr := traceFrom(ctx)
	endCache := tr.measure("cache_lookups", "cc", nil)
	conv := m.convs.get(in.ConversationID)
	if conv == nil {
		endCache(errPrecondition)
		return turnOutcome{}, errPrecondition
	}
	if err := lockTurn(ctx, conv); err != nil {
		endCache(err)
		return turnOutcome{}, err
	}
	defer conv.mu.Unlock()
	endCache(nil)
	m.flushPendingTranscript(ctx, conv)
	m.compactBeforeTurn(ctx, conv) // CI6: at the hard threshold, before the turn
	if m.DevSpeakerHints && in.SpeakerHint != 0 && conv.chatUserID == 0 && conv.ownerUserID == 0 {
		// Dev sandboxes: the node's hint stands in for the speaker pass a text turn lacks.
		m.signals.recordIdentity(conv.id, turnIdentity{UserID: in.SpeakerHint, Outcome: stt.OutcomeMatched, Confidence: 1})
	}

	// The turn's speaker: only jarvisd's own identification of this conversation's audio
	// (D2/D3). A confident id switches the conversation speaker; otherwise it keeps the one an
	// earlier turn of this conversation established.
	var turnSpeaker int64
	switch {
	case conv.chatUserID != 0:
		turnSpeaker = conv.chatUserID // mobile chat: the JWT user, never a voice match (D2)
	case conv.ownerUserID != 0:
		turnSpeaker = m.ownerTurnSpeaker(ctx, conv, n) // a desktop agent: its owner, no voice match
	default:
		endSpeaker := tr.measure("speaker_resolve", "cc", nil)
		turnSpeaker = m.applyTurnIdentity(ctx, conv)
		endSpeaker(nil)
	}
	m.syncConnectorTools(ctx, conv) // a shared voice node learns its speaker here (G7 Q6)

	if len(in.Images) == 0 && isSTTNoise(in.VoiceCommand) {
		m.deps.Log.Info("cc: not_for_me_prefilter", "conversation_id", conv.id, "transcript", in.VoiceCommand)
		m.wakes.dropped(conv.id)
		return turnOutcome{res: engineResult{Stop: stopNotForMe}, conv: conv}, nil
	}

	conv.computer = in.Computer
	// A stop phrase while a task runs is never dropped as not for Jarvis (#288). In a follow-up
	// only a recording's: a follow-up "cancel that" during a control task is about the exchange.
	stopAsked := in.Computer.stopAsked(in.VoiceCommand) && (in.Source != "follow_up" || in.Computer.recording())

	var st turnState
	if m.resolveWakeVerified(ctx, conv, in, &st) {
		m.wakes.dropped(conv.id)
		return turnOutcome{res: engineResult{Stop: stopNotForMe}, conv: conv}, nil
	}
	m.resolveFollowupDoubt(ctx, conv, in, &st)

	// The follow-up gate (followup_gate.go): a different voice from across the room is
	// dropped here; weaker evidence becomes a hint for the model.
	gate := in.Source == "follow_up" && !stopAsked && m.followUpGateOn(ctx, conv.householdID, conv.nodeID)
	var ev gateEvidence
	if gate {
		ev = m.followUpEvidence(ctx, conv, in)
		// A bare exclamation ("oh my gosh") is the room reacting, never a turn.
		if ev.reject() || textfilter.IsInterjectionShaped(in.VoiceCommand) {
			stage := "acoustic"
			if !ev.reject() {
				stage = "interjection"
			}
			keep := m.ignoreFollowUp(ctx, conv)
			m.deps.Log.Info("cc: follow-up gate rejected", append([]any{"conversation_id", conv.id, "node_id", conv.nodeID,
				"stage", stage, "keep_listening", keep, "transcript", in.VoiceCommand}, ev.fields()...)...)
			return turnOutcome{res: engineResult{Stop: stopNotForMe, KeepListening: keep}, conv: conv}, nil
		}
	}
	// Wake arbitration (arbitration.go) only once the turn passed its own gates, so a turn its
	// node drops never silences the node that should answer.
	if down, err := m.arbitrateWake(ctx, conv, in); err != nil {
		return turnOutcome{}, err
	} else if down {
		return turnOutcome{res: engineResult{Stop: stopNotForMe, StoodDown: true}, conv: conv}, nil
	}

	if in.Source != "follow_up" || in.RoutineUtterance != "" {
		conv.simpleRoutine = in.RoutineUtterance != "" || simpleRun(ctx) != nil
	}
	if in.RoutineUtterance != "" {
		// Gate the original speech first, then interpret the saved instruction just
		// like user input. The request trace retains the original voice command.
		end := tr.measure("routine_expansion", "cc", map[string]any{"routine": in.RoutineName, "mode": "simple"})
		in.VoiceCommand = in.RoutineUtterance
		end(nil)
	}
	msgs := stripTransient(cloneMsgs(conv.messages))
	if conv.simpleRoutine {
		msgs = append(msgs, transientSys("This turn executes a saved instruction. Complete all requested actions. If a required parameter is absent from the instruction and conversation (for example a timer duration), ask the user with request_validation before calling that tool. Do not invent a duration or other required value from a tool example."))
	}
	maxTurns := int(m.settings.Int(ctx, settingMaxTurns, settings.Scope{HouseholdID: conv.householdID}))
	msgs = trimHistory(msgs, maxTurns)

	speakerBlock := prompts.SpeakerBlock(conv.speakerNameOrDefault(), conv.memories)
	if conv.signedOutComputer() {
		speakerBlock = prompts.SignedOutComputerBlock
	}
	msgs = append(msgs, transientSys(speakerBlock))
	// N10. A failed role lookup counts as a child: for this soft line that errs the safe way.
	child := m.speakerIsChild(ctx, conv)
	if child {
		msgs = append(msgs, transientSys(prompts.ChildBlock))
	}
	// The exact time and the dates, fresh every turn (never from the frozen ambient bundle).
	turnDates := dates.New(m.now(), conv.timezone)
	msgs = append(msgs, transientSys(prompts.CalendarBlock(turnDates.Clock(), turnDates.Calendar())))
	if block := prompts.AmbientBlock(conv.ambient); block != "" {
		msgs = append(msgs, transientSys(block))
	}
	if block := m.recentlyShownBlock(conv); block != "" {
		msgs = append(msgs, transientSys(block))
	}
	if prompts.PhotoActionsGate(conv.hasToolPhotos(len(in.Images)), conv.photoToolOffered) {
		msgs = append(msgs, transientSys(prompts.PhotoActionsBlock)) // CI8: offer, don't act
	}

	suffix := conv.mode.UserMessageSuffix(m.householdBool(ctx, settingIncludeThinking, conv.householdID))
	hctx := withEmbedMemo(ctx) // recall and the skills shortlist share the utterance's embedding
	hints := []string{
		directionHint(in, turnSpeaker != 0),
		affectHint(in.Affect),
		turnHint(in, st, conv.memberNames),
		profileMatchHint(in.VoiceCommand, speakerBlock),
		m.agentContextHint(hctx, conv, in.VoiceCommand),
		ev.hint(),
		m.desktopAppHint(conv, in.VoiceCommand),
		sameDeviceHint(conv, in),
		m.computerControlHint(ctx, conv, in.VoiceCommand),
		pageSummaryHint(conv, in.VoiceCommand),
		computerActivityHint(in.Computer, in.VoiceCommand),
		m.pendingConfirmHint(conv),
		m.skillsHint(hctx, conv, in.VoiceCommand),
	}
	if in.photoOnly() {
		hints = append(hints, prompts.PhotoOnlyHint)
	}
	utterance := in.VoiceCommand
	if gate && !askedQuestion(msgs) {
		// A follow-up nobody was asked for is framed as what the open mic heard; an answer
		// to our own question stays the plain reply it is (followup_gate.go).
		utterance = prompts.OverheardFollowUp(utterance)
	}
	user := chatMsg{Role: "user", Content: prompts.UserMessage(utterance, hints, suffix)}
	// Numbered now (commit would anyway): the transcript takes every tool call after it.
	user.id = conv.newMsgID()
	var imageMsgID uint64
	if len(in.Images) > 0 {
		user.images = in.Images
		imageMsgID = user.id
	}
	msgs = append(msgs, user)

	maxIter := 3
	if conv.mode.Native() {
		maxIter = 10
	}
	keys := lldates.Extract(in.VoiceCommand)
	conv.dateKeys = keys
	conv.voiceCommand = in.VoiceCommand
	conv.confirmGate.hear(in.VoiceCommand) // the user's own words answer a question shown to them
	endLoop := tr.measure("tool_execution_loop", "cc", nil)
	res, out := m.runEngine(ctx, engineInput{
		conv: conv, msgs: msgs, maxIter: maxIter, utterance: in.VoiceCommand, voiceCommand: in.VoiceCommand, dateKeys: keys,
		doubleCheck: doubleCheckSentinel(in, st) && !ev.doubted() && !stopAsked, doubleCheckMsg: doubleCheckFor(in),
		turn:     m.toolTurn(conv, in.VoiceCommand),
		noForce:  in.photoOnly(),
		mustCall: mustStopRecording(conv, in.VoiceCommand),
	})
	if res.Stop == stopError {
		endLoop(errors.New(res.Err))
		tr.fail(res.Err)
	} else {
		endLoop(nil)
	}
	if res.Stop == stopServerToolComplete {
		var results []toolResult
		for _, r := range res.ServerResults {
			results = append(results, toolResult{ToolCallID: r.ToolCallID, Output: r.Content})
		}
		res, out = m.formatTextMode(ctx, conv, out, results)
	}
	if parse.ContainsNotForMe(res.Message) {
		m.deps.Log.Info("cc: not_for_me_sentinel", "conversation_id", conv.id, "node_id", conv.nodeID,
			"speaker_user_id", conv.speakerID, "prompt_provider", conv.promptName, "turn_source", in.Source,
			"transcript", in.VoiceCommand)
		res = engineResult{Stop: stopNotForMe}
	}
	res, out = m.afterComputerTurn(ctx, conv, in.VoiceCommand, res, out)
	res.Child = child
	if gate && res.Stop == stopNotForMe {
		// A rejected follow-up leaves no trace: not committed, not counted, not transcribed.
		res.KeepListening = m.ignoreFollowUp(ctx, conv)
		m.deps.Log.Info("cc: follow-up gate rejected", append([]any{"conversation_id", conv.id, "node_id", conv.nodeID,
			"stage", "model", "keep_listening", res.KeepListening, "transcript", in.VoiceCommand}, ev.fields()...)...)
		return turnOutcome{res: res, conv: conv}, nil
	}
	if gate {
		conv.ignoredFollowUps = 0
		m.deps.Log.Info("cc: follow-up gate passed", append([]any{"conversation_id", conv.id, "stop", res.Stop}, ev.fields()...)...)
	}
	if res.Stop != stopError {
		conv.commit(out)
		if res.Stop != stopToolCalls {
			m.afterTurn(ctx, conv)
		}
	}
	res = applyExchangeComplete(res)
	res = rewriteTerminalFiller(res)
	if res.Stop != stopNotForMe && res.Stop != stopError {
		conv.answeredRounds++
	}
	if n != nil {
		res = m.brainDownReply(ctx, conv.householdID, res) // N7: a speaker says the brain is down, once
	}
	m.noteTranscript(ctx, conv, withImageMarkers(in.VoiceCommand, len(in.Images)), user.id, res)
	return turnOutcome{res: res, conv: conv, imageMsgID: imageMsgID}, nil
}

// speakerNameOrDefault is build_speaker_block's name argument: "default" (unknown) unless a
// speaker is identified and named.
func (c *conversation) speakerNameOrDefault() string {
	if c.speakerID != 0 && c.speakerName != "" {
		return c.speakerName
	}
	return "default"
}

// applyTurnIdentity consumes the turn's identification. It returns the user id identified in
// THIS turn (0 when none), which alone drives speaker_known for the direction hint (06 §7.7).
func (m *Module) applyTurnIdentity(ctx context.Context, conv *conversation) int64 {
	id := m.signals.takeIdentity(conv.id)
	if id == nil {
		return 0
	}
	conv.recognitionOff = id.RecognitionOff
	if id.UserID == 0 || !containsID(conv.memberIDs, id.UserID) {
		return 0
	}
	if id.UserID != conv.speakerID {
		conv.speakerID = id.UserID
		conv.speakerName = m.userName(ctx, id.UserID)
		conv.memories = ""
		if m.Memory != nil && m.householdBool(ctx, settingMemoryEnabled, conv.householdID) {
			conv.memories = m.Memory.ProfileText(ctx, id.UserID, conv.householdID)
		}
	}
	m.noteVoicePresence(ctx, conv.householdID, id.UserID, conv.nodeID, conv.speakerName) // 5c, D40 10.Q7
	m.deps.Log.Info("cc: identity-decision", "conversation_id", conv.id, "turn_speaker", id.UserID,
		"effective", conv.speakerID, "source", "stt", "has_memories", conv.memories != "")
	return id.UserID
}

func containsID(ids []int64, id int64) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// toolTurn is the context server tools run in (D21: the speaker or its absence).
func (m *Module) toolTurn(conv *conversation, utterance string) servertools.Turn {
	return servertools.Turn{
		ConversationID: conv.id, HouseholdID: conv.householdID, NodeID: conv.nodeID, Timezone: conv.timezone,
		Utterance: utterance, Agents: conv.agents, MemberIDs: conv.memberIDs,
		Speaker: servertools.Speaker{UserID: conv.speakerID, Name: conv.speakerName, RecognitionOff: conv.recognitionOff,
			SignedOutComputer: conv.signedOutComputer()},
		ComputerStopped: conv.computer.stoppedHere(),
		DesktopVoice:    conv.desktopVoice,
	}
}

// recentlyShownBlock renders the stashed referenceable items.
func (m *Module) recentlyShownBlock(conv *conversation) string {
	if len(conv.referenced) == 0 {
		return ""
	}
	items := make([]*prompts.ReferencedItem, 0, len(conv.referenced))
	for _, it := range conv.referenced {
		o, ok := it.(*pyjson.Object)
		if !ok {
			items = append(items, nil)
			continue
		}
		ri := &prompts.ReferencedItem{}
		if v, ok := o.Get("ref_id"); ok {
			ri.RefID = pyjson.Str(v)
		}
		if v, ok := o.Get("label"); ok {
			ri.Label = pyjson.Str(v)
		}
		if acts, ok := o.Get("actions"); ok {
			if l, ok := acts.([]any); ok {
				for _, a := range l {
					if s, ok := a.(string); ok {
						ri.Actions = append(ri.Actions, s)
					}
				}
			}
		}
		items = append(items, ri)
	}
	return prompts.RecentlyShownBlock(items)
}

// stashReferenced remembers the referenceable_items tool results carried (only when some did).
func stashReferenced(conv *conversation, results []toolResult) {
	var items []any
	for _, tr := range results {
		out := tr.Output
		if s, ok := out.(string); ok {
			v, err := pyjson.Loads(s)
			if err != nil {
				continue
			}
			out = v
		}
		o, ok := out.(*pyjson.Object)
		if !ok {
			continue
		}
		if ri, ok := o.Get("referenceable_items"); ok {
			if l, ok := ri.([]any); ok && len(l) > 0 {
				items = append(items, l...)
			}
		}
	}
	if len(items) > 0 {
		conv.referenced = items
	}
}

// --- wake verification and doubt (01 §3.6) ---

// wakeMode is voice.wake_verification_mode (household + node); unknown values mean off.
func (m *Module) wakeMode(ctx context.Context, hh, node string) string {
	v := strings.ToLower(strings.TrimSpace(m.settings.String(ctx, settingWakeMode, settings.Scope{HouseholdID: hh, NodeID: node})))
	if v == "bias" || v == "enforce" {
		return v
	}
	return "off"
}

// resolveWakeVerified folds the wake-clip verdict into the turn. true = enforce mode wants the
// turn silently dropped.
func (m *Module) resolveWakeVerified(ctx context.Context, conv *conversation, in turnInput, st *turnState) bool {
	if in.Source != "wake" {
		return false
	}
	mode := m.wakeMode(ctx, conv.householdID, conv.nodeID)
	if mode == "off" {
		return false
	}
	v := m.signals.wakeVerdict(ctx, conv.id, wakeVerifyWait)
	if v == nil || v.Verified || v.Verdict != "unverified" {
		return false
	}
	m.deps.Log.Info("cc: wake_unverified", "verdict", v.Verdict, "mode", mode, "node_id", conv.nodeID,
		"conversation_id", conv.id, "clip_transcript", v.Transcript, "command", in.VoiceCommand)
	if mode == "enforce" {
		return true
	}
	f := false
	st.wakeVerified = &f
	return false
}

// resolveFollowupDoubt marks follow-up turns of a conversation whose wake was unverified.
func (m *Module) resolveFollowupDoubt(ctx context.Context, conv *conversation, in turnInput, st *turnState) {
	if in.Source != "follow_up" {
		return
	}
	v := m.signals.storedWake(conv.id)
	if v == nil || v.Verdict != "unverified" {
		return
	}
	st.conversationWakeVerdict = "unverified"
	round := conv.answeredRounds
	st.doubtRound = &round
	max := int(m.settings.Int(ctx, settingDoubtMaxRounds, settings.Scope{HouseholdID: conv.householdID, NodeID: conv.nodeID}))
	if max <= 0 {
		max = 2
	}
	st.doubtMaxRounds = &max
}

// --- result post-processing ---

// applyExchangeComplete is exchange_complete.apply_to_result: strip the marker from the
// message and set end_of_exchange.
func applyExchangeComplete(r engineResult) engineResult {
	if parse.ContainsExchangeComplete(r.Message) {
		r.Message = parse.StripExchangeComplete(r.Message)
		r.EndOfExchange = true
	}
	return r
}

// rewriteTerminalFiller is _rewrite_terminal_filler.
func rewriteTerminalFiller(r engineResult) engineResult {
	switch r.Stop {
	case stopNotForMe, stopToolCalls, stopValidation, stopError, stopServerToolComplete:
		return r
	}
	if isGenericFiller(r.Message) {
		r.Message = fillerReplacement
	}
	return r
}
