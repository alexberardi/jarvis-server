// Package policy decides whether a background action runs without a tap, asks, or is blocked
// (docs/autonomy/PLAN.md §1, A7), and keeps the autonomy activity log.
package policy

import (
	"context"
	"strings"
	"time"
	"unicode"

	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
)

// Effect is what a rule (or the default) says about a background action.
type Effect string

const (
	Allow Effect = "allow"
	Ask   Effect = "ask"
	Block Effect = "block"
)

const ( // Action.Source and Event.Source
	SourceErrandPlan = "errand_plan"
	SourceErrandStep = "errand_step"
	SourceAutomation = "automation"
	SourceWatch      = "watch"
)

const ( // rule scopes
	ScopeHousehold  = "household"
	ScopeGoal       = "goal"
	ScopeWatch      = "watch"
	ScopeAutomation = "automation"
	// ScopeSchedule is a standing task's rules (decision 2026-12-22-standing-tasks): what the
	// member approved once for one recurring schedule (ID = cc_schedules.id).
	ScopeSchedule = "schedule"
	// ScopeSkill is a skill run's inline scope (S6, docs/autonomy/SKILLS-AND-MCP-SERVER.md): ID
	// is the skill's id, Effect allow. See skillCovers for what still asks.
	ScopeSkill = "skill"
)

// ToolSendToOthers is the schedule-scoped rule a member sets by approving a standing task with
// "may send to others": its steps that send to someone else then count as approved too.
const ToolSendToOthers = "*send_to_others"

// Scope is a per-task scope. Effect, when set, is an inline rule (an automation's delivery).
type Scope struct {
	Kind, ID string
	Effect   Effect
	// MaySend: a skill whose member ticked "may send to others" (ScopeSkill only).
	MaySend bool
}

// Action is one background tool call to decide on.
type Action struct {
	Tool                            string
	Target                          string // "", site:<host>, app:<id> or action:<category>
	NewApp                          Effect // app: target used for the first time: computer.new_app ("" = allow)
	Args                            any    // *pyjson.Object or map[string]any; only "business" is read
	IsRisky, RunWithoutConfirmation bool
	Source                          string
	Scope                           *Scope
	// Asked is what the person asked for (an errand's goal, a trigger's instruction), for
	// auto-review; "" when nothing was recorded.
	Asked string
	// Self is the member's own addresses (their email): sending to them isn't sending to others.
	Self []string
}

// Rule is one row of cc_tool_rules.
type Rule struct {
	ID                                    int64
	HouseholdID, ScopeKind, ScopeID, Tool string
	Target                                string // "" = every target of the tool
	Effect                                Effect
	Note                                  string
	UpdatedBy                             *int64
	UpdatedAt                             time.Time
}

// Verdict is Decide's answer.
type Verdict struct {
	Effect  Effect
	Rule    *Rule  // the table rule that matched, or nil
	Scope   string // household|goal|watch|automation|tool|default|"" (what decided it)
	Reason  string
	Warning string // a declaration ignored because the tool is risky / has a business party
}

// RuleSource looks up one rule.
type RuleSource interface {
	Rule(ctx context.Context, hh, scopeKind, scopeID, tool, target string) (*Rule, error) // nil, nil: none
}

// Policy resolves actions against the household's rules.
type Policy struct {
	Rules  RuleSource // nil: no rules
	Review Reviewer   // nil: no auto-review
}

// Decide resolves an action, first match wins (A7): an inline scope effect, a scoped table rule,
// the household rule, the computer task defaults, the tool's run_without_confirmation
// declaration, then ask. Within a scope, a rule for the action's target wins (for a site, then
// each parent domain), then the tool's rule for every target; a scoped rule beats any household
// rule.
// An allow then goes past the reviewer, when there is one (reviewed).
func (p *Policy) Decide(ctx context.Context, hh string, a Action) Verdict {
	return p.reviewed(ctx, hh, a, p.decide(ctx, hh, a))
}

