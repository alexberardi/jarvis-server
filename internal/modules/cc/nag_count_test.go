package cc

import (
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"

	tf "github.com/alexberardi/jarvis-server/internal/modules/cc/textfilter"
)

// The invalid-parameter nag reads "[INVALID_PARAM_RETRY 1/2] …": counting it by the bare tag
// found none, so a bad argument was nagged until the tool loop's limit (24 s of "On it.").
func TestInvalidParamNagsAreCounted(t *testing.T) {
	msgs := []chatMsg{sysMsg(invalidParamRetry(1, 2, []string{"add_event.start expected datetime"}))}
	if n := countNags(msgs, nagInvalid); n != 1 {
		t.Fatalf("countNags = %d, want 1", n)
	}
	if n := countNags([]chatMsg{sysMsg(tf.InvalidParamRetryNag(2, 2, nil))}, nagInvalid); n != 1 {
		t.Fatalf("countNags = %d, want 1", n)
	}
}

func invalidNags(reqs []map[string]any) int {
	n := 0
	for _, r := range reqs {
		msgs := messagesOf(r)
		if len(msgs) == 0 {
			continue
		}
		last := msgs[len(msgs)-1]
		if c, _ := last["content"].(string); last["role"] == "system" && strings.HasPrefix(c, nagInvalid) {
			n++
		}
	}
	return n
}

// The budget is per turn: an earlier turn's nags don't use up the next turn's.
func TestInvalidParamBudgetIsPerTurn(t *testing.T) {
	ce := newChatEnv(t, prompts.Qwen3_5_9B)
	ce.pub.tools = `{"client_tools": ` + weatherTool + `, "available_commands": [{"command_name":"get_weather",` +
		`"parameters":[{"name":"city","type":"string"},{"name":"days","type":"int"}]}], "installed_packages": []}`
	ce.pub.toolReply = `{"output": {"success": true, "message": "Sunny."}}`
	cid := ce.warm("tok-7")
	bad := engineReply{toolCalls: []map[string]any{{"id": "bad", "type": "function",
		"function": map[string]any{"name": "get_weather", "arguments": `{"city": "Boston", "days": "two"}`}}}}
	for turn := 1; turn <= 2; turn++ {
		before := len(ce.eng.requests())
		ce.eng.push(bad)
		ce.eng.push(bad)
		ce.eng.push(bad)
		ce.eng.say("Sunny.")
		ce.chat("tok-7", map[string]any{"message": "weather in boston for two days", "conversation_id": cid})
		clearScript(ce)
		if n := invalidNags(ce.eng.requests()[before:]); n == 0 {
			t.Fatalf("turn %d: no invalid-param nag", turn)
		}
	}
}
