package cc

import (
	"context"
	"net/http"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/servertools"
	"github.com/alexberardi/jarvis-server/internal/modules/llm"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// Wiring for the voice pipeline (5b): routes, server tools, the conversation sweeper and
// traces.

// registerVoice mounts 5b's routes on the CC listener.
func (m *Module) registerVoice(mux *http.ServeMux) {
	const v0 = "/api/v0"
	mux.HandleFunc("POST "+v0+"/conversation/start", m.node(m.handleConversationStart))
	mux.HandleFunc("POST "+v0+"/conversation/end", m.node(m.handleConversationEnd))
	mux.HandleFunc("POST "+v0+"/voice/command", m.node(m.handleVoiceCommand))
	mux.HandleFunc("POST "+v0+"/voice/command/stream", m.node(m.handleVoiceStream))
	mux.HandleFunc("POST "+v0+"/voice/command/continue", m.node(m.handleContinue))
	mux.HandleFunc("POST "+v0+"/voice/command/continue/stream", m.node(m.handleContinueStream))
	mux.HandleFunc("POST "+v0+"/voice/acknowledge", m.node(m.handleAcknowledge))
	mux.HandleFunc("POST "+v0+"/wake-response", m.node(m.handleWakeResponse))

	// Node plugin API.
	mux.HandleFunc("POST "+v0+"/node/llm/chat", m.node(m.handleNodeLLMChat))
	mux.HandleFunc("GET "+v0+"/generate/date-context", m.node(m.handleDateContext))
	mux.HandleFunc("POST "+v0+"/node/push-notification", m.node(m.handleNodePush))
	mux.HandleFunc("POST "+v0+"/node/inbox-item", m.node(m.handleNodeInboxItem))
	mux.HandleFunc("POST "+v0+"/node/inbox-attachment", m.node(m.handleNodeInboxAttachment))
	mux.HandleFunc("POST "+v0+"/node/send-link", m.node(m.handleNodeSendLink))
	mux.HandleFunc("POST "+v0+"/node/tiles-changed", m.node(m.handleNodeTilesChanged))
	mux.HandleFunc("POST "+v0+"/node/device-state-changed", m.node(m.handleNodeDeviceStateChanged))

	// Media proxy and the node-mic enrollment handoff.
	mux.HandleFunc("POST "+v0+"/media/tts/speak", m.node(m.handleTTSSpeak))
	mux.HandleFunc("POST "+v0+"/media/tts/speak/stream", m.node(m.handleTTSSpeakStream))
	mux.HandleFunc("POST "+v0+"/media/whisper/transcribe", m.node(m.handleTranscribe))
	mux.HandleFunc("POST "+v0+"/media/whisper/voice-profiles/enroll", m.node(m.handleEnroll))
	mux.HandleFunc("POST "+v0+"/media/whisper/voice-profiles/verify", m.node(m.handleVerify))
	mux.HandleFunc("POST "+v0+"/mobile/voice-profile/start-node-enrollment", m.user(m.handleStartNodeVoice("enroll_voice", 8.0)))
	mux.HandleFunc("POST "+v0+"/mobile/voice-profile/start-node-verification", m.user(m.handleStartNodeVoice("verify_voice", 5.0)))
	mux.HandleFunc("GET "+v0+"/mobile/voice-profile-results/{request_id}", m.user(m.handlePollVoiceProfileResult))
}

// registerServerTools registers the server tools whose dependencies exist in this phase.
// 5c registers its own (remember/recall/forget, run_errand/schedule_errand/
// list_scheduled_errands, make_phone_call) through Module.ServerTools() when
// their modules land. answer_question and get_command_examples stay unregistered: both are
// disabled in legacy, and the node's own answer_question client tool would otherwise be
// shadowed (a client tool of a registered name wins at warmup instead, #512).
func (m *Module) registerServerTools() {
	m.tools.Register(servertools.NewRequestValidation())
	m.tools.Register(servertools.NewIdentifySpeaker())
	m.tools.Register(servertools.NewHAEntities())
	m.tools.Register(m.phoneService().Tool()) // make_phone_call (5c, phone_wire.go)
	m.registerErrandTools()
	// create_watch / list_watches / cancel_watch (watch_tools.go)
	m.tools.Register(&createWatchTool{m: m})
	m.tools.Register(&listWatchesTool{m: m})
	m.tools.Register(&cancelWatchTool{m: m})
	m.tools.Register(&changeScheduleTool{m: m}) // the Tasks page's Edit (ALWAYS-ON.md G3)
	m.tools.Register(&changeWatchTool{m: m})
	m.tools.Register(&setGoalTool{m: m}) // set_goal / list_goals / change_goal (goal_tools.go)
	m.tools.Register(&listGoalsTool{m: m})
	m.tools.Register(&changeGoalTool{m: m})
	m.tools.Register(&useSkillTool{m: m}) // use_skill / find_skill / make_skill (skills.go)
	m.tools.Register(&findSkillTool{m: m})
	m.tools.Register(&makeSkillTool{m: m})
	m.tools.Register(&startRecordingTool{m: m}) // "record this macro" (recording_tools.go)
	m.tools.Register(&stopRecordingTool{m: m})
	m.tools.Register(&readComputerFileTool{m: m}) // errand steps: statements and spreadsheets (spreadsheet_tools.go)
	m.tools.Register(&writeSpreadsheetTool{m: m})
	m.tools.Register(&writeDocumentTool{m: m})         // errand steps: documents as files (document_tools.go)
	m.tools.Register(&enableComputerControlTool{m: m}) // "enable computer control" (computer_voice.go)
	m.tools.Register(&disableComputerControlTool{m: m})
	m.tools.Register(&computerControlStatusTool{m: m})
	if workflowsOffered {
		m.tools.Register(&runWorkflowTool{m: m}) // "download my bank statement for October" (workflows_run.go)
	}
	m.tools.Register(&controlDeviceTool{m: m}) // "turn off the office light bar" (device_tool.go, #512)
	m.tools.Register(&deviceStatusTool{m: m})  // "what's the outside temperature" (device_tool.go)
	if m.Recipes != nil {
		m.tools.Register(&saveRecipeTool{m: m, imp: m.Recipes}) // chat photo → recipe (chat_image_actions.go)
	}
	gate := func(ctx context.Context, hh string) bool {
		return m.settings.Bool(ctx, settingWebSearch, settings.Scope{HouseholdID: hh})
	}
	search := m.WebSearch
	if search == nil {
		search = &servertools.DuckDuckGo{}
	}
	m.tools.Register(servertools.NewQuickSearch(search, nil, gate, m.deps.Log))
	if m.deps.Queue != nil {
		m.tools.Register(servertools.NewDeepResearch(m.deps.Queue, gate, m.deps.Log))
		if m.LLM != nil && m.Notify != nil {
			rr := servertools.NewResearchRunner(search, nil, m.LLM, m.cardNotifier(), m.deps.Log)
			rr.Slot = func(ctx context.Context) string {
				return m.featureSlot(ctx, SettingResearchModel, llm.LabelBackground)
			}
			rr.Register(m.deps.Queue)
		}
	}
}

// ServerTools is the registry 5c registers its tools in (valid after Register).
func (m *Module) ServerTools() *servertools.Registry { return m.tools }

// startVoiceTrace opens a node route's span trace (auth already passed: the auth_complete
// checkpoint) and returns the context the pipeline records into.
func startVoiceTrace(ctx context.Context) (*reqTrace, context.Context) {
	tr := newReqTrace()
	tr.checkpoint("auth_complete")
	return tr, withTrace(ctx, tr)
}

// recordVoiceTrace stores a request trace for a voice route (latency_logger), off the
// response path, with tr's spans (nil = none).
func (m *Module) recordVoiceTrace(n *nodeCtx, tr *reqTrace, convID, kind, command, answer string, start time.Time, err error) {
	t := Trace{ConversationID: convID, RequestType: kind, Source: "node", NodeID: n.ID, HouseholdID: n.HouseholdID,
		UserCommand: command, AssistantMessage: answer, Spans: tr.spans(),
		TotalDurationMS: float64(m.now().Sub(start).Microseconds()) / 1000}
	if err != nil {
		t.Status, t.ErrorMessage = "error", err.Error()
	} else if msg, failed := tr.failure(); failed {
		t.Status, t.ErrorMessage = "error", msg
	}
	m.recordTraceAsync(t)
}

func (m *Module) recordTraceAsync(t Trace) {
	m.background("trace", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := m.RecordTrace(ctx, t); err != nil {
			m.deps.Log.Warn("cc: trace write failed", "type", t.RequestType, "err", err)
		}
	})
}

func scopeHN(hh, node string) settings.Scope { return settings.Scope{HouseholdID: hh, NodeID: node} }