func (p *Policy) decide(ctx context.Context, hh string, a Action) Verdict {
	if s := a.Scope; s != nil && s.Kind == ScopeSkill {
		// A skill's sign-off never lifts a household block, and what it doesn't cover decides
		// as any other action (household rules, then ask).
		if p.Rules != nil {
			r, err := p.lookup(ctx, hh, ScopeHousehold, "", a.Tool, a.Target)
			if err != nil {
				return unavailable()
			}
			if r != nil && r.Effect == Block {
				return Verdict{Effect: Block, Rule: r, Scope: ScopeHousehold, Reason: ScopeHousehold + " rule"}
			}
		}
		if s.Effect != "" && skillCovers(a, s.MaySend) {
			return Verdict{Effect: s.Effect, Scope: s.Kind, Reason: "the member's skill"}
		}
		inner := a
		inner.Scope = nil
		return p.decide(ctx, hh, inner)
	}
	if s := a.Scope; s != nil && s.Effect != "" {
		return Verdict{Effect: s.Effect, Scope: s.Kind, Reason: "set on the " + s.Kind}
	}
	if p.Rules != nil {
		type scope struct{ kind, id string }
		scopes := []scope{{ScopeHousehold, ""}}
		if s := a.Scope; s != nil && s.ID != "" {
			scopes = []scope{{s.Kind, s.ID}, {ScopeHousehold, ""}}
			if s.Kind == ScopeSchedule {
				// A member's standing task never lifts a household block, and never covers a
				// risky step, a business counterparty or (unless approved) sending to others.
				r, err := p.lookup(ctx, hh, ScopeHousehold, "", a.Tool, a.Target)
				if err != nil {
					return unavailable()
				}
				if r != nil && r.Effect == Block {
					return Verdict{Effect: Block, Rule: r, Scope: ScopeHousehold, Reason: ScopeHousehold + " rule"}
				}
				covers, err := p.scheduleCovers(ctx, hh, s.ID, a)
				if err != nil {
					return unavailable()
				}
				if !covers {
					scopes = scopes[1:]
				}
			}
		}
		for _, s := range scopes {
			r, err := p.lookup(ctx, hh, s.kind, s.id, a.Tool, a.Target)
			if err != nil {
				return unavailable()
			}
			if r != nil {
				return Verdict{Effect: r.Effect, Rule: r, Scope: s.kind, Reason: s.kind + " rule"}
			}
		}
	}
	if a.Tool == ToolComputerTask {
		if r := computerDefault(a); r != nil {
			return Verdict{Effect: r.Effect, Scope: "default", Reason: "computer task default (" + r.Target + ")"}
		}
	}
	var warning string
	if a.RunWithoutConfirmation {
		switch {
		case a.IsRisky:
			warning = a.Tool + " declares run_without_confirmation but is risky; ignored"
		case HasBusiness(a.Args):
			warning = a.Tool + " declares run_without_confirmation but has a business counterparty; ignored"
		default:
			return Verdict{Effect: Allow, Scope: "tool", Reason: "the tool declares run_without_confirmation"}
		}
	}
	return Verdict{Effect: Ask, Reason: "no rule; asks by default", Warning: warning}
}

// lookup is the scope's rule for the action, most specific target first (nil when none).
func (p *Policy) lookup(ctx context.Context, hh, kind, id, tool, target string) (*Rule, error) {
	for _, t := range targetChain(target) {
		r, err := p.Rules.Rule(ctx, hh, kind, id, tool, t)
		if r != nil || err != nil {
			return r, err
		}
	}
	return nil, nil
}

// scheduleCovers reports whether a standing task's own rules may decide the action: not risky,
// no business counterparty, and not sending to someone else unless the member allowed that.
func (p *Policy) scheduleCovers(ctx context.Context, hh, id string, a Action) (bool, error) {
	if a.IsRisky || HasBusiness(a.Args) {
		return false, nil
	}
	if !SendsToOthers(a.Tool, a.Args, a.Self...) {
		return true, nil
	}
	r, err := p.Rules.Rule(ctx, hh, ScopeSchedule, id, ToolSendToOthers, "")
	return r != nil && r.Effect == Allow, err
}

// targetChain is the targets to look a rule up by, most specific first: the target, for a site
// each parent domain down to two labels (site:shop.example.com, site:example.com), then "".
func targetChain(target string) []string {
	if target == "" {
		return []string{""}
	}
	if t, err := normalizeTarget(target); err == nil {
		target = t
	}
	out := []string{target}
	if host, ok := strings.CutPrefix(target, TargetSite); ok {
		for {
			_, parent, ok := strings.Cut(host, ".")
			if !ok || !strings.Contains(parent, ".") {
				break
			}
			host = parent
			out = append(out, TargetSite+host)
		}
	}
	return append(out, "")
}

func unavailable() Verdict { return Verdict{Effect: Ask, Reason: "rules unavailable; asks"} }

// HasBusiness reports whether the args name a business counterparty.
func HasBusiness(args any) bool {
	v, _ := arg(args, "business")
	switch b := v.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(b) != ""
	case bool:
		return b
	default:
		return true
	}
}

// arg is one argument of a tool call's args (*pyjson.Object or map[string]any).
func arg(args any, k string) (any, bool) {
	switch a := args.(type) {
	case *pyjson.Object:
		if a == nil {
			return nil, false
		}
		return a.Get(k)
	case map[string]any:
		v, ok := a[k]
		return v, ok
	}
	return nil, false
}

