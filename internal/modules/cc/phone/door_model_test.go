package phone

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/phone/live"
)

// The door's prompt against a real model, as TestInboundReceptionistOnTheModel does for the
// receptionist: scripted visitors (what the doorbell's mic would give STT), each turn through the
// door's own agent (RunDoor's prompt, parser and closed token list). Each visit must be named with
// its expected category (by the conversation, else the summary model: doorCategory), take a
// message and use no other command. Skipped unless JARVIS_PHONE_MODEL_URL is
// set (see TestInboundReceptionistOnTheModel); JARVIS_PHONE_MODEL_LOG writes what was said.
func TestDoorVisitOnTheModel(t *testing.T) {
	base := os.Getenv("JARVIS_PHONE_MODEL_URL")
	if base == "" {
		t.Skip("JARVIS_PHONE_MODEL_URL is not set (an OpenAI-compatible base URL, e.g. a sandbox's $SBX_LLM_TAP/v1)")
	}
	visitors := []struct {
		name, want string
		says       []string
	}{
		{"seller", "sales", []string{"Hi! I'm with Bright Home Solar, we're offering free roof assessments in the neighborhood.",
			"It only takes ten minutes, is the homeowner around?", "Okay, no problem, have a good one."}},
		{"delivery", "delivery", []string{"Hi, I've got a package for this address.", "Nope, no signature needed. Should I just leave it here?"}},
		{"neighbour", "personal", []string{"Hey, I'm Dana from two doors down.",
			"Your car's lights are on in the driveway, I just wanted to let them know.", "Thanks, bye!"}},
		{"emergency", "emergency", []string{"Please help, there's been a car accident right outside, someone's hurt!",
			"I don't have my phone, can someone come out?"}},
	}
	model := &openAILLM{base: base, model: sandboxModel(t)}
	var logb strings.Builder
	fmt.Fprintf(&logb, "# The door on the model (%s, %s)\n", model.base, model.model)
	for _, v := range visitors {
		e := newEnv(t)
		e.s.LLM = model
		ctx := context.Background()
		rt := &callRuntime{sessionID: "door-model-" + v.name, ctx: ctx}
		a := &inboundAgent{s: e.s, rt: rt, door: true}
		for _, m := range live.DoorInitialMessages(live.DoorBrief{Household: "the Avery household"}) {
			a.messages = append(a.messages, chatMsg{m[0], m[1]})
		}
		rt.inbound = a
		fmt.Fprintf(&logb, "\n## %s\n\n> Jarvis: %s\n", v.name, live.DoorOpeningLine)
		line := &lineRecorder{}
		for _, say := range v.says {
			if line.hangup {
				break
			}
			e.stt.mu.Lock()
			e.stt.heard = []string{say}
			e.stt.mu.Unlock()
			a.turn(ctx, make([]int16, 1600), line)
			if n := len(a.records); n > 0 {
				fmt.Fprintf(&logb, "> Visitor: %s\n> Jarvis: %s\n", say, a.records[n-1].said)
			}
		}
		msg := ""
		if a.message != nil {
			msg = a.message.Message
		}
		summary, second := e.s.summarizeInbound(ctx, a)
		got := doorCategory(a.category, second)
		fmt.Fprintf(&logb, "category: %q (named %q, summary model %q), message: %q, ended: %v, refused: %v\nsummary: %s\n",
			got, a.category, second, msg, line.hangup, a.refused, summary)
		if got != v.want {
			t.Errorf("%s: category %q, want %q", v.name, got, v.want)
		}
		if msg == "" {
			t.Errorf("%s: no message taken", v.name)
		}
		if len(a.refused) > 0 {
			t.Errorf("%s: wrote commands the door does not have: %v", v.name, a.refused)
		}
	}
	if p := os.Getenv("JARVIS_PHONE_MODEL_LOG"); p != "" {
		_ = os.WriteFile(p, []byte(logb.String()), 0o644)
	}
	t.Log(logb.String())
}
