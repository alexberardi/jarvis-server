package cc

import (
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"
)

const musicTools = `[
 {"type": "function", "function": {"name": "play_music", "description": "Play music.",
  "parameters": {"type": "object", "properties": {"query": {"type": "string"}}, "required": ["query"]}},
  "keywords": ["play", "music"]}]`

// N10: a child's turn tells the model to keep it suitable for a child, and the node's tool call
// carries content_filter so a music command asks its provider for non-explicit tracks. A
// member's turn gets neither.
func TestChildSpeakerGetsSuitableContent(t *testing.T) {
	ve := newVoiceEnv(t, prompts.Qwen3_5_9B, func(m *Module) { m.DevSpeakerHints = true })
	ve.auth.addUser(9, voiceHH, "child")
	ve.start("p1", musicTools)

	hasBlock := func() bool {
		for _, m := range ve.eng.last()["messages"].([]any) {
			mm := m.(map[string]any)
			if c, _ := mm["content"].(string); mm["role"] == "system" && strings.Contains(c, prompts.ChildBlock) {
				return true
			}
		}
		return false
	}
	filter := func(r map[string]any) any {
		info, _ := r["request_information"].(map[string]any)
		return info["content_filter"]
	}

	ve.eng.push(nativeCall("call_c1", "play_music", `{"query": "pop"}`))
	r := ve.turn("/api/v0/voice/command", "p1", "play some pop", map[string]any{"speaker_user_id": 9}).want(200).json()
	if r["stop_reason"] != "tool_calls" || filter(r) != "no_explicit" {
		t.Fatalf("a child's music call lacks content_filter: %v", r)
	}
	if !hasBlock() {
		t.Fatal("the model wasn't told it's speaking with a child")
	}
	ve.eng.say("Playing pop.")
	r = ve.do("POST", "/api/v0/voice/command/continue", map[string]any{"conversation_id": "p1",
		"tool_results": []any{map[string]any{"tool_call_id": "call_c1", "output": map[string]any{"success": true}}}},
		ve.node.h()).want(200).json()
	if filter(r) != "no_explicit" {
		t.Fatalf("a child's continue lacks content_filter: %v", r)
	}

	ve.start("p3", musicTools)
	ve.eng.push(nativeCall("call_c3", "play_music", `{"query": "pop"}`))
	r = ve.turn("/api/v0/voice/command/stream", "p3", "play some pop", map[string]any{"speaker_user_id": 9}).want(202).json()
	if filter(r) != "no_explicit" {
		t.Fatalf("a child's streamed music call lacks content_filter: %v", r)
	}

	ve.start("p2", musicTools)
	ve.eng.push(nativeCall("call_c2", "play_music", `{"query": "pop"}`))
	r = ve.turn("/api/v0/voice/command", "p2", "play some pop", map[string]any{"speaker_user_id": 7}).want(200).json()
	if r["stop_reason"] != "tool_calls" {
		t.Fatalf("a member's music call didn't reach the node: %v", r)
	}
	if _, ok := r["request_information"].(map[string]any)["content_filter"]; ok {
		t.Fatalf("a member's turn has content_filter: %v", r)
	}
	if hasBlock() {
		t.Fatal("a member's turn has the child block")
	}
}
