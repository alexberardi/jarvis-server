package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
)

// The Anthropic Messages API dialect (remote_api=anthropic): a remote label pointed at
// https://api.anthropic.com is spoken to natively at POST /v1/messages. Everything around
// the client stays OpenAI-shaped (chatPayload in, completion / streamResult out); this file
// is the seam. The rules follow the translation in jarvis-llm-proxy-api#75.
//
// Outbound: system messages become the top-level "system", tool calls and tool results
// become tool_use / tool_result blocks, consecutive same-role messages merge (parallel tool
// results must share one user message), max_tokens is always sent, and the sampling knobs
// are not (current Claude models reject temperature/top_p).
// Inbound: text blocks concatenate, tool_use blocks become tool calls with JSON-string
// arguments, stop_reason maps onto finish_reason, and cache tokens count as prompt tokens.
//
// Prompt caching: a cache entry is a prefix (tools, then system, then messages) up to a
// marked block, read back at a fraction of the input price by the next request that starts
// with the same bytes. Three places are marked: the first system message (with the tools
// before it: a conversation's pinned prompt), the end of the request when another request
// will extend it (a tool round trip), and a part's CachePrefix (the caller's own repeat).
// Later system messages (a turn's clock and speaker blocks) go in a second system block
// after the marked one, so they never break the pinned prompt's entry.

// anthropicVersion is the anthropic-version header every request carries.
const anthropicVersion = "2023-06-01"

// anthropicDefaultMaxTokens is max_tokens when the request sets none: the Messages API
// requires it and the module has no deployment-wide default.
const anthropicDefaultMaxTokens = 4096

// alwaysThinkingModels: thinking is always on for these and {"type":"disabled"} is a 400, so
// the key is omitted (Claude Opus 5.5 too: effort low is its "thinking off"). Their tool round
// trips would need thinking-block replay, which the OpenAI-shaped history can't carry: not
// supported.
var alwaysThinkingModels = []string{"fable", "mythos", "opus-5-5"}

// betweenToolsModels reject {"type":"disabled"} with a 400 and turn thinking off with
// {"type":"between_tools"} instead (Claude Sonnet 5.5; accepted at effort high or below, which
// is every effort reasoning_effort carries here).
var betweenToolsModels = []string{"sonnet-5-5"}

// effortModels take output_config.effort; every one takes low, medium and high (the request's
// Effort, sent only with thinking off). Older models (Haiku 4.5, Sonnet 4.5, 3.x) answer 400 to the key.
// shortcut: matched by name; add new families here.
var effortModels = []string{"opus-4-5", "opus-4-6", "opus-4-7", "opus-4-8", "sonnet-4-6",
	"opus-5", "sonnet-5", "haiku-5", "fable", "mythos"}

// noForcedToolModels reject a forced tool_choice ({"type":"any"} or a named tool) with a 400;
// a forced choice goes to them as auto, the closest they take.
var noForcedToolModels = []string{"sonnet-5-5", "opus-5-5", "fable-5-1", "fable-5-2", "mythos-5-1", "mythos-5-2"}

// anthropicRequest is the POST /v1/messages body.
type anthropicRequest struct {
	Model     string             `json:"model"`
	System    []anthropicBlock   `json:"system,omitempty"`
	Messages  []anthropicMessage `json:"messages"`
	MaxTokens int                `json:"max_tokens"`
	Stream    bool               `json:"stream"`
	Thinking  *anthropicThinking `json:"thinking,omitempty"`
	// OutputConfig carries effort: how much the model thinks and writes (Sonnet 5.5's default
	// is high; low is Anthropic's advice for chat).
	OutputConfig *anthropicOutputConfig `json:"output_config,omitempty"`
	Tools        []anthropicTool        `json:"tools,omitempty"`
	ToolChoice   json.RawMessage        `json:"tool_choice,omitempty"`
}

type anthropicThinking struct {
	Type string `json:"type"`
}

type anthropicOutputConfig struct {
	Effort string `json:"effort"`
}

type anthropicMessage struct {
	Role    string           `json:"role"`
	Content []anthropicBlock `json:"content"`
}

