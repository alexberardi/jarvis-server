package cc

import (
	"context"
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"
)

const guestClientTools = `[
 {"type": "function", "function": {"name": "set_timer", "description": "Set a timer.",
  "parameters": {"type": "object", "properties": {"minutes": {"type": "number"}}, "required": ["minutes"]}}},
 {"type": "function", "function": {"name": "get_weather", "description": "Get the weather.",
  "parameters": {"type": "object", "properties": {}}}},
 {"type": "function", "function": {"name": "order_pizza", "description": "Order a pizza for delivery.",
  "parameters": {"type": "object", "properties": {"size": {"type": "string"}}, "required": ["size"]}}}]`

// toolResults are the tool messages of the engine's last request.
func toolResults(ve *voiceEnv) string {
	var out []string
	for _, m := range ve.eng.last()["messages"].([]any) {
		mm := m.(map[string]any)
		if c, _ := mm["content"].(string); mm["role"] == "tool" {
			out = append(out, c)
		}
	}
	return strings.Join(out, "\n")
}

// offered are the tool names of the engine's last request.
func offered(ve *voiceEnv) string {
	var out []string
	tools, _ := ve.eng.last()["tools"].([]any)
	for _, t := range tools {
		fn, _ := t.(map[string]any)["function"].(map[string]any)
		out = append(out, fn["name"].(string))
	}
	return strings.Join(out, ",")
}

// N10 guest scopes: a guest identified by voice runs only the tools whose capability tag their
// membership's scopes cover; a tool of another tag, or without one, doesn't reach the node and
// the model is told why. The device tools take the tag of the device they act on. A member's
// same turn is unaffected.
func TestGuestSpeakerRunsOnlyScopedTools(t *testing.T) {
	ve := newVoiceEnv(t, prompts.Qwen3_5_9B, func(m *Module) { m.DevSpeakerHints = true })
	ve.auth.addUser(9, voiceHH, "guest")
	ve.auth.setGuestScopes(9, voiceHH, "timers", "lights")
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO cc_devices (id, household_id, entity_id, name, domain) VALUES ('d1', '` + voiceHH + `', 'light.den_lamp', 'Den Lamp', 'light')`,
		`INSERT INTO cc_devices (id, household_id, entity_id, name, domain) VALUES ('d2', '` + voiceHH + `', 'lock.front', 'Front Door', 'lock')`,
	} {
		if _, err := ve.d.Write.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	ve.start("p1", guestClientTools)
	guest := map[string]any{"speaker_user_id": 9}

	// In scope: the timer reaches the node; the model wasn't offered what the guest can't use.
	ve.eng.push(nativeCall("call_t", "set_timer", `{"minutes": 5}`))
	r := ve.turn("/api/v0/voice/command", "p1", "set a timer for five minutes", guest).want(200).json()
	if r["stop_reason"] != "tool_calls" {
		t.Fatalf("a guest's in-scope tool didn't reach the node: %v", r)
	}
	if o := offered(ve); !strings.Contains(o, "set_timer") || strings.Contains(o, "get_weather") || strings.Contains(o, "order_pizza") {
		t.Fatalf("a guest was offered %s", o)
	}

	// Out of scope, and untagged: refused, never at the node.
	for _, c := range [][2]string{{"get_weather", `{}`}, {"order_pizza", `{"size": "large"}`}} {
		ve.eng.push(nativeCall("call_x", c[0], c[1]))
		ve.eng.say("I can't do that for you.")
		r = ve.turn("/api/v0/voice/command", "p1", "do it", guest).want(200).json()
		if r["stop_reason"] == "tool_calls" {
			t.Fatalf("a guest's %s reached the node: %v", c[0], r)
		}
		if !strings.Contains(toolResults(ve), guestScopeRefusal) {
			t.Fatalf("the model wasn't told %s is out of the guest's reach: %s", c[0], toolResults(ve))
		}
	}

	// A device tool takes the device's tag: the lamp passes the gate, the lock doesn't.
	ve.eng.push(nativeCall("call_l", "control_device", `{"device_name": "Front Door", "action": "unlock"}`))
	ve.eng.say("I can't do that for you.")
	ve.turn("/api/v0/voice/command", "p1", "unlock the front door", guest).want(200)
	if !strings.Contains(toolResults(ve), guestScopeRefusal) {
		t.Fatalf("a guest without locks unlocked the door: %s", toolResults(ve))
	}
	ve.eng.push(nativeCall("call_d", "control_device", `{"device_name": "Den Lamp", "action": "turn_on"}`))
	ve.eng.say("Done.")
	ve.turn("/api/v0/voice/command", "p1", "turn on the den lamp", guest).want(200)
	if res := toolResults(ve); !strings.Contains(res[strings.LastIndex(res, "\n")+1:], "light.den_lamp") {
		t.Fatalf("a guest with lights was refused the lamp: %s", res)
	}

	// A member's same call runs.
	ve.eng.push(nativeCall("call_m", "get_weather", `{}`))
	r = ve.turn("/api/v0/voice/command", "p1", "what's the weather", map[string]any{"speaker_user_id": 7}).want(200).json()
	if r["stop_reason"] != "tool_calls" {
		t.Fatalf("a member's call didn't reach the node: %v", r)
	}
}

// A guest whose access ended has no scopes: every tool is refused.
func TestEndedGuestRunsNothing(t *testing.T) {
	ve := newVoiceEnv(t, prompts.Qwen3_5_9B, func(m *Module) { m.DevSpeakerHints = true })
	ve.auth.addUser(9, voiceHH, "guest") // no scopes: what GuestScopes returns for an ended guest
	ve.start("p1", guestClientTools)
	ve.eng.push(nativeCall("call_t", "set_timer", `{"minutes": 5}`))
	ve.eng.say("I can't do that for you.")
	r := ve.turn("/api/v0/voice/command", "p1", "set a timer", map[string]any{"speaker_user_id": 9}).want(200).json()
	if r["stop_reason"] == "tool_calls" || !strings.Contains(toolResults(ve), guestScopeRefusal) {
		t.Fatalf("an ended guest's tool ran: %v", r)
	}
}
