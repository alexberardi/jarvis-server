package cc

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"
	"github.com/alexberardi/jarvis-server/internal/modules/llm"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/livetest"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
)

// liveResolver serves one remote endpoint for every label, as a remote live label does.
type liveResolver struct{ ep llm.Endpoint }

func (r liveResolver) Resolve(context.Context, string) (llm.Endpoint, error) { return r.ep, nil }

// TestCloudLive runs real voice turns through the command center against each cloud
// provider with a key (livetest; CI: the cloud-live workflow): the Cloud prompt, the dev
// node's whole tool set plus the server tools, a client tool round trip on the blocking
// routes, then a second one on the streaming routes with the first still in the history.
// It fails where a user would: a tool schema the provider refuses, a malformed tool call, a
// history it won't take back (Gemini's thought signatures) or a stream that parses empty.
func TestCloudLive(t *testing.T) {
	ps := livetest.Providers()
	if len(ps) == 0 {
		t.Skip("set JARVIS_TEST_{ANTHROPIC,OPENAI,GEMINI}_KEY to run against the cloud APIs")
	}
	inputs := goldenPrompts(t, "_inputs.json")
	nodeDev := og2(og2(inputs, "tool_sets").(*pyjson.Object), "node_dev").([]any)
	var weather []any
	if err := json.Unmarshal([]byte(weatherTool), &weather); err != nil {
		t.Fatal(err)
	}
	clientTools := pyjson.Compact(append(append([]any{}, nodeDev...), weather...))

	for _, p := range ps {
		t.Run(p.Name, func(t *testing.T) {
			busy := &livetest.Busy{}
			res := liveResolver{llm.Endpoint{BaseURL: p.BaseURL, APIKey: p.Key, Model: p.Model, Remote: true, API: p.API}}
			// Each attempt gets a fresh command center, so a failed one leaves no history behind.
			busy.Retry(t, 3, func() error {
				ve := newVoiceEnv(t, prompts.Cloud, func(m *Module) {
					m.LLM, m.Endpoints = llm.NewService(llm.ServiceConfig{Resolver: res, HTTPClient: busy.Client()}), res.Resolve
				})
				ve.start("live", clientTools)
				return cloudLiveTurns(t, ve)
			})
		})
	}
}

// cloudLiveTurns is one attempt of TestCloudLive's turns for one provider.
func cloudLiveTurns(t *testing.T, ve *voiceEnv) error {
	// Blocking: a client tool call, then the formatting call after its result. Milk on a list
	// is a list tool's job, and the node has three that fit.
	r := ve.turn("/api/v0/voice/command", "live", "add milk to my todo list", nil)
	if r.status != 200 {
		return fmt.Errorf("command: status %d: %s", r.status, r.body)
	}
	call, err := liveToolCall(r.json(), "todo_list", "shopping_list", "act_on_items")
	if err != nil {
		return err
	}
	r = ve.do("POST", "/api/v0/voice/command/continue", map[string]any{"conversation_id": "live",
		"tool_results": []any{map[string]any{"tool_call_id": call["id"], "output": map[string]any{"success": true, "items": []string{"milk"}}}}},
		ve.node.h())
	if r.status != 200 {
		return fmt.Errorf("continue: status %d: %s", r.status, r.body)
	}
	b := r.json()
	if msg, _ := b["assistant_message"].(string); msg == "" {
		return fmt.Errorf("no answer after the list result: %v", b)
	}
	t.Logf("list: %v", b["assistant_message"])

	// Streaming, with the list round in the history. Any tool will do: a model may look the
	// weather up with quick_search instead (gpt-5-nano does); the call must be well formed.
	r = ve.turn("/api/v0/voice/command/stream", "live", "what's the weather in Paris today?", nil)
	if r.status != 202 {
		return fmt.Errorf("command stream: status %d: %s", r.status, r.body)
	}
	if call, err = liveToolCall(r.json()); err != nil {
		return err
	}
	r = ve.do("POST", "/api/v0/voice/command/continue/stream", map[string]any{"conversation_id": "live",
		"tool_results": []any{map[string]any{"tool_call_id": call["id"], "output": map[string]any{"conditions": "sunny", "temp_c": 21}}}},
		ve.node.h())
	if r.status != 200 || len(r.body) == 0 {
		return fmt.Errorf("continue stream: status %d, the answer after the weather result: %q", r.status, r.body)
	}
	t.Logf("weather: %s", r.body)
	return nil
}

// liveToolCall is the response's first call to one of names (any call for none), with
// JSON-object arguments.
func liveToolCall(r map[string]any, names ...string) (map[string]any, error) {
	calls, _ := r["tool_calls"].([]any)
	for _, c := range calls {
		call, _ := c.(map[string]any)
		fn, _ := call["function"].(map[string]any)
		name, _ := fn["name"].(string)
		if len(names) > 0 && !slices.Contains(names, name) {
			continue
		}
		var args map[string]any
		raw, _ := fn["arguments"].(string)
		if id, _ := call["id"].(string); id == "" || json.Unmarshal([]byte(raw), &args) != nil {
			return nil, fmt.Errorf("malformed %s call: %v", name, call)
		}
		return call, nil
	}
	return nil, fmt.Errorf("no call to any of %v (stop %v): %v", names, r["stop_reason"], r)
}
