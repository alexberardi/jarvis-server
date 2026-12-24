//go:build contract

package contract

import (
	"net/http"
	"testing"
)

// TestAuthSignInCodes is N2's QR sign-in (jarvisd-only): POST /auth/signin-codes mints a code
// for the caller, and POST /auth/signin-codes/redeem trades it once for a login's response.
func TestAuthSignInCodes(t *testing.T) {
	if !Jarvisd() {
		t.Skip("contract: QR sign-in codes are jarvisd-only (no legacy equivalent); set " + EnvImpl + "=jarvisd")
	}
	tg := T(t)
	u := NewUser(t)
	minted := tg.Post(t, Auth, "/auth/signin-codes", nil, u.H()).Expect(http.StatusCreated, Obj{
		"code": NonEmptyString, "expires_at": TimestampUTC, "url": NonEmptyString, "qr_svg": NonEmptyString,
	}).Object()
	body := map[string]any{"code": minted["code"]}
	tg.Post(t, Auth, "/auth/signin-codes/redeem", body).
		Expect(http.StatusOK, All(tokenResponse, Open{"user": Open{"id": Eq(u.ID)}}))
	tg.Post(t, Auth, "/auth/signin-codes/redeem", body).
		ExpectError(http.StatusUnauthorized, "Invalid or expired sign-in code")
	tg.Post(t, Auth, "/auth/signin-codes", nil).ExpectError(http.StatusUnauthorized, "Not authenticated")
	tg.Post(t, Auth, "/auth/signin-codes/redeem", map[string]any{}).
		ExpectStatus(http.StatusUnprocessableEntity).ExpectShape(ValidationError("body", "code"))
}
