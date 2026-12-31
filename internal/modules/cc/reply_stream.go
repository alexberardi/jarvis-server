package cc

import (
	"context"
	"strings"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"
	tf "github.com/alexberardi/jarvis-server/internal/modules/cc/textfilter"
	"github.com/alexberardi/jarvis-server/internal/modules/llm"
)

// A typed chat turn (the phone, the web chat) shows the model's words while it writes them:
// runEngine streams each native-tools call when the context carries a replySink, and the sink
// gets whole sentences, cleaned as a reply is (decision 2026-12-31-stream-chat-replies). The
// done event's full_text still replaces the bubble, so a reply a guard then rejects (a nudge,
// a sentinel) is corrected when the turn ends. Replies no model wrote (a fixed confirmation,
// an accepted ack) are still replayed word by word (D32).

// replySink receives a turn's reply text as the model writes it.
type replySink struct {
	send func(text string)
	// sent: the latest model call put text on the stream (the chat skips its replay and the
	// intermediate message, which the client has already seen).
	sent bool
}

type replySinkKey struct{}

func withReplySink(ctx context.Context, s *replySink) context.Context {
	return context.WithValue(ctx, replySinkKey{}, s)
}

func replySinkFrom(ctx context.Context) *replySink {
	s, _ := ctx.Value(replySinkKey{}).(*replySink)
	return s
}

// streamedChat is m.LLM.Chat for one tool-loop step, streamed into sink sentence by sentence.
// The response is the same as Chat's: content, calls, finish reason, usage. A stream that
// fails or is cut short falls back to Chat, so errors and retries stay as they were.
func (m *Module) streamedChat(ctx context.Context, req llm.ChatRequest, sink *replySink) (*llm.ChatResponse, error) {
	sink.sent = false
	frames, err := m.LLM.Stream(ctx, req)
	if err != nil {
		return m.LLM.Chat(ctx, req)
	}
	cs := tf.NewContinueStreamer(prompts.ThinkOpen, prompts.ThinkClose)
	open := true
	tr := traceFrom(ctx)
	start, first := tr.since(), true
	emit := func(sentences ...string) {
		for _, s := range sentences {
			// Markup (a tool call written as text, a sentinel, JSON) is never shown: the stream
			// stops for this call and done carries the parsed reply.
			if !open || s == "" {
				continue
			}
			if tf.LooksUnspeakable(s) || strings.Contains(s, "<") {
				open = false
				continue
			}
			sink.send(s + " ")
			sink.sent = true
		}
	}
	for f := range frames {
		switch {
		case f.Done:
			tail, _ := cs.Finish()
			emit(tail)
			resp := &llm.ChatResponse{Content: f.Content, FinishReason: f.FinishReason, Usage: f.Usage}
			for _, c := range f.ToolCalls {
				tc := llm.ToolCall{Type: "function", Function: llm.FunctionCall{Arguments: c.Arguments}}
				if c.ID != nil {
					tc.ID = *c.ID
				}
				if c.Name != nil {
					tc.Function.Name = *c.Name
				}
				resp.ToolCalls = append(resp.ToolCalls, tc)
			}
			if resp.FinishReason == "" {
				resp.FinishReason = "stop"
				if len(resp.ToolCalls) > 0 {
					resp.FinishReason = "tool_calls"
				}
			}
			return resp, nil
		case f.Err != "" || f.Cancelled:
			m.deps.Log.Warn("cc: streamed step failed, asking without streaming", "err", f.Err, "cancelled", f.Cancelled)
			return m.LLM.Chat(ctx, req)
		default:
			if first && f.Delta != "" {
				first = false
				tr.span("llm_stream_first_token", "llm_proxy", start, tr.since(), nil, nil)
			}
			emit(cs.Push(f.Delta)...)
		}
	}
	// Closed without a last frame: the caller's context ended.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return m.LLM.Chat(ctx, req)
}
