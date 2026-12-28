package cc

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"
	"github.com/alexberardi/jarvis-server/internal/modules/notifications"
)

const calendarTool = `{"type":"function","function":{"name":"get_calendar_events","description":"Calendar.",` +
	`"parameters":{"type":"object","properties":{},"required":[]}}}`

// Loop item 226: the member's chat conversations, grouped from their thread, newest first and
// paged; one read back; open while it is their live chat conversation; nobody else's.
func TestConversationsListAndDetail(t *testing.T) {
	ce := newChatEnv(t, prompts.Qwen3_5_9B)
	ctx := context.Background()
	base := "/api/v0/mobile/household/" + voiceHH + "/conversations"

	first := ce.warm("tok-7")
	ce.say(first, "what's the weather?", "Sunny.")
	ce.advance(time.Minute)
	ce.say(first, "and tomorrow?", "Rain.")
	ce.advance(convIdleTTL + 1) // the first conversation is over
	second := ce.warm("tok-7")
	ce.say(second, "turn on the lamp", "Done.")
	seven := int64(7)
	if _, err := ce.m.postInboxItemWith(ctx, notifications.NewInboxItem{HouseholdID: voiceHH, UserID: &seven,
		Title: "A card", Category: "briefing"}, false, ""); err != nil { // no conversation: not listed
		t.Fatal(err)
	}
	other := ce.warm("tok-8") // member 8's own conversation never shows in member 7's list
	ce.eng.say("Hi.")
	ce.chat("tok-8", map[string]any{"message": "hi", "conversation_id": other})

	got := ce.do("GET", base, nil, bearer("tok-7")).want(200).json()
	convs := got["conversations"].([]any)
	if len(convs) != 2 || got["next_before"] != nil {
		t.Fatalf("list = %v", got)
	}
	c0, c1 := convs[0].(map[string]any), convs[1].(map[string]any)
	if c0["id"] != second || c0["first_user_text"] != "turn on the lamp" || c0["open"] != true || c0["node_id"] != ce.node.id {
		t.Fatalf("newest = %v", c0)
	}
	if c1["id"] != first || c1["first_user_text"] != "what's the weather?" || c1["open"] != false ||
		c1["started_at"] == c1["last_at"] {
		t.Fatalf("older = %v", c1)
	}

	// Paging: one per page, then the next page from the cursor.
	p1 := ce.do("GET", base+"?limit=1", nil, bearer("tok-7")).want(200).json()
	if l := p1["conversations"].([]any); len(l) != 1 || l[0].(map[string]any)["id"] != second || p1["next_before"] == nil {
		t.Fatalf("page 1 = %v", p1)
	}
	p2 := ce.do("GET", fmt.Sprintf("%s?limit=1&before=%v", base, p1["next_before"]), nil, bearer("tok-7")).want(200).json()
	if l := p2["conversations"].([]any); len(l) != 1 || l[0].(map[string]any)["id"] != first {
		t.Fatalf("page 2 = %v", p2)
	}

	d := ce.do("GET", base+"/"+first, nil, bearer("tok-7")).want(200).json()
	msgs := d["messages"].([]any)
	var texts []any
	for _, m := range msgs {
		texts = append(texts, m.(map[string]any)["text"])
	}
	if !reflect.DeepEqual(texts, []any{"what's the weather?", "Sunny.", "and tomorrow?", "Rain."}) || d["open"] != false || d["id"] != first {
		t.Fatalf("detail = %v", d)
	}
	if _, ok := d["tools_changed"]; ok {
		t.Fatalf("a closed conversation has no tools_changed: %v", d)
	}

	// Another member: not in their list, 404 on read; a non-member household: 403.
	if l := ce.do("GET", base, nil, bearer("tok-8")).want(200).json()["conversations"].([]any); len(l) != 1 || l[0].(map[string]any)["id"] != other {
		t.Fatalf("member 8 sees %v", l)
	}
	ce.do("GET", base+"/"+first, nil, bearer("tok-8")).detail(404, "Conversation not found")
	ce.do("GET", base+"/nope", nil, bearer("tok-7")).detail(404, "Conversation not found")
	ce.do("GET", "/api/v0/mobile/household/hh-other/conversations", nil, bearer("tok-7")).detail(403, "Not a member of this household")
}

// Loop item 226: a node's tools changing under an open conversation shows in the next turn's done
// and in the conversation's detail, while the conversation keeps the tools it was warmed with.
func TestConversationToolsChanged(t *testing.T) {
	ce := newChatEnv(t, prompts.Qwen3_5_9B)
	cid := ce.warm("tok-7")
	conv := ce.m.convs.peek(cid)
	tools := fmt.Sprint(conv.tools)

	ce.eng.say("Hi.")
	if f := lastFrame(t, ce.chat("tok-7", map[string]any{"message": "hi", "conversation_id": cid})); f["type"] != "done" || f["tools_changed"] != nil {
		t.Fatalf("unchanged tools: %v", f)
	}

	ce.pub.mu.Lock()
	ce.pub.tools = `{"client_tools": [` + calendarTool + `], "available_commands": [], "installed_packages": []}`
	ce.pub.mu.Unlock()
	ce.eng.say("Hello.")
	f := lastFrame(t, ce.chat("tok-7", map[string]any{"message": "hello", "conversation_id": cid}))
	want := map[string]any{"added": []any{"Get calendar events"}, "removed": []any{"Get weather"}}
	if f["type"] != "done" || !reflect.DeepEqual(f["tools_changed"], want) {
		t.Fatalf("done = %v", f)
	}
	if fmt.Sprint(conv.tools) != tools {
		t.Fatal("the conversation's tools changed mid-conversation")
	}

	d := ce.do("GET", "/api/v0/mobile/household/"+voiceHH+"/conversations/"+cid, nil, bearer("tok-7")).want(200).json()
	if d["open"] != true || !reflect.DeepEqual(d["tools_changed"], want) {
		t.Fatalf("detail = %v", d)
	}
}

func TestToolsDiff(t *testing.T) {
	if toolsDiff([]string{"get_weather"}, nil) == nil {
		t.Fatal("removing every tool is a change")
	}
	if toolDisplayName("get_calendar_events") != "Get calendar events" {
		t.Fatal(toolDisplayName("get_calendar_events"))
	}
}
