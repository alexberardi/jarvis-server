package cc

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"
)

// The brain card's monthly estimate assumes prompt caching (docs/SIMPLE-SETUP.md N6): the
// tools and the first system message are the prefix a provider caches (llm's markCache marks
// the first system message, with the tools before it). Two questions asked a day and a few
// hours apart must send that prefix byte for byte the same, or every
// question pays the uncached price. The clock and the speaker go in later system blocks.
func TestQuestionCachePrefixIsStable(t *testing.T) {
	ve := newVoiceEnv(t, prompts.Cloud)
	prefix := func(cid, utterance string) (string, string) {
		t.Helper()
		ve.start(cid, weatherTool)
		ve.eng.say("Sure.")
		ve.turn("/api/v0/voice/command", cid, utterance, nil).want(200)
		req := ve.eng.last()
		msgs := messagesOf(req)
		if len(msgs) == 0 || msgs[0]["role"] != "system" {
			t.Fatalf("first message is not the system prompt: %v", msgs)
		}
		b, err := json.Marshal([]any{req["tools"], msgs[0]})
		if err != nil {
			t.Fatal(err)
		}
		whole, _ := json.Marshal(msgs)
		return string(b), string(whole)
	}
	first, firstWhole := prefix("p1", "what time is it")
	ve.advance(27*time.Hour + 13*time.Minute)
	second, secondWhole := prefix("p2", "what time is it")
	if firstWhole == secondWhole {
		t.Fatal("the two requests are identical: the clock block did not move, so this test proves nothing")
	}
	if first != second {
		t.Fatalf("the cached prefix changed between two questions:\nfirst:  %.600s\nsecond: %.600s", first, second)
	}
	if len(first) < 200 {
		t.Fatalf("prefix suspiciously short (no system prompt or tools?): %s", first)
	}
}
