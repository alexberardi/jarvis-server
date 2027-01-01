package llm

import "testing"

// A remote that takes llama-server's thinking controls (remote_thinking) gets them; any other
// remote gets none: OpenAI answers 400 to a parameter it doesn't know.
func TestApplyThinkingToARemoteThatTakesIt(t *testing.T) {
	off, mt := 0, 100
	p := chatPayload{MaxTokens: &mt}
	p.applyThinking(&off, "", Endpoint{Remote: true})
	if p.ChatTemplateKwargs != nil || p.ReasoningBudget != nil {
		t.Errorf("a plain remote got thinking controls: %+v", p)
	}
	p = chatPayload{MaxTokens: &mt}
	p.applyThinking(&off, "", Endpoint{Remote: true, ThinkingControls: true})
	if p.ChatTemplateKwargs["enable_thinking"] != false || p.ReasoningBudget == nil || *p.ReasoningBudget != 0 {
		t.Errorf("a remote that takes them got %+v", p)
	}
	n := 512
	p = chatPayload{MaxTokens: &mt}
	p.applyThinking(&n, "", Endpoint{Remote: true, ThinkingControls: true})
	if !p.ChatTemplateKwargs["enable_thinking"] || p.ReasoningBudgetTokens == nil || *p.ReasoningBudgetTokens != 512 {
		t.Errorf("thinking on for a remote that takes it: %+v", p)
	}
	p = chatPayload{MaxTokens: &mt}
	p.applyThinking(&off, "", Endpoint{Remote: true, ThinkingControls: true, API: APIAnthropic})
	if p.ChatTemplateKwargs != nil {
		t.Errorf("the Anthropic API got llama's controls: %+v", p)
	}
}

// gpt-5.x and gpt-6 take no temperature, and function tools only with reasoning_effort "none".
func TestApplyThinkingGPT6(t *testing.T) {
	temp, off := 0.4, 0
	for _, c := range []struct {
		name   string
		tools  []Tool
		budget *int
		effort string
	}{
		{"plain chat", nil, nil, ""},
		{"thinking off", nil, &off, "none"},
		{"tools", []Tool{{Type: "function"}}, nil, "none"},
	} {
		p := chatPayload{Model: "gpt-6-luna", Temperature: &temp, Tools: c.tools}
		p.applyThinking(c.budget, "", Endpoint{Remote: true})
		if p.Temperature != nil || p.ReasoningEffort != c.effort {
			t.Errorf("%s: temperature %v effort %q, want nil %q", c.name, p.Temperature, p.ReasoningEffort, c.effort)
		}
	}
	for _, m := range []string{"gpt-5.6-luna", "gpt-5.4-mini", "openai/gpt-6.1-terra"} {
		p := chatPayload{Model: m, Tools: []Tool{{Type: "function"}}}
		p.applyThinking(nil, "", Endpoint{Remote: true})
		if p.ReasoningEffort != "none" {
			t.Errorf("%s with tools: effort %q, want none", m, p.ReasoningEffort)
		}
	}
	p := chatPayload{Model: "gpt-5-mini", Tools: []Tool{{Type: "function"}}}
	p.applyThinking(&off, "", Endpoint{Remote: true})
	if p.ReasoningEffort != "low" {
		t.Errorf("gpt-5 keeps low: %q", p.ReasoningEffort)
	}
}
