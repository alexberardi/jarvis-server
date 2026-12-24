package cc

import (
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"
)

const orderTools = `[
 {"type": "function", "function": {"name": "order_pizza", "description": "Order a pizza for delivery.",
  "parameters": {"type": "object", "properties": {"size": {"type": "string"}}, "required": ["size"]}},
  "keywords": ["pizza", "order"]}]`

// N10: a child keeps their voice profile, so speaker ID names them at a shared node; a purchase
// tool the model calls on their turn doesn't reach the node, and the model is told why. A
// member's same turn hands the call to the node as before.
func TestChildSpeakerCantBuyByVoice(t *testing.T) {
	ve := newVoiceEnv(t, prompts.Qwen3_5_9B, func(m *Module) { m.DevSpeakerHints = true })
	ve.auth.addUser(9, voiceHH, "child")
	ve.start("p1", orderTools)

	ve.eng.push(nativeCall("call_o1", "order_pizza", `{"size": "large"}`))
	ve.eng.say("I can't order that for you.")
	r := ve.turn("/api/v0/voice/command", "p1", "order a large pizza", map[string]any{"speaker_user_id": 9}).want(200).json()
	if r["stop_reason"] == "tool_calls" {
		t.Fatalf("a child's purchase reached the node: %v", r)
	}
	told := false
	for _, m := range ve.eng.last()["messages"].([]any) {
		mm := m.(map[string]any)
		if c, _ := mm["content"].(string); mm["role"] == "tool" && strings.Contains(c, "can't buy things") {
			told = true
		}
	}
	if !told {
		t.Fatal("the model wasn't told a child can't buy things")
	}

	ve.eng.push(nativeCall("call_o2", "order_pizza", `{"size": "large"}`))
	r = ve.turn("/api/v0/voice/command", "p1", "order a large pizza", map[string]any{"speaker_user_id": 7}).want(200).json()
	if r["stop_reason"] != "tool_calls" {
		t.Fatalf("a member's purchase didn't reach the node: %v", r)
	}
}