// anthropicBlock is one request content block: text, image, tool_use or tool_result.
type anthropicBlock struct {
	Type      string           `json:"type"`
	Text      string           `json:"text,omitempty"`
	Source    *anthropicSource `json:"source,omitempty"`
	ID        string           `json:"id,omitempty"`
	Name      string           `json:"name,omitempty"`
	Input     json.RawMessage  `json:"input,omitempty"`
	ToolUseID string           `json:"tool_use_id,omitempty"`
	// Content is a tool_result's content: a string, or text and image blocks.
	Content      any             `json:"content,omitempty"`
	CacheControl *anthropicCache `json:"cache_control,omitempty"`
}

// anthropicCache marks the end of a cached prefix (the default 5-minute entry: each read
// renews it, and a longer one costs twice as much to write).
type anthropicCache struct {
	Type string `json:"type"`
}

var cacheMark = &anthropicCache{Type: "ephemeral"}

// maxCachePrefixes is how many CachePrefix marks a request keeps: a request takes four
// marks, and the system prompt and the request's end have one each.
const maxCachePrefixes = 2

type anthropicSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

type anthropicTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

var emptySchema = json.RawMessage(`{"type":"object","properties":{}}`)

// anthropicBody translates an OpenAI-shaped payload into a Messages body. A tool message
// without tool_call_id, or nothing left to send, is the caller's 400.
func anthropicBody(p *chatPayload) (*anthropicRequest, error) {
	system, msgs, err := anthropicMessages(p.Messages)
	if err != nil {
		return nil, err
	}
	if len(msgs) == 0 {
		return nil, apiErr(400, "invalid_request_error", "Anthropic request needs at least one user or assistant message")
	}
	markCache(msgs, len(p.Tools) > 0)
	r := &anthropicRequest{Model: p.Model, System: system, Messages: msgs, MaxTokens: anthropicDefaultMaxTokens, Stream: p.Stream}
	if p.MaxTokens != nil && *p.MaxTokens > 0 {
		r.MaxTokens = *p.MaxTokens
	}
	switch {
	case modelIn(p.Model, alwaysThinkingModels):
	case modelIn(p.Model, betweenToolsModels):
		r.Thinking = &anthropicThinking{Type: "between_tools"}
	default:
		// Omitted, Claude 5 models think adaptively, and thinking blocks would then have to be
		// replayed on the tool-result round trip.
		r.Thinking = &anthropicThinking{Type: "disabled"}
	}
	if p.ReasoningEffort != "" && modelIn(p.Model, effortModels) {
		r.OutputConfig = &anthropicOutputConfig{Effort: p.ReasoningEffort}
	}
	if len(p.Tools) > 0 {
		r.Tools = anthropicTools(p.Tools)
		r.ToolChoice = anthropicToolChoice(p.ToolChoice)
		if modelIn(p.Model, noForcedToolModels) && forced(r.ToolChoice) {
			r.ToolChoice = json.RawMessage(`{"type":"auto"}`)
		}
	}
	return r, nil
}

// markCache keeps the first maxCachePrefixes CachePrefix marks and marks the request's last
// block when a later request will start with this one: it carries tools (the answer may be
// a tool call, sent back with its result) or already holds an assistant turn. A one-off
// request gets no end mark: writing an entry costs more than plain input, and nothing would
// read it.
func markCache(msgs []anthropicMessage, tools bool) {
	prefixes, extends := 0, tools
	for i := range msgs {
		extends = extends || msgs[i].Role == "assistant"
		for j := range msgs[i].Content {
			if b := &msgs[i].Content[j]; b.CacheControl != nil {
				if prefixes++; prefixes > maxCachePrefixes {
					b.CacheControl = nil
				}
			}
		}
	}
	if !extends {
		return
	}
	last := msgs[len(msgs)-1].Content
	last[len(last)-1].CacheControl = cacheMark
}

// modelIn reports whether a model id contains one of the names, ignoring case.
func modelIn(model string, names []string) bool {
	m := strings.ToLower(model)
	return slices.ContainsFunc(names, func(s string) bool { return strings.Contains(m, s) })
}

// forced reports whether a translated tool_choice forces a tool call (any, or a named tool).
func forced(choice json.RawMessage) bool {
	var o struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(choice, &o) == nil && (o.Type == "any" || o.Type == "tool")
}

