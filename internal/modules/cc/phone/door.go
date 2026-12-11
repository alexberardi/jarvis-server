package phone

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/phone/live"
)

// A visit at the front door (docs/cc/door-screener.md, door-screener-plan.md slice 1): the
// receptionist's loop (media.go, inbound_agent.go) over a doorbell's mic and speaker, with the
// door's prompt and closed token list (live/door.go, D19). The model names the visit; what
// happens because of the category is code's (D11, D12), in the caller of RunDoor.

// doorTimeLimit is the longest a door conversation lasts before Jarvis says goodbye.
const doorTimeLimit = 3 * time.Minute

// DoorVisit is what a door conversation came to (D26: the transcript, the category and the
// message; no audio is kept). What the visitor said is their own claim.
type DoorVisit struct {
	Category   string // one of live.DoorCategories; live.DoorCategoryOther when never named (D13)
	Message    string // the visitor's message, "" without one
	Summary    string // the background model's one or two sentences, or a plain fallback
	Transcript []DoorLine
	Refused    []string // commands the model wrote that the door does not have
	Ended      bool     // Jarvis ended the visit ([END]), rather than the call being closed
	TimeUp     bool     // the visit reached doorTimeLimit
}

// doorNoiseRatio sets the door's speech threshold at 3x the street's background (live.VADConfig
// NoiseRatio): measured at a Reolink D340W, the background is ~200-350 RMS and a passing car
// 1000+; at 3x a quiet street ends a turn after the usual 0.8 s (2026-12-08).
const doorNoiseRatio = 3

// DoorEmergencyCall is a door call that tells the household of an emergency the moment the
// conversation names one ([CATEGORY: emergency]), with the visitor's message so far ("" without
// one). Emergency must not block: the visit goes on.
type DoorEmergencyCall interface {
	Call
	Emergency(message string)
}

// DoorLine is one thing said at the door: Speaker is "visitor" or "jarvis".
type DoorLine struct{ Speaker, Text string }

// ErrDoorNoVoice is a visit that could not start: the opening line could not be synthesized.
var ErrDoorNoVoice = errors.New("phone: door: the opening line could not be synthesized (TTS down?)")

// RunDoor runs one visit on call (a doorbell's mic and speaker) for household hh until Jarvis
// ends it, the visit reaches its time limit, ctx is cancelled or call is closed, then writes the
// summary. It closes call. It blocks: run it on the visit's own goroutine.
func (s *Service) RunDoor(ctx context.Context, hh string, call Call) (*DoorVisit, error) {
	defer call.Close()
	opening, _ := s.synthesize(ctx, live.DoorOpeningLine)
	if len(opening) == 0 {
		return nil, ErrDoorNoVoice
	}
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	rt := &callRuntime{sessionID: call.ID(), householdID: hh, suffix: s.thinkingSuffix(ctx), recorder: &live.Recorder{},
		disclosure: opening, ctx: cctx, cancel: cancel, started: make(chan struct{}), done: make(chan struct{}),
		call: call, callID: call.ID(), timeLimit: time.Now().Add(doorTimeLimit), timeUpLine: live.DoorTimeUpLine}
	a := &inboundAgent{s: s, rt: rt, door: true}
	for _, m := range live.DoorInitialMessages(live.DoorBrief{Household: s.householdName(ctx, hh)}) {
		a.messages = append(a.messages, chatMsg{m[0], m[1]})
	}
	rt.inbound = a
	s.log().Info("phone: door visit started", "visit", rt.sessionID, "household", hh)
	s.runMedia(rt, call)

	v := &DoorVisit{Refused: a.refused, Ended: a.hungUp, TimeUp: rt.timedOut(),
		Transcript: []DoorLine{{"jarvis", live.DoorOpeningLine}}}
	if a.message != nil {
		v.Message = a.message.Message
	}
	for _, r := range a.records {
		v.Transcript = append(v.Transcript, DoorLine{"visitor", r.heard})
		if r.said != "" {
			v.Transcript = append(v.Transcript, DoorLine{"jarvis", r.said})
		}
	}
	sctx, scancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
	defer scancel()
	var second string
	v.Summary, second = s.summarizeInbound(sctx, a)
	v.Category = doorCategory(a.category, second)
	s.log().Info("phone: door visit ended", "visit", rt.sessionID, "category", v.Category, "message", v.Message != "",
		"turns", len(a.records), "ended", v.Ended, "time_up", v.TimeUp, "refused_commands", strings.Join(a.refused, ","))
	return v, nil
}

// doorCategory is the visit's category: the one the conversation's model named, else the summary
// model's (second), else other (D13). An emergency from either wins: a 9B model has said the 911
// line without naming the visit.
func doorCategory(named, second string) string {
	switch {
	case second == "emergency", named == "" && second != "":
		return second
	case named == "":
		return live.DoorCategoryOther
	}
	return named
}

// Card is the visit's inbox card text: the category, the message, the summary and the
// transcript (D26), with the visitor's words marked as their own claims.
func (v *DoorVisit) Card() (title, summary, body string) {
	kind := strings.ReplaceAll(v.Category, "_", " ")
	title = "🚪 Visitor at the door: " + kind
	if v.Category == "emergency" {
		title = "🚨 Emergency at the door"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "**Visit:** %s\n", kind)
	if v.Message != "" {
		fmt.Fprintf(&b, "**Message:** %s\n", v.Message)
	}
	fmt.Fprintf(&b, "\n%s\n\n**What was said:**\n", v.Summary)
	for _, l := range v.Transcript {
		who := "Visitor"
		if l.Speaker == "jarvis" {
			who = "Jarvis"
		}
		fmt.Fprintf(&b, "- %s: %s\n", who, l.Text)
	}
	b.WriteString("\n_Jarvis answered the door for you. What the visitor said is their own claim: Jarvis cannot verify who they are._")
	return title, v.Summary, b.String()
}