// recipientKeys are argument names, whole, that say who a message goes to; recipientTokens
// are words in an argument name that do (to_email, recipientEmail, attendees). sendVerbs are
// what a tool name or its action argument says when it sends, posts or shares (decision
// 2026-12-22-standing-tasks, point 3). A bare "address" or "number" is left out: lookups use
// them (a weather or gas-price address), and only the recipient words make them a recipient.
var (
	recipientKeys = map[string]bool{"phone_number": true, "number": true, "email": true, "email_address": true,
		"contact_name": true, "person": true, "chat_id": true}
	recipientTokens = map[string]bool{"to": true, "cc": true, "bcc": true, "recipient": true, "recipients": true,
		"attendee": true, "attendees": true, "invitee": true, "invitees": true, "participant": true,
		"participants": true, "guest": true, "guests": true, "phone": true, "contact": true, "contacts": true,
		"channel": true}
	sendVerbs = map[string]bool{"send": true, "reply": true, "forward": true, "post": true, "publish": true,
		"share": true, "invite": true, "sms": true, "text": true, "tweet": true, "message": true, "email": true,
		"dm": true}
	selfWords = map[string]bool{"": true, "me": true, "myself": true, "self": true, "user": true}
)

// words splits a name into lower-case words: snake, kebab and camel case (postMessage, to_email).
func words(name string) []string {
	var out []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			out = append(out, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	for i, r := range name {
		switch {
		case unicode.IsUpper(r) && i > 0 && len(cur) > 0 && unicode.IsLower(cur[len(cur)-1]):
			flush()
			cur = append(cur, r)
		case unicode.IsLetter(r):
			cur = append(cur, r)
		default:
			flush()
		}
	}
	flush()
	return out
}

func recipientKey(k string) bool {
	if recipientKeys[strings.ToLower(k)] {
		return true
	}
	for _, w := range words(k) {
		if recipientTokens[w] {
			return true
		}
	}
	return false
}

// toSelf reports whether a recipient value names only the member: "me", or one of self (their
// own email); a list counts when every entry does.
func toSelf(v any, self map[string]bool) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		return selfWords[s] || self[s]
	case []any:
		for _, e := range x {
			if !toSelf(e, self) {
				return false
			}
		}
		return true
	case []string:
		for _, e := range x {
			if !toSelf(e, self) {
				return false
			}
		}
		return true
	}
	return false
}

func argKeys(args any) []string {
	switch a := args.(type) {
	case *pyjson.Object:
		if a != nil {
			return a.Keys()
		}
	case map[string]any:
		out := make([]string, 0, len(a))
		for k := range a {
			out = append(out, k)
		}
		return out
	}
	return nil
}

// SendsToOthers reports whether a tool call sends something to someone other than the member:
// a recipient argument that isn't "me" or one of self (the member's own email); with no
// recipient named, an action argument that sends (send, reply, forward, post…) or a tool named
// for sending (send_sms, slack__post_message, postMessage). Fail-safe: a false positive only makes the step
// ask; the member's own results reach them on the run's card.
func SendsToOthers(tool string, args any, self ...string) bool {
	me := map[string]bool{}
	for _, s := range self {
		if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
			me[s] = true
		}
	}
	named := false
	for _, k := range argKeys(args) {
		if !recipientKey(k) {
			continue
		}
		if v, _ := arg(args, k); v != nil && !toSelf(v, me) {
			return true
		} else if v != nil {
			named = true
		}
	}
	if named { // every recipient is the member: "text me the result" sends to no one else
		return false
	}
	for _, k := range []string{"action", "operation", "op"} {
		if v, _ := arg(args, k); v != nil {
			if s, ok := v.(string); ok && sendVerbs[strings.ToLower(strings.TrimSpace(s))] {
				return true
			}
		}
	}
	for _, w := range words(tool) {
		if sendVerbs[w] && w != "text" && w != "message" && w != "email" { // "extract_text", "messages", "email" (a reader) don't send
			return true
		}
	}
	return false
}

const ( // Event.Outcome
	OutcomeLaunched = "launched"
	OutcomeRan      = "ran"
	OutcomeAsked    = "asked"
	OutcomeBlocked  = "blocked"
	OutcomeFailed   = "failed"
	OutcomeStopped  = "stopped"
	OutcomeFired    = "fired"
)

// Event is one row of the autonomy activity log (cc_autonomy_events).
type Event struct {
	ID                     int64
	HouseholdID            string
	UserID                 *int64
	Source, SourceID, Tool string
	Effect                 Effect
	Outcome                string
	RuleID                 *int64
	Reason                 string
	Detail                 map[string]any
	CreatedAt              time.Time
}