// anthropicMessages splits OpenAI messages into the system blocks and Messages turns. The
// first system message is its own block, marked for the cache; the others join in a second.
func anthropicMessages(in []Message) ([]anthropicBlock, []anthropicMessage, error) {
	var system []string
	var out []anthropicMessage
	add := func(role string, blocks []anthropicBlock) {
		switch {
		case len(blocks) == 0:
			// An empty message is a 400.
		case len(out) == 0 && role == "assistant":
			// The first message must be the user's; a replayed greeting is dropped.
		case len(out) > 0 && out[len(out)-1].Role == role:
			out[len(out)-1].Content = append(out[len(out)-1].Content, blocks...)
		default:
			out = append(out, anthropicMessage{Role: role, Content: blocks})
		}
	}
	for _, m := range in {
		switch m.Role {
		case "system":
			if t := contentText(m.Content); strings.TrimSpace(t) != "" {
				system = append(system, t)
			}
		case "tool":
			if m.ToolCallID == "" {
				return nil, nil, apiErr(400, "invalid_request_error",
					"Anthropic tool_result requires tool_call_id; a tool message arrived without one")
			}
			add("user", []anthropicBlock{{Type: "tool_result", ToolUseID: m.ToolCallID, Content: toolResultContent(m.Content)}})
		case "assistant":
			blocks := anthropicBlocks(m.Content, false)
			for _, tc := range m.ToolCalls {
				id := tc.ID
				if id == "" {
					// An empty id is a 400; keep the turn rather than fail it.
					id = fmt.Sprintf("toolu_generated_%d_%d", len(out), len(blocks))
				}
				blocks = append(blocks, anthropicBlock{Type: "tool_use", ID: id, Name: tc.Function.Name,
					Input: toolInput(tc.Function.Arguments)})
			}
			add("assistant", blocks)
		default:
			add("user", anthropicBlocks(m.Content, true))
		}
	}
	var blocks []anthropicBlock
	if len(system) > 0 {
		blocks = append(blocks, anthropicBlock{Type: "text", Text: system[0], CacheControl: cacheMark})
	}
	if len(system) > 1 {
		blocks = append(blocks, anthropicBlock{Type: "text", Text: strings.Join(system[1:], "\n\n")})
	}
	return blocks, out, nil
}

// anthropicBlocks turns content into text blocks (and image blocks when images is set).
// Empty text yields no block: an empty text block is a 400. Images are data URLs by now
// (checkMessages refused anything else).
func anthropicBlocks(c *Content, images bool) []anthropicBlock {
	if c == nil {
		return nil
	}
	if c.Text != nil {
		if *c.Text == "" {
			return nil
		}
		return []anthropicBlock{{Type: "text", Text: *c.Text}}
	}
	var out []anthropicBlock
	for _, p := range c.Parts {
		switch {
		case p.Type == "text" && p.CachePrefix > 0 && p.CachePrefix < len(p.Text) && images:
			out = append(out, anthropicBlock{Type: "text", Text: p.Text[:p.CachePrefix], CacheControl: cacheMark},
				anthropicBlock{Type: "text", Text: p.Text[p.CachePrefix:]})
		case p.Type == "text" && p.Text != "":
			out = append(out, anthropicBlock{Type: "text", Text: p.Text})
		case p.Type == "image_url" && p.ImageURL != nil && images:
			sub := dataURL.FindStringSubmatch(strings.TrimSuffix(p.ImageURL.URL, "\n"))
			if sub == nil {
				continue
			}
			out = append(out, anthropicBlock{Type: "image",
				Source: &anthropicSource{Type: "base64", MediaType: sub[1], Data: stripB64(sub[2])}})
		}
	}
	return out
}

// toolResultContent is a tool message's content as a tool_result's: a string, or blocks.
func toolResultContent(c *Content) any {
	if c == nil {
		return ""
	}
	if c.Text != nil {
		return *c.Text
	}
	if b := anthropicBlocks(c, true); len(b) > 0 {
		return b
	}
	return ""
}

// toolInput decodes OpenAI arguments for a tool_use block's input. Models send "" for a
// no-argument call and sometimes truncated JSON; both degrade to {}.
func toolInput(args string) json.RawMessage {
	if obj := jsonObject([]byte(args)); obj != nil {
		return obj
	}
	return json.RawMessage(`{}`)
}

