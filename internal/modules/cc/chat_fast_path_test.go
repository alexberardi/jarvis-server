package cc

import (
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"
)

// A chat turn whose tool results all mark their message as the whole reply says it as is, with
// no second model call.
func TestChatToolMessageSpokenWithoutSecondCall(t *testing.T) {
	for _, p := range []string{prompts.Cloud, prompts.Qwen3_5_9B} {
		t.Run(p, func(t *testing.T) {
			ce := newChatEnv(t, p)
			cid := ce.warm("tok-7")
			ce.pub.toolReply = `{"output": {"success": true, "final_reply": true, "message": "You have nothing on your calendar for tomorrow."}}`
			before := len(ce.eng.requests())
			ce.eng.push(weatherCall("call_fp1"))
			ce.eng.say("this second call must not happen")
			frames := ce.chat("tok-7", map[string]any{"message": "what's on my calendar tomorrow", "conversation_id": cid})
			if n := len(ce.eng.requests()) - before; n != 1 {
				t.Fatalf("%d model calls, want 1", n)
			}
			if f := lastFrame(t, frames); f["full_text"] != "You have nothing on your calendar for tomorrow." {
				t.Fatalf("done %v", f)
			}
		})
	}
}

// An unmarked message ("Page text.") is not the answer: the model still replies.
func TestChatToolWithoutMessageStillAnswered(t *testing.T) {
	ce := newChatEnv(t, prompts.Cloud)
	cid := ce.warm("tok-7")
	ce.pub.toolReply = `{"output": {"success": true, "message": "Page text."}}`
	ce.eng.push(weatherCall("call_fp2"))
	ce.eng.say("Nothing tomorrow.")
	frames := ce.chat("tok-7", map[string]any{"message": "what's on my calendar tomorrow", "conversation_id": cid})
	if f := lastFrame(t, frames); f["full_text"] != "Nothing tomorrow." {
		t.Fatalf("done %v", f)
	}
}

// "...and text it to Sam" may need another call after the read: the model still gets the turn.
func TestChatFinalReplyNotWhenMoreAsked(t *testing.T) {
	ce := newChatEnv(t, prompts.Cloud)
	cid := ce.warm("tok-7")
	ce.pub.toolReply = `{"output": {"success": true, "final_reply": true, "message": "You have nothing on your calendar for tomorrow."}}`
	before := len(ce.eng.requests())
	ce.eng.push(weatherCall("call_fp3"))
	ce.eng.say("Nothing tomorrow, so I'll let Sam know.")
	ce.chat("tok-7", map[string]any{"message": "check my calendar tomorrow and text it to Sam", "conversation_id": cid})
	if n := len(ce.eng.requests()) - before; n != 2 {
		t.Fatalf("%d model calls, want 2", n)
	}
}
