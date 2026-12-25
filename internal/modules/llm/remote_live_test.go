package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/llm/livetest"
)

// TestRemoteLive talks to the real cloud APIs: every provider with a JARVIS_TEST_<NAME>_KEY
// (livetest; CI: the cloud-live workflow). Each gets the requests jarvisd makes of a remote
// label, so a parameter a provider refuses ("Unsupported parameter: 'max_tokens'"), a
// thinking level it doesn't take or a history it won't accept fails here, not at a user.
func TestRemoteLive(t *testing.T) {
	ps := livetest.Providers()
	if len(ps) == 0 {
		t.Skip("set JARVIS_TEST_{ANTHROPIC,OPENAI,GEMINI}_KEY to run against the cloud APIs")
	}
	for _, p := range ps {
		t.Run(p.Name, func(t *testing.T) {
			remoteLiveChecks(t, &livetest.Busy{}, Endpoint{BaseURL: p.BaseURL, APIKey: p.Key, Model: p.Model, Remote: true, API: p.API})
		})
		// Claude Sonnet 5.5 too, whatever the provider's model: it refuses thinking "disabled" and
		// a forced tool_choice, which the Anthropic translation must avoid (anthropic.go).
		if p.Name == "anthropic" && p.Model != sonnet55 {
			t.Run(p.Name+"/"+sonnet55, func(t *testing.T) {
				remoteLiveChecks(t, &livetest.Busy{}, Endpoint{BaseURL: p.BaseURL, APIKey: p.Key, Model: sonnet55, Remote: true, API: p.API})
			})
		}
	}
}

const sonnet55 = "claude-sonnet-5-5"

// liveAttempts is how many times a live check runs before it fails (livetest.Busy.Retry).
const liveAttempts = 3

