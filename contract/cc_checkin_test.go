//go:build contract

package contract

import (
	"net/http"
	"testing"
)

// The check-in's settings (docs/autonomy/ALWAYS-ON.md) are each member's own, per household;
// jarvisd-only.
func TestCCCheckin(t *testing.T) {
	if !Jarvisd() {
		t.Skip("contract: the check-in is jarvisd-only (no legacy equivalent); set " + EnvImpl + "=jarvisd")
	}
	tg := T(t)
	u := SharedUser(t)
	path := "/api/v0/mobile/household/" + u.HouseholdID + "/checkin"
	shape := Obj{"sources": ArrayOf(String), "start_hour": Int, "end_hour": Int}
	tg.Get(t, CommandCenter, path, u.H()).Expect(http.StatusOK, shape)
	t.Cleanup(func() {
		tg.do(CommandCenter, http.MethodPut, path, map[string]any{"sources": []any{}, "start_hour": 7, "end_hour": 22}, u.H())
	})
	tg.Do(t, CommandCenter, http.MethodPut, path, map[string]any{"sources": []any{"email"}, "start_hour": 7, "end_hour": 22}, u.H()).
		Expect(http.StatusOK, Obj{"sources": Eq([]any{"email"}), "start_hour": Eq(float64(7)), "end_hour": Eq(float64(22))})
	tg.Do(t, CommandCenter, http.MethodPut, path, map[string]any{"sources": []any{"email"}, "start_hour": 22, "end_hour": 7}, u.H()).
		ExpectStatus(http.StatusBadRequest)
}

// The check-in digest (docs/SIMPLE-SETUP.md, PhoneCheckin): the member's own latest check-in,
// grouped; empty lists, not 404, when there is nothing yet.
func TestCCCheckinDigest(t *testing.T) {
	if !Jarvisd() {
		t.Skip("contract: the check-in is jarvisd-only (no legacy equivalent); set " + EnvImpl + "=jarvisd")
	}
	tg := T(t)
	u := SharedUser(t)
	item := Obj{"id": Int, "kind": String, "title": String, "sender": String, "why": String, "when": String, "drafted": Bool, "remind_at": Optional(String)}
	tg.Get(t, CommandCenter, "/api/v0/mobile/household/"+u.HouseholdID+"/checkin/digest", u.H()).
		Expect(http.StatusOK, Obj{"needs_you": ArrayOf(item), "good_to_know": ArrayOf(item), "filed": Int,
			"brief_at": NullOr(String)})
}
