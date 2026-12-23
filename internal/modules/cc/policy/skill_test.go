package policy

import (
	"context"
	"testing"
)

func TestSkillScope(t *testing.T) {
	block := &Rule{ID: 1, Effect: Block}
	allow := &Rule{ID: 2, Effect: Allow}
	sk := func(maySend bool) *Scope {
		return &Scope{Kind: ScopeSkill, ID: "sk_1", Effect: Allow, MaySend: maySend}
	}
	cases := []struct {
		name  string
		rules map[string]*Rule
		a     Action
		want  Effect
	}{
		{"plain tool runs", nil, Action{Tool: "remember", Scope: sk(false)}, Allow},
		{"connector read runs", nil, Action{Tool: "mcp_mail__list_messages", Args: map[string]any{"to": "me"}, Scope: sk(false)}, Allow},
		{"household block still blocks", map[string]*Rule{"household||remember": block}, Action{Tool: "remember", Scope: sk(false)}, Block},
		{"risky asks", nil, Action{Tool: "lock_door", IsRisky: true, Scope: sk(false)}, Ask},
		{"business asks", nil, Action{Tool: "book_table", Args: map[string]any{"business": "Luigi's"}, Scope: sk(false)}, Ask},
		{"purchase asks", nil, Action{Tool: "mcp_shop__checkout_cart", Scope: sk(true)}, Ask},
		{"plural purchase asks", nil, Action{Tool: "mcp_shop__place_orders", Scope: sk(true)}, Ask},
		{"reorder asks", nil, Action{Tool: "reorderItem", Scope: sk(true)}, Ask},
		{"top up asks", nil, Action{Tool: "wallet_top_up", Scope: sk(true)}, Ask},
		{"add funds asks", nil, Action{Tool: "add_funds", Scope: sk(true)}, Ask},
		{"a pay action asks", nil, Action{Tool: "computer_task", Target: "action:pay", Scope: sk(true)}, Ask},
		{"email me runs", nil, Action{Tool: "mcp_mail__send_message", Args: map[string]any{"to": "jo@example.com"}, Self: []string{"jo@example.com"}, Scope: sk(false)}, Allow},
		{"booked reads run", nil, Action{Tool: "list_bookmarks", Scope: sk(false)}, Allow},
		{"phone call asks", nil, Action{Tool: "make_phone_call", Scope: sk(true)}, Ask},
		{"sending asks", nil, Action{Tool: "mcp_mail__send_message", Scope: sk(false)}, Ask},
		{"a recipient asks", nil, Action{Tool: "notify", Args: map[string]any{"recipient": "Sam"}, Scope: sk(false)}, Ask},
		{"may send to others", nil, Action{Tool: "sendEmail", Scope: sk(true)}, Allow},
		{"uncovered follows household allow", map[string]*Rule{"household||make_phone_call": allow}, Action{Tool: "make_phone_call", Scope: sk(false)}, Allow},
	}
	for _, c := range cases {
		p := &Policy{Rules: fakeRules{rules: c.rules}}
		if got := p.Decide(context.Background(), "hh", c.a); got.Effect != c.want {
			t.Errorf("%s: %s (%s), want %s", c.name, got.Effect, got.Reason, c.want)
		}
	}
}