func remoteLiveChecks(t *testing.T, busy *livetest.Busy, ep Endpoint) {
	s := NewService(ServiceConfig{Resolver: &fakeResolver{eps: map[string]Endpoint{LabelLive: ep}, err: map[string]error{}},
		HTTPClient: busy.Client(), Log: quietLog()})
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	tools := []Tool{{Type: "function", Function: ToolFunction{Name: "get_weather", Description: "Current weather for a city",
		Parameters: json.RawMessage(`{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}`)}}}
	weatherQ := []Message{msg("system", "Always use the get_weather tool for weather questions."), msg("user", "What's the weather in Paris?")}
	weatherResult := TextContent(`{"weather":"sunny, 21C"}`)

	// wantToolCall checks a tool call is well formed: an id, get_weather, a JSON object with a city.
	wantToolCall := func(calls []ToolCall) error {
		if len(calls) == 0 || calls[0].ID == "" || calls[0].Function.Name != "get_weather" {
			return fmt.Errorf("no get_weather call: %+v", calls)
		}
		var args struct {
			City string `json:"city"`
		}
		if err := json.Unmarshal([]byte(calls[0].Function.Arguments), &args); err != nil || args.City == "" {
			return fmt.Errorf("arguments %q: %v", calls[0].Function.Arguments, err)
		}
		return nil
	}
	// check runs a subtest through busy.Retry: a live model's one-off (an overload, a timeout,
	// a text answer where it usually calls the tool) gets another try; a refusal fails every time.
	check := func(name string, f func(t *testing.T) error) {
		t.Run(name, func(t *testing.T) { busy.Retry(t, liveAttempts, func() error { return f(t) }) })
	}

	// 256 tokens, not 32: a reasoning model (gpt-6-luna) spends some thinking before it answers.
	check("chat", func(t *testing.T) error {
		r, err := s.Chat(ctx, ChatRequest{Messages: []Message{msg("system", "Answer in one word."), msg("user", "What colour is the sky on a clear day?")},
			MaxTokens: ptr(256)})
		if err != nil {
			return err
		}
		if r.Content == "" || r.FinishReason != "stop" || r.Usage.PromptTokens == 0 || r.Usage.CompletionTokens == 0 {
			return fmt.Errorf("%+v", r)
		}
		t.Logf("chat: %q %+v", r.Content, r.Usage)
		return nil
	})

	// cc turns thinking off (budget 0) for voice: each provider's lowest setting must be accepted.
	check("thinking off", func(t *testing.T) error {
		r, err := s.Chat(ctx, ChatRequest{Messages: []Message{msg("user", "Say hello.")}, MaxTokens: ptr(64), ReasoningBudget: ptr(0), Temperature: ptr(0.4)})
		if err != nil {
			return err
		}
		if r.Content == "" {
			return fmt.Errorf("empty answer: %+v", r)
		}
		return nil
	})

	// cc's call-now nag sends tool_choice "required": every provider must take it (a model that
	// refuses a forced choice gets auto) and still call the tool.
	check("forced tool choice", func(t *testing.T) error {
		r, err := s.Chat(ctx, ChatRequest{Messages: weatherQ, Tools: tools, ToolChoice: json.RawMessage(`"required"`), MaxTokens: ptr(256)})
		if err != nil {
			return err
		}
		return wantToolCall(r.ToolCalls)
	})

	// A model may look the weather up a second time after the first result (a valid choice): it
	// gets the same result once more, then must answer in text.
	check("tool round trip", func(t *testing.T) error {
		msgs := append([]Message{}, weatherQ...)
		for round := 0; ; round++ {
			r, err := s.Chat(ctx, ChatRequest{Messages: msgs, Tools: tools, MaxTokens: ptr(256)})
			if err != nil {
				return err
			}
			if round > 0 && r.FinishReason == "stop" && len(r.ToolCalls) == 0 && r.Content != "" {
				t.Logf("round trip: %q", r.Content)
				return nil
			}
			if round == 2 || r.FinishReason != "tool_calls" {
				return fmt.Errorf("round %d: finish %q: %+v", round, r.FinishReason, r)
			}
			if err := wantToolCall(r.ToolCalls); err != nil {
				return err
			}
			msgs = append(msgs, Message{Role: "assistant", Content: TextContent(r.Content), ToolCalls: r.ToolCalls})
			for _, tc := range r.ToolCalls {
				msgs = append(msgs, Message{Role: "tool", ToolCallID: tc.ID, Content: weatherResult})
			}
		}
	})

	// cc's history keeps no vendor data on tool calls, and an earlier turn may have come from
	// another model: a tool call without a Gemini thought signature must still be accepted.
	check("history tool call from elsewhere", func(t *testing.T) error {
		msgs := append(append([]Message{}, weatherQ...),
			Message{Role: "assistant", Content: TextContent(""), ToolCalls: []ToolCall{{ID: "call_hist1", Type: "function",
				Function: FunctionCall{Name: "get_weather", Arguments: `{"city":"Paris"}`}}}},
			Message{Role: "tool", ToolCallID: "call_hist1", Content: weatherResult},
			msg("assistant", "It's sunny and 21C in Paris."),
			msg("user", "And in Rome?"))
		r, err := s.Chat(ctx, ChatRequest{Messages: msgs, Tools: tools, MaxTokens: ptr(256)})
		if err != nil {
			return err
		}
		return wantToolCall(r.ToolCalls)
	})

	check("stream tool call", func(t *testing.T) error {
		ch, err := s.Stream(ctx, ChatRequest{Messages: weatherQ, Tools: tools, MaxTokens: ptr(256)})
		if err != nil {
			return err
		}
		var last Frame
		for f := range ch {
			last = f
		}
		if !last.Done || last.Err != "" || last.FinishReason != "tool_calls" || len(last.ToolCalls) == 0 {
			return fmt.Errorf("final frame %+v", last)
		}
		tc := last.ToolCalls[0]
		if tc.ID == nil || *tc.ID == "" || tc.Name == nil || *tc.Name != "get_weather" || !json.Valid([]byte(tc.Arguments)) {
			return fmt.Errorf("tool call %+v", tc)
		}
		t.Logf("streamed tool call: %s %s", *tc.Name, tc.Arguments)
		return nil
	})

	check("stream text", func(t *testing.T) error {
		ch, err := s.Stream(ctx, ChatRequest{Messages: []Message{msg("user", "Count from one to five in words.")}, MaxTokens: ptr(128)})
		if err != nil {
			return err
		}
		text := ""
		var last Frame
		for f := range ch {
			text += f.Delta
			last = f
		}
		if !last.Done || last.Err != "" || text == "" {
			return fmt.Errorf("streamed %q, final frame %+v", text, last)
		}
		return nil
	})
}
