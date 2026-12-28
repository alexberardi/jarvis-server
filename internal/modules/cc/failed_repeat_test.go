package cc

import (
	"strings"
	"testing"
)

// #243: a call that failed is not run again with the same arguments. The first repeat gets the
// earlier failure back inline, the second ends the turn: the model answers with tools off.
func TestFailedCallNotRepeated(t *testing.T) {
	ce, cid := forceEnv(t)
	ce.pub.toolReply = `{"output": {"success": false, "error": "calendar not connected"}}`
	before := len(ce.eng.requests())
	for i := 0; i < 3; i++ {
		ce.eng.push(weatherCall("call_f" + string(rune('1'+i))))
	}
	ce.eng.say("I couldn't check the weather: the calendar isn't connected.")
	frames := ce.chat("tok-7", map[string]any{"message": "check the weather in boston", "conversation_id": cid})
	reqs := ce.eng.requests()[before:]
	if n := len(ce.pub.commands("tool_call")); n != 1 {
		t.Fatalf("%d tool_call commands reached the node, want 1", n)
	}
	if len(reqs) != 4 {
		t.Fatalf("%d LLM requests, want 4", len(reqs))
	}
	if s := fmtMessages(reqs[2]); !strings.Contains(s, nagFailedRepeat) || !strings.Contains(s, "calendar not connected") {
		t.Fatalf("the repeat did not get the earlier failure back: %s", s)
	}
	if tc, _ := reqs[3]["tool_choice"].(string); tc != "none" {
		t.Fatalf("the second repeat did not turn tools off: tool_choice %v", reqs[3]["tool_choice"])
	}
	if f := lastFrame(t, frames); f["full_text"] != "I couldn't check the weather: the calendar isn't connected." {
		t.Fatalf("done %v", f)
	}
}

// A model that keeps calling with tools off (text mode reads none) is stopped: still one node run.
func TestFailedCallRepeatStops(t *testing.T) {
	ce, cid := forceEnv(t)
	ce.pub.toolReply = `{"output": {"success": false, "error": "calendar not connected"}}`
	before := len(ce.eng.requests())
	for i := 0; i < 4; i++ {
		ce.eng.push(weatherCall("call_s" + string(rune('1'+i))))
	}
	frames := ce.chat("tok-7", map[string]any{"message": "check the weather in boston", "conversation_id": cid})
	if n := len(ce.pub.commands("tool_call")); n != 1 {
		t.Fatalf("%d tool_call commands reached the node, want 1", n)
	}
	if n := len(ce.eng.requests()) - before; n != 4 {
		t.Fatalf("%d LLM requests, want 4", n)
	}
	if f := lastFrame(t, frames); f["full_text"] != maxIterationsFallback {
		t.Fatalf("done %v", f)
	}
}

// Changed arguments after a failure still reach the node.
func TestFailedCallChangedArgsRuns(t *testing.T) {
	ce, cid := forceEnv(t)
	ce.pub.toolReply = `{"output": {"success": false, "error": "unknown city"}}`
	ce.eng.push(weatherCall("call_a1"))
	ce.eng.push(engineReply{toolCalls: []map[string]any{{"id": "call_a2", "type": "function",
		"function": map[string]any{"name": "get_weather", "arguments": `{"city": "Boston, MA"}`}}}})
	ce.eng.say("No luck with the weather.")
	ce.chat("tok-7", map[string]any{"message": "check the weather in boston", "conversation_id": cid})
	if n := len(ce.pub.commands("tool_call")); n != 2 {
		t.Fatalf("%d tool_call commands reached the node, want 2", n)
	}
}

// A call answered not_executed beside a refused repeat never ran: called again alone, it runs.
func TestFailedCallSiblingRunsLater(t *testing.T) {
	ce, cid := forceEnv(t)
	ce.pub.toolReply = `{"output": {"success": false, "error": "unknown city"}}`
	ce.eng.push(weatherCall("call_b1"))
	ce.eng.push(engineReply{toolCalls: []map[string]any{
		{"id": "call_b2", "type": "function", "function": map[string]any{"name": "get_weather", "arguments": `{"city": "Boston"}`}},
		{"id": "call_b3", "type": "function", "function": map[string]any{"name": "get_weather", "arguments": `{"city": "Boston, MA"}`}}}})
	ce.eng.push(engineReply{toolCalls: []map[string]any{{"id": "call_b4", "type": "function",
		"function": map[string]any{"name": "get_weather", "arguments": `{"city": "Boston, MA"}`}}}})
	ce.eng.say("No luck with the weather.")
	ce.chat("tok-7", map[string]any{"message": "check the weather in boston", "conversation_id": cid})
	if n := len(ce.pub.commands("tool_call")); n != 2 {
		t.Fatalf("%d tool_call commands reached the node, want 2", n)
	}
}
