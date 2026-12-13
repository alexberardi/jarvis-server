package policy

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fakeReviewer struct {
	ok    bool
	why   string
	err   error
	asked []Action
}

func (f *fakeReviewer) Review(_ context.Context, _ string, a Action) (bool, string, error) {
	f.asked = append(f.asked, a)
	return f.ok, f.why, f.err
}

// Auto-review only ever demotes an allow to ask: a "no" or a failed review asks, an ask or a
// block is never reviewed (so never promoted), and computer tasks are not reviewed at all.
func TestAutoReview(t *testing.T) {
	allow := fakeRules{rules: map[string]*Rule{"household||t": rule(ScopeHousehold, "", "t", Allow)}}
	block := fakeRules{rules: map[string]*Rule{"household||t": rule(ScopeHousehold, "", "t", Block)}}
	inline := &Scope{Kind: ScopeAutomation, ID: "presence.left", Effect: Allow}
	cases := []struct {
		name   string
		rules  RuleSource
		action Action
		rev    fakeReviewer
		effect Effect
		scope  string
		reason string
		calls  int
	}{
		{"agreed", allow, Action{Tool: "t", Asked: "lights off"}, fakeReviewer{ok: true, why: "fine"},
			Allow, ScopeHousehold, "household rule; auto-review agreed", 1},
		{"refused", allow, Action{Tool: "t", Asked: "lights off"}, fakeReviewer{why: "Unlocks the door; they asked for lights"},
			Ask, ScopeReview, "auto-review: Unlocks the door; they asked for lights", 1},
		{"review down", allow, Action{Tool: "t"}, fakeReviewer{err: errors.New("model down")},
			Ask, ScopeReview, "auto-review unavailable; asks", 1},
		{"an inline automatic is reviewed too", fakeRules{}, Action{Tool: "t", Scope: inline}, fakeReviewer{why: "no"},
			Ask, ScopeReview, "auto-review: no", 1},
		{"ask is not reviewed", fakeRules{}, Action{Tool: "t"}, fakeReviewer{ok: true},
			Ask, "", "no rule; asks by default", 0},
		{"block is not reviewed", block, Action{Tool: "t"}, fakeReviewer{ok: true},
			Block, ScopeHousehold, "household rule", 0},
		{"computer tasks are not reviewed", fakeRules{rules: map[string]*Rule{"household||" + ToolComputerTask: rule(ScopeHousehold, "", ToolComputerTask, Allow)}},
			Action{Tool: ToolComputerTask}, fakeReviewer{why: "no"}, Allow, ScopeHousehold, "household rule", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rev := c.rev
			p := &Policy{Rules: c.rules, Review: &rev}
			v := p.Decide(context.Background(), "hh", c.action)
			if v.Effect != c.effect || v.Scope != c.scope || v.Reason != c.reason || len(rev.asked) != c.calls {
				t.Fatalf("got %s/%s %q after %d reviews, want %s/%s %q after %d", v.Effect, v.Scope, v.Reason, len(rev.asked),
					c.effect, c.scope, c.reason, c.calls)
			}
		})
	}
}

func TestReviewPromptAndParse(t *testing.T) {
	p := ReviewPrompt("Never spend money.", Action{Tool: "order_food", Asked: "order my usual pizza", IsRisky: true,
		Args: map[string]any{"item": "pizza", "total": 24.5}})
	for _, want := range []string{`instructions: "Never spend money."`, `What was asked: "order my usual pizza"`,
		`The action: order_food {"item":"pizza","total":24.5}`, "marked risky"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}
	if p := ReviewPrompt("", Action{Tool: "lights_off"}); !strings.Contains(p, "no instructions") || !strings.Contains(p, "lights_off {}") {
		t.Errorf("empty prompt:\n%s", p)
	}
	if ok, why, err := ParseReview(` {"ok":false,"why":"Spends money"} `); err != nil || ok || why != "Spends money" {
		t.Errorf("parse: %v %q %v", ok, why, err)
	}
	for _, bad := range []string{``, `{"why":"x"}`, `{"items":[]}`, `yes`} {
		if _, _, err := ParseReview(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}
