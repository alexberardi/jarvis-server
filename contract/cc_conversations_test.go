//go:build contract

package contract

import (
	"net/http"
	"testing"
)

// A member's chat conversations (docs/autonomy/ALWAYS-ON.md G3 "Conversations", loop item 226);
// jarvisd-only.
func TestCCConversations(t *testing.T) {
	if !Jarvisd() {
		t.Skip("contract: conversations are jarvisd-only (no legacy equivalent); set " + EnvImpl + "=jarvisd")
	}
	tg := T(t)
	u := SharedUser(t)
	base := "/api/v0/mobile/household/" + u.HouseholdID + "/conversations"
	tg.Get(t, CommandCenter, base+"?limit=5", u.H()).Expect(http.StatusOK, Obj{
		"conversations": ArrayOf(Obj{"id": String, "node_id": NullOr(String), "first_user_text": String,
			"started_at": String, "last_at": String, "open": Bool}),
		"next_before": NullOr(Int),
	})
	tg.Get(t, CommandCenter, base+"/contract-missing", u.H()).ExpectError(http.StatusNotFound, "Conversation not found")
}
