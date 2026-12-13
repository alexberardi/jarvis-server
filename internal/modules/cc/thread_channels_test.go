package cc

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/channels"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"
	"github.com/alexberardi/jarvis-server/internal/modules/notifications"
)

func TestCardChoices(t *testing.T) {
	el := func(label, target string) map[string]any {
		return map[string]any{"label": label, "command": "c", "callback": "cb", "target": target, "data": map[string]any{"k": 1}}
	}
	for _, c := range []struct {
		name     string
		md       map[string]any
		want     string
		needsApp bool
	}{
		{"server buttons", map[string]any{"interactive_elements": []any{el("Approve", "server"), el("Not now", "server")}},
			"T\nS\n\nReply with a number:\n1. Approve\n2. Not now", false},
		{"node buttons use the card's node", map[string]any{"node_id": "n1", "interactive_elements": []map[string]any{el("Play", "")}},
			"T\nS\n\nReply with a number:\n1. Play", false},
		{"a node button without a node", map[string]any{"interactive_elements": []any{el("Play", "")}}, "T\nS\n\nOpen Jarvis to answer this one.", true},
		{"fields to fill", map[string]any{"editable_fields": []any{map[string]any{"key": "x"}}, "interactive_elements": []any{el("Send", "server")}},
			"T\nS\n\nOpen Jarvis to answer this one.", true},
		{"a confirmation's actions", map[string]any{"actions": []any{map[string]any{"button_text": "Send"}}}, "T\nS\n\nOpen Jarvis to answer this one.", true},
		{"no buttons", map[string]any{"actions": []any{}}, "T\nS", false},
		{"malformed elements are skipped", map[string]any{"interactive_elements": []any{map[string]any{"label": "x"}, "junk"}}, "T\nS", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			ch, needsApp := cardChoices(c.md)
			if got := channelCardText("T", "S", ch, needsApp); got != c.want || needsApp != c.needsApp {
				t.Fatalf("got %q (needsApp %v), want %q", got, needsApp, c.want)
			}
		})
	}
}

// G3 slice 3: a card pushed to a member who lets Jarvis message them goes to their linked
// account with numbered choices; "2" there presses the second button as them, the thread
// records it, and the choices are spent. A card filed without a push stays off the channel.
func TestCardToChannelAndChoiceReply(t *testing.T) {
	ce := newChatEnv(t, prompts.Qwen3_8B)
	ctx := context.Background()
	if err := ce.m.channelStore.Put(ctx, channels.Link{HouseholdID: voiceHH, Provider: "testchat", ExternalID: "alex#1",
		UserID: 7, NodeID: ce.node.id, Proactive: true}); err != nil {
		t.Fatal(err)
	}
	var pressed atomic.Value
	cbs := ce.m.serverCallbacks()
	cbs[callbackKey("rides", "book")] = func(_ context.Context, c callbackContext) (callbackResult, error) {
		pressed.Store(c)
		return callbackResult{Success: true}, nil
	}
	base := "/api/v0/node/channels/testchat/"
	post := func(route string, body map[string]any) map[string]any {
		t.Helper()
		return ce.do("POST", base+route, body, ce.node.h()).want(200).json()
	}
	seven := int64(7)
	card := func(title string, push bool) {
		t.Helper()
		if _, err := ce.m.postInboxItemWith(ctx, notifications.NewInboxItem{HouseholdID: voiceHH, UserID: &seven, Title: title,
			Summary: "Dentist at 3 PM.", Category: "briefing", Metadata: map[string]any{"interactive_elements": []any{
				map[string]any{"label": "Book a ride", "command": "rides", "callback": "book", "target": "server", "data": map[string]any{"at": "14:30"}},
				map[string]any{"label": "Not today", "command": "rides", "callback": "skip", "target": "server"},
			}}}, push, "user"); err != nil {
			t.Fatal(err)
		}
	}

	card("Filed quietly", false)
	if out := post("outbox", nil)["messages"].([]any); len(out) != 0 {
		t.Fatalf("an unpushed card was sent: %v", out)
	}
	card("Your morning", true)
	out := post("outbox", nil)["messages"].([]any)
	if len(out) != 1 || out[0].(map[string]any)["text"] != "Your morning\nDentist at 3 PM.\n\nReply with a number:\n1. Book a ride\n2. Not today" {
		t.Fatalf("outbox %v", out)
	}

	msg := func(text string) string {
		t.Helper()
		r := post("message", map[string]any{"external_user_id": "alex#1", "place": "dm:1", "text": text})
		s, _ := r["reply"].(string)
		return s
	}
	if got := msg("3"); got != "Pick a number from 1 to 2." {
		t.Fatalf("out of range: %q", got)
	}
	if got := msg("1"); got != "Done: Book a ride." {
		t.Fatalf("choice: %q", got)
	}
	c, _ := pressed.Load().(callbackContext)
	if c.UserID == nil || *c.UserID != 7 || c.HouseholdID != voiceHH || c.Data["at"] != "14:30" {
		t.Fatalf("callback ran as %+v", c)
	}
	th := threadOf(t, ce.m, 7)
	if n := len(th); n < 2 || th[n-2].Text != "Book a ride" || th[n-2].Source != threadSourceChannel || th[n-1].Text != "Done: Book a ride." {
		t.Fatalf("thread %+v", th)
	}

	// Spent: "2" is now a chat turn, not the card's second button.
	ce.eng.say("Two what?")
	if got := msg("2"); got != "Two what?" {
		t.Fatalf("after the answer: %q", got)
	}

	// A day later a new card's numbers are stale too.
	card("Your evening", true)
	ce.advance(25 * time.Hour)
	ce.eng.say("Hm?")
	if got := msg("1"); got != "Hm?" || !strings.Contains(lastUserOf(ce.voiceEnv), "1") {
		t.Fatalf("stale choice: %q", got)
	}
}

// Cards cc's subpackages post themselves (phone follow-ups, research results) reach the thread
// through cardNotifier; household cards don't.
func TestCardNotifierFeedsTheThread(t *testing.T) {
	ce := newChatEnv(t, prompts.Qwen3_8B)
	ctx := context.Background()
	seven := int64(7)
	n := ce.m.cardNotifier()
	if _, err := n.CreateInboxItem(ctx, nil, notifications.NewInboxItem{HouseholdID: voiceHH, UserID: &seven, Title: "Research: tents", Summary: "Three picks."}); err != nil {
		t.Fatal(err)
	}
	if _, err := n.CreateInboxItem(ctx, nil, notifications.NewInboxItem{HouseholdID: voiceHH, Title: "Call summary"}); err != nil {
		t.Fatal(err)
	}
	if th := threadOf(t, ce.m, 7); len(th) != 1 || th[0].Text != "Research: tents\nThree picks." || th[0].InboxItemID == nil {
		t.Fatalf("thread %+v", th)
	}
	if (&Module{}).cardNotifier() != nil {
		t.Fatal("no notifier should stay nil")
	}
}