// jsonObject returns b compacted when it is a JSON object, else nil.
func jsonObject(b []byte) json.RawMessage {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || b[0] != '{' || !json.Valid(b) {
		return nil
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, b); err != nil {
		return nil
	}
	return buf.Bytes()
}

// anthropicTools maps {type:function,function:{name,description,parameters}} to
// {name,description,input_schema}. A tool already in Anthropic's shape passes through; one
// without a name is dropped.
func anthropicTools(tools []Tool) []anthropicTool {
	var out []anthropicTool
	for _, t := range tools {
		fn := t.Function
		schema := jsonObject(fn.Parameters)
		if fn.Name == "" && len(t.Raw) > 0 {
			var bare struct {
				Function    ToolFunction    `json:"function"`
				Name        string          `json:"name"`
				Description string          `json:"description"`
				Parameters  json.RawMessage `json:"parameters"`
				InputSchema json.RawMessage `json:"input_schema"`
			}
			switch {
			case json.Unmarshal(t.Raw, &bare) != nil:
			case bare.Function.Name != "": // OpenAI-shaped Raw with Function unset (cc's warmup)
				fn, schema = bare.Function, jsonObject(bare.Function.Parameters)
			default:
				fn = ToolFunction{Name: bare.Name, Description: bare.Description}
				if schema = jsonObject(bare.Parameters); schema == nil {
					schema = jsonObject(bare.InputSchema)
				}
			}
		}
		if fn.Name == "" {
			continue
		}
		if schema == nil {
			schema = emptySchema
		}
		out = append(out, anthropicTool{Name: fn.Name, Description: fn.Description, InputSchema: schema})
	}
	return out
}

// anthropicToolChoice maps tool_choice: auto/none as is, required → any, a named function →
// {type:tool,name}. Absent stays absent (the model's default, auto).
func anthropicToolChoice(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	choice := func(typ string) json.RawMessage { return json.RawMessage(`{"type":"` + typ + `"}`) }
	var s string
	if json.Unmarshal(raw, &s) == nil {
		switch strings.ToLower(s) {
		case "required", "any":
			return choice("any")
		case "none":
			return choice("none")
		}
		return choice("auto")
	}
	var o struct {
		Type     string `json:"type"`
		Name     string `json:"name"`
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	}
	if json.Unmarshal(raw, &o) != nil {
		return choice("auto")
	}
	named := func(name string) json.RawMessage {
		b, _ := json.Marshal(struct {
			Type string `json:"type"`
			Name string `json:"name"`
		}{"tool", name})
		return b
	}
	switch o.Type {
	case "function":
		if o.Function.Name != "" {
			return named(o.Function.Name)
		}
		return choice("any")
	case "tool":
		if o.Name != "" {
			return named(o.Name)
		}
		return choice("any") // "call some tool" is the nearest legal intent
	case "auto", "any", "none":
		return choice(o.Type)
	}
	return choice("auto")
}

// --- responses ---

// anthropicUsage is a Messages usage object. Cache reads and writes are billed input
// reported apart from input_tokens.
type anthropicUsage struct {
	InputTokens   *int `json:"input_tokens"`
	OutputTokens  *int `json:"output_tokens"`
	CacheRead     *int `json:"cache_read_input_tokens"`
	CacheCreation *int `json:"cache_creation_input_tokens"`
}

// usageTally keeps the four counters apart, so a later event can update one without
// losing the others.
type usageTally struct{ input, output, cacheRead, cacheCreation int }

// merge takes each counter the event carries. The counts are cumulative, so the larger
// value wins: a message_delta repeating input_tokens without the cache fields keeps the
// cache counts message_start reported.
func (t *usageTally) merge(u *anthropicUsage) {
	if u == nil {
		return
	}
	take := func(dst *int, v *int) {
		if v != nil && *v > *dst {
			*dst = *v
		}
	}
	take(&t.input, u.InputTokens)
	take(&t.output, u.OutputTokens)
	take(&t.cacheRead, u.CacheRead)
	take(&t.cacheCreation, u.CacheCreation)
}

// log records what the request cost in input: cache_read is the part billed at the cached
// price, cache_write the part stored for the next request. A conversation that never reads
// is paying full price for a prompt it keeps resending.
func (t usageTally) log(log *slog.Logger) {
	log.Info("llm: anthropic usage", "input", t.input, "cache_read", t.cacheRead, "cache_write", t.cacheCreation, "output", t.output)
}

