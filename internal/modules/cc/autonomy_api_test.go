package cc

import (
	"context"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/policy"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// The Autonomy page's API: members read the rules and their own activity, a household admin
// writes household rules and reads everyone's activity.
func TestAutonomyAPI(t *testing.T) {
	se := newSigEnv(t)
	member := se.auth.addUser(5, sigHH, authn.RoleMember)
	admin := se.auth.addUser(6, sigHH, authn.RoleAdmin)
	base := "/api/v0/mobile/household/" + sigHH + "/autonomy"

	got := se.do("GET", base, nil, bearer(member)).want(200).json()
	if got["can_edit"] != false || len(got["rules"].([]any)) != 0 {
		t.Fatalf("member view: %v", got)
	}

	rule := map[string]any{"tool": "get_weather", "effect": "allow", "note": "  harmless  "}
	se.do("PUT", base+"/rules", rule, bearer(member)).detail(403, "User has member role, requires admin or higher")
	se.do("PUT", base+"/rules", map[string]any{"tool": "get_weather", "effect": "sometimes"}, bearer(admin)).
		detail(400, "invalid rule: effect")
	se.do("PUT", base+"/rules", map[string]any{"tool": " ", "effect": "allow"}, bearer(admin)).detail(400, "invalid rule: tool")
	saved := se.do("PUT", base+"/rules", rule, bearer(admin)).want(200).json()
	if saved["scope"] != "household" || saved["note"] != "harmless" || saved["effect"] != "allow" || saved["updated_by"] != float64(6) {
		t.Fatalf("saved: %v", saved)
	}

	got = se.do("GET", base, nil, bearer(admin)).want(200).json()
	rules := got["rules"].([]any)
	if got["can_edit"] != true || len(rules) != 1 || rules[0].(map[string]any)["tool"] != "get_weather" {
		t.Fatalf("admin view: %v", got)
	}
	found := false
	for _, x := range got["tools"].([]any) {
		found = found || x.(map[string]any)["name"] == "get_weather"
	}
	if !found {
		t.Fatalf("a ruled tool is missing from the catalogue: %v", got["tools"])
	}
	// The rule decides: get_weather is allowed for the household now (auto-review agreeing).
	se.m.policy.Review = &stubReviewer{}
	if v := se.m.policy.Decide(context.Background(), sigHH, policy.Action{Tool: "get_weather"}); v.Effect != policy.Allow {
		t.Fatalf("verdict %+v", v)
	}

	id := saved["id"].(float64)
	path := base + "/rules/" + itoaInt(int(id))
	se.do("DELETE", path, nil, bearer(member)).detail(403, "User has member role, requires admin or higher")
	se.do("DELETE", path, nil, bearer(admin)).want(200)
	se.do("DELETE", path, nil, bearer(admin)).detail(404, "Rule not found")
	se.do("DELETE", base+"/rules/abc", nil, bearer(admin)).detail(404, "Rule not found")

	five, six := int64(5), int64(6)
	for _, e := range []policy.Event{
		{HouseholdID: sigHH, UserID: &five, Source: policy.SourceAutomation, Tool: "lock_door", Effect: policy.Allow, Outcome: policy.OutcomeRan},
		{HouseholdID: sigHH, UserID: &six, Source: policy.SourceErrandStep, Tool: "place_order", Effect: policy.Ask, Outcome: policy.OutcomeAsked,
			Reason: "auto-review: Spends money"},
	} {
		se.m.recordAutonomy(context.Background(), e)
	}
	mine := se.do("GET", base+"/activity", nil, bearer(member)).want(200).json()
	if evs := mine["events"].([]any); mine["all_members"] != false || len(evs) != 1 || evs[0].(map[string]any)["tool"] != "lock_door" {
		t.Fatalf("member activity: %v", mine)
	}
	all := se.do("GET", base+"/activity", nil, bearer(admin)).want(200).json()
	if evs := all["events"].([]any); all["all_members"] != true || len(evs) != 2 || evs[0].(map[string]any)["reason"] != "auto-review: Spends money" {
		t.Fatalf("admin activity: %v", all)
	}
}
