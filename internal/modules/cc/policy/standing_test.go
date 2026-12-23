package policy

import (
	"context"
	"testing"
)

func TestScheduleScope(t *testing.T) {
	_, s, _ := storeEnv(t)
	ctx := context.Background()
	put := func(scope, id, tool string, e Effect) {
		t.Helper()
		if _, err := s.PutRule(ctx, Rule{HouseholdID: "hh-1", ScopeKind: scope, ScopeID: id, Tool: tool, Effect: e}); err != nil {
			t.Fatal(err)
		}
	}
	put(ScopeSchedule, "sch_1", "quick_search", Allow)
	put(ScopeSchedule, "sch_1", "email", Allow)
	put(ScopeSchedule, "sch_1", "make_phone_call", Allow)
	put(ScopeSchedule, "sch_1", "delete_files", Allow)
	put(ScopeHousehold, "", "delete_files", Block)
	put(ScopeSchedule, "sch_2", "email", Allow)
	put(ScopeSchedule, "sch_2", ToolSendToOthers, Allow)
	p := &Policy{Rules: s}
	sched := func(id string) *Scope { return &Scope{Kind: ScopeSchedule, ID: id} }
	send := map[string]any{"action": "send", "to": "bob@example.com"}
	for _, c := range []struct {
		name  string
		a     Action
		want  Effect
		scope string
	}{
		{"approved tool", Action{Tool: "quick_search", Scope: sched("sch_1")}, Allow, ScopeSchedule},
		{"another schedule's rules", Action{Tool: "quick_search", Scope: sched("sch_9")}, Ask, ""},
		{"no scope", Action{Tool: "quick_search"}, Ask, ""},
		{"household block wins", Action{Tool: "delete_files", Scope: sched("sch_1")}, Block, ScopeHousehold},
		{"risky never covered", Action{Tool: "make_phone_call", IsRisky: true, Scope: sched("sch_1")}, Ask, ""},
		{"business never covered", Action{Tool: "quick_search", Args: map[string]any{"business": "Costco"}, Scope: sched("sch_1")}, Ask, ""},
		{"reading mail is covered", Action{Tool: "email", Args: map[string]any{"action": "list"}, Scope: sched("sch_1")}, Allow, ScopeSchedule},
		{"sending to others asks", Action{Tool: "email", Args: send, Scope: sched("sch_1")}, Ask, ""},
		{"sending allowed at approval", Action{Tool: "email", Args: send, Scope: sched("sch_2")}, Allow, ScopeSchedule},
	} {
		v := p.Decide(ctx, "hh-1", c.a)
		if v.Effect != c.want || v.Scope != c.scope {
			t.Errorf("%s: got %s (%q, %s), want %s (%q)", c.name, v.Effect, v.Scope, v.Reason, c.want, c.scope)
		}
	}
}

func TestSendsToOthers(t *testing.T) {
	for _, c := range []struct {
		tool string
		args map[string]any
		want bool
	}{
		{"quick_search", map[string]any{"query": "AI news"}, false},
		{"email", map[string]any{"action": "list"}, false},
		{"email", map[string]any{"action": "send", "to": "me"}, false}, // "email me the result"
		{"email", map[string]any{"action": "send"}, true},
		{"email", map[string]any{"action": "reply"}, true},
		{"send_sms", map[string]any{"body": "hi"}, true},
		{"notes", map[string]any{"to": "Me"}, false},
		{"notes", map[string]any{"to": "Mom"}, true},
		{"slack__post_message", map[string]any{"text": "x"}, true},
		{"messages", map[string]any{"action": "read"}, false},
		{"extract_text", nil, false},
		{"discord", map[string]any{"channel": "general"}, true},
		{"calendar", map[string]any{"attendees": []any{"sam@example.com"}}, true},
		{"calendar", map[string]any{"invitees": []any{}}, false},
		{"gmail", map[string]any{"recipient_email": "sam@example.com"}, true},
		{"gmail", map[string]any{"toEmail": "Jo@Example.com"}, false}, // the member's own
		{"send_sms", map[string]any{"to": "jo@example.com"}, false},   // "text me the Costco result"
		{"slack", map[string]any{"guests": []any{"jo@example.com", "sam"}}, true},
		{"postMessage", map[string]any{"body": "x"}, true},
		{"send_sms", map[string]any{"to": "Jo"}, true}, // a contact named like the member is someone else
		{"gas_price", map[string]any{"address": "Costco, Main St"}, false},
		{"search_photos", map[string]any{"query": "x"}, false},
	} {
		if got := SendsToOthers(c.tool, c.args, "jo@example.com"); got != c.want {
			t.Errorf("SendsToOthers(%s, %v) = %v, want %v", c.tool, c.args, got, c.want)
		}
	}
}