func (t usageTally) usage() Usage {
	prompt := t.input + t.cacheRead + t.cacheCreation
	return Usage{PromptTokens: prompt, CompletionTokens: t.output, TotalTokens: prompt + t.output}
}

// finishReason maps stop_reason. end_turn, stop_sequence, pause_turn and none read as stop.
func finishReason(stop string) string {
	switch stop {
	case "tool_use":
		return "tool_calls"
	case "max_tokens", "model_context_window_exceeded":
		return "length"
	case "refusal":
		return "content_filter"
	}
	return "stop"
}

// logStop warns on the stop reasons that mean the turn didn't really finish.
func logStop(log *slog.Logger, stop string, details json.RawMessage) {
	switch stop {
	case "refusal":
		log.Warn("llm: anthropic stop_reason=refusal (the model declined to continue)", "stop_details", string(details))
	case "pause_turn":
		log.Warn("llm: anthropic stop_reason=pause_turn (the turn was paused and would need continuing); treated as stop")
	}
}

// toolArguments is a tool_use input as an OpenAI arguments string; a non-object is {}.
func toolArguments(input json.RawMessage) string {
	if obj := jsonObject(input); obj != nil {
		return string(obj)
	}
	return "{}"
}

func toolUseID(id string) string {
	if id == "" {
		return "call_" + newHex(12)
	}
	return id
}

type anthropicResponseBlock struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

// completeAnthropic runs one non-stream completion against the Messages API.
func (s *Service) completeAnthropic(ctx context.Context, ep Endpoint, p *chatPayload) (completion, error) {
	body, err := anthropicBody(p)
	if err != nil {
		return completion{}, err
	}
	resp, err := s.post(ctx, ep, "/messages", body)
	if err != nil {
		return completion{}, err
	}
	defer resp.Body.Close()
	return parseAnthropicMessage(resp.Body, s.log)
}

// parseAnthropicMessage reads a non-stream Messages response: text blocks concatenate in
// order, every tool_use becomes a tool call, thinking blocks are skipped.
func parseAnthropicMessage(r io.Reader, log *slog.Logger) (completion, error) {
	var out struct {
		Content     []anthropicResponseBlock `json:"content"`
		StopReason  string                   `json:"stop_reason"`
		StopDetails json.RawMessage          `json:"stop_details"`
		Usage       *anthropicUsage          `json:"usage"`
	}
	if err := json.NewDecoder(r).Decode(&out); err != nil {
		return completion{}, fmt.Errorf("Invalid JSON response: %w", err)
	}
	var c completion
	var sb strings.Builder
	for _, b := range out.Content {
		switch b.Type {
		case "text":
			sb.WriteString(b.Text)
		case "tool_use":
			c.ToolCalls = append(c.ToolCalls, ToolCall{ID: toolUseID(b.ID), Type: "function",
				Function: FunctionCall{Name: b.Name, Arguments: toolArguments(b.Input)}})
		}
	}
	c.Content = sb.String()
	var t usageTally
	t.merge(out.Usage)
	t.log(log)
	c.Usage = t.usage()
	c.FinishReason = finishReason(out.StopReason)
	logStop(log, out.StopReason, out.StopDetails)
	return c, nil
}

