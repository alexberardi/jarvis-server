package cc

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"
	"github.com/alexberardi/jarvis-server/internal/modules/notifications"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

func threadOf(t *testing.T, m *Module, uid int64) []threadMessage {
	t.Helper()
	msgs, err := m.threadMessages(context.Background(), voiceHH, uid, "", 0, time.Time{}, 100)
	if err != nil {
		t.Fatal(err)
	}
	return msgs
}

// G3: a chat turn and a card for the member land in their thread, a household card doesn't,
// and the next new conversation starts with them, so "yes" answers Jarvis's last message.
func TestThreadChatInboxAndContext(t *testing.T) {
	ce := newChatEnv(t, prompts.Qwen3_5_9B)
	ce.eng.say("It's sunny today.")
	ce.chat("tok-7", map[string]any{"message": "what's the weather?"})

	ctx := context.Background()
	seven := int64(7)
	if _, err := ce.m.postInboxItemWith(ctx, notifications.NewInboxItem{HouseholdID: voiceHH, UserID: &seven,
		Title: "☀️ Your morning", Summary: "Dentist at 3 PM. Book a ride?", Category: "briefing"}, false, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := ce.m.postInboxItemWith(ctx, notifications.NewInboxItem{HouseholdID: voiceHH,
		Title: "Someone is at the door", Category: "doorbell"}, false, ""); err != nil {
		t.Fatal(err)
	}

	got := threadOf(t, ce.m, 7)
	want := []struct{ role, source, text string }{
		{"user", "chat", "what's the weather?"},
		{"assistant", "chat", "It's sunny today."},
		{"assistant", "inbox", "☀️ Your morning\nDentist at 3 PM. Book a ride?"},
	}
	if len(got) != len(want) {
		t.Fatalf("thread = %+v", got)
	}
	for i, w := range want {
		if got[i].Role != w.role || got[i].Source != w.source || got[i].Text != w.text {
			t.Fatalf("message %d = %+v, want %+v", i, got[i], w)
		}
	}
	if got[2].InboxItemID == nil || got[2].Category != "briefing" {
		t.Fatalf("card not linked: %+v", got[2])
	}
	if len(threadOf(t, ce.m, 8)) != 0 {
		t.Fatal("another member's thread got messages")
	}

	ce.eng.say("Booked for 2:30.")
	ce.chat("tok-7", map[string]any{"message": "yes please"}) // a new conversation
	msgs, _ := ce.eng.last()["messages"].([]any)
	var seen []string
	for _, x := range msgs[1:] {
		mm := x.(map[string]any)
		c, _ := mm["content"].(string)
		seen = append(seen, mm["role"].(string)+": "+c)
	}
	joined := strings.Join(seen, "\n")
	// one system block, marked as earlier and already answered, before the new turn
	block := "system: <earlier_thread>\n" + threadEarlierNote + "\n\nUser: what's the weather?\nJarvis: It's sunny today.\n" +
		"Jarvis: ☀️ Your morning\nDentist at 3 PM. Book a ride?\n</earlier_thread>"
	if !strings.Contains(joined, block) {
		t.Fatalf("context lacks the earlier block:\n%s", joined)
	}
	if strings.Index(joined, block) > strings.LastIndex(joined, "yes please") {
		t.Fatalf("history after the new turn:\n%s", joined)
	}
}

// Trimming a long conversation keeps the earlier block whole: it sits with the system prompt.
func TestThreadBlockSurvivesTrimming(t *testing.T) {
	msgs := []chatMsg{{Role: "system", Content: "prompt"}, {Role: "system", Content: threadBlock([]chatMsg{{Role: "user", Content: "old"}})}}
	for i := range 15 {
		msgs = append(msgs, chatMsg{Role: "user", Content: fmt.Sprint("q", i)}, chatMsg{Role: "assistant", Content: fmt.Sprint("a", i)})
	}
	out := trimHistory(msgs, 10)
	if len(out) != 2+20 || out[1].Content != msgs[1].Content || out[2].Content != "q5" {
		t.Fatalf("trimmed = %+v", out[:3])
	}
}

// Only recent messages reach the model: none older than two hours, at most ten.
func TestThreadContextWindow(t *testing.T) {
	ce := newChatEnv(t, prompts.Qwen3_5_9B)
	ctx := context.Background()
	ce.m.appendThread(ctx, voiceHH, 7, "user", threadSourceChat, "an old question", "", "", "", "")
	ce.advance(3 * time.Hour)
	for i := range 12 {
		ce.m.appendThread(ctx, voiceHH, 7, "user", threadSourceChat, "recent "+string(rune('a'+i)), "", "", "", "")
	}
	hist := ce.m.threadContext(ctx, voiceHH, 7)
	if len(hist) != threadContextMessages || hist[0].Content != "recent c" || hist[9].Content != "recent l" {
		t.Fatalf("context = %+v", hist)
	}
}

// The API serves only the caller's own thread, clears it and sets how long it is kept; the
// sweep deletes what is older.
func TestThreadAPIAndSweep(t *testing.T) {
	ce := newChatEnv(t, prompts.Qwen3_5_9B)
	ctx := context.Background()
	ce.m.appendThread(ctx, voiceHH, 7, "user", threadSourceChat, "mine", "", "", "", "")
	ce.m.appendThread(ctx, voiceHH, 8, "user", threadSourceChat, "theirs", "", "", "", "")
	base := "/api/v0/mobile/household/" + voiceHH + "/thread"

	got := ce.do("GET", base, nil, bearer("tok-7")).want(200).json()
	msgs := got["messages"].([]any)
	if len(msgs) != 1 || msgs[0].(map[string]any)["text"] != "mine" || got["retention_days"] != float64(90) {
		t.Fatalf("thread = %v", got)
	}
	ce.do("GET", "/api/v0/mobile/household/hh-other/thread", nil, bearer("tok-7")).detail(403, "Not a member of this household")

	ce.do("PUT", base+"/retention", map[string]any{"days": 0}, bearer("tok-7")).want(400)
	ce.do("PUT", base+"/retention", map[string]any{}, bearer("tok-7")).detail(400, "days: required")
	ce.do("PUT", base+"/retention", map[string]any{"days": 30}, bearer("tok-7")).want(200)
	if n := ce.m.settings.Int(ctx, settingThreadRetention, settings.Scope{UserID: 7}); n != 30 {
		t.Fatalf("retention = %d", n)
	}

	ce.advance(31 * 24 * time.Hour)
	ce.m.appendThread(ctx, voiceHH, 7, "user", threadSourceChat, "new", "", "", "", "")
	if err := ce.m.sweepThreads(ctx); err != nil {
		t.Fatal(err)
	}
	if m := threadOf(t, ce.m, 7); len(m) != 1 || m[0].Text != "new" {
		t.Fatalf("after the sweep: %+v", m)
	}
	if m := threadOf(t, ce.m, 8); len(m) != 1 { // 90 days for user 8
		t.Fatalf("user 8 swept: %+v", m)
	}

	ce.do("DELETE", base, nil, bearer("tok-7")).want(200)
	if len(threadOf(t, ce.m, 7)) != 0 || len(threadOf(t, ce.m, 8)) != 1 {
		t.Fatal("clear touched the wrong thread")
	}
}