// anthropicEvent is one streamed event; which fields are set depends on Type.
type anthropicEvent struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message *struct {
		Usage *anthropicUsage `json:"usage"`
	} `json:"message"`
	ContentBlock *anthropicResponseBlock `json:"content_block"`
	Delta        *struct {
		Type        string          `json:"type"`
		Text        string          `json:"text"`
		PartialJSON string          `json:"partial_json"`
		StopReason  string          `json:"stop_reason"`
		StopDetails json.RawMessage `json:"stop_details"`
	} `json:"delta"`
	Usage *anthropicUsage `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// streamBlock gathers one content block, by index.
type streamBlock struct {
	typ, id, name string
	input         json.RawMessage // content_block_start's input
	text          strings.Builder
	json          strings.Builder
}

// errNoMessageStop: the stream ended without message_stop (a cut connection, not an end).
var errNoMessageStop = errors.New("Anthropic stream ended before message_stop")

// parseAnthropicStream folds the Messages SSE events into a streamResult, calling onDelta
// per text delta. Blocks are keyed by index, a tool call's input_json_delta fragments are
// only JSON once joined, ping may come anywhere, there is no [DONE], and an error event
// fails the stream.
func parseAnthropicStream(r io.Reader, onDelta func(string) bool, log *slog.Logger) (streamResult, error) {
	res := streamResult{FinishReason: "stop"}
	blocks := map[int]*streamBlock{}
	var tally usageTally
	var stop string
	var stopDetails json.RawMessage
	stopped := false
	block := func(i int) *streamBlock {
		b := blocks[i]
		if b == nil {
			b = &streamBlock{typ: "text"}
			blocks[i] = b
		}
		return b
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	sc.Split(scanLines)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue // event: lines repeat the JSON's type
		}
		var ev anthropicEvent
		if err := json.Unmarshal([]byte(strings.TrimSpace(line[len("data:"):])), &ev); err != nil {
			continue
		}
		if ev.Index < 0 || ev.Index > 1024 {
			continue
		}
		switch ev.Type {
		case "error":
			typ, msg := "error", "unknown error"
			if ev.Error != nil {
				if ev.Error.Type != "" {
					typ = ev.Error.Type
				}
				if ev.Error.Message != "" {
					msg = ev.Error.Message
				}
			}
			return res, fmt.Errorf("Anthropic stream error (%s): %s", typ, msg)
		case "message_start":
			if ev.Message != nil {
				tally.merge(ev.Message.Usage)
			}
		case "content_block_start":
			b := &streamBlock{typ: "text"}
			if cb := ev.ContentBlock; cb != nil {
				b.typ, b.id, b.name, b.input = cb.Type, cb.ID, cb.Name, cb.Input
				if cb.Type == "text" && cb.Text != "" {
					b.text.WriteString(cb.Text)
					if !onDelta(cb.Text) {
						return res, context.Canceled
					}
				}
			}
			blocks[ev.Index] = b
		case "content_block_delta":
			if ev.Delta == nil {
				continue
			}
			b := block(ev.Index)
			switch ev.Delta.Type {
			case "text_delta":
				if ev.Delta.Text == "" || b.typ != "text" {
					continue
				}
				b.text.WriteString(ev.Delta.Text)
				if !onDelta(ev.Delta.Text) {
					return res, context.Canceled
				}
			case "input_json_delta":
				b.json.WriteString(ev.Delta.PartialJSON)
			}
			// thinking_delta, signature_delta, …: not content.
		case "message_delta":
			if ev.Delta != nil && ev.Delta.StopReason != "" {
				stop, stopDetails = ev.Delta.StopReason, ev.Delta.StopDetails
			}
			tally.merge(ev.Usage)
		case "message_stop":
			stopped = true
		}
		// content_block_stop, ping and unknown events carry nothing to keep.
	}
	if err := sc.Err(); err != nil {
		return res, err
	}
	idx := make([]int, 0, len(blocks))
	for i := range blocks {
		idx = append(idx, i)
	}
	slices.Sort(idx)
	var sb strings.Builder
	for _, i := range idx {
		b := blocks[i]
		switch b.typ {
		case "text":
			sb.WriteString(b.text.String())
		case "tool_use":
			args := b.json.String()
			if strings.TrimSpace(args) == "" {
				args = string(b.input)
			}
			id, name := toolUseID(b.id), b.name
			res.ToolCalls = append(res.ToolCalls, StreamToolCall{ID: &id, Type: "function", Name: &name,
				Arguments: toolArguments(json.RawMessage(args))})
		}
	}
	res.Content = sb.String()
	tally.log(log)
	res.Usage = tally.usage()
	res.FinishReason = finishReason(stop)
	if !stopped {
		return res, errNoMessageStop
	}
	logStop(log, stop, stopDetails)
	return res, nil
}

// anthropicErrorMessage makes an error body readable: {"type":"error","error":{"type",
// "message"}} becomes "type: message"; anything else is returned as is.
func anthropicErrorMessage(body []byte) string {
	var e struct {
		Error *struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) != nil || e.Error == nil || e.Error.Message == "" {
		return string(body)
	}
	if e.Error.Type == "" {
		return e.Error.Message
	}
	return e.Error.Type + ": " + e.Error.Message
}
