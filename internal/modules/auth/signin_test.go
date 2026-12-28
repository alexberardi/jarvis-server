package auth

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// TestSignInCodes is N2 (docs/SIMPLE-SETUP.md): a signed-in user mints a short-lived code, the
// phone redeems it once for the same session a login gives.
func TestSignInCodes(t *testing.T) {
	e := newEnv(t)
	u := e.register()

	m := e.expect(201, "", "POST", "/auth/signin-codes", nil, bearerH(u.access))
	code := m["code"].(string)
	if len(code) < 40 || !strings.HasPrefix(m["qr_svg"].(string), "<svg") {
		t.Fatalf("mint: %v", m)
	}
	exp, err := time.Parse(time.RFC3339, m["expires_at"].(string))
	if err != nil || time.Until(exp) > signInCodeTTL || time.Until(exp) < signInCodeTTL-time.Minute {
		t.Fatalf("expires_at %v %v", m["expires_at"], err)
	}
	// Stored hashed, never in plain.
	if n, _ := count(context.Background(), e.db.Read, `SELECT COUNT(*) FROM auth_signin_codes WHERE code_hash = ?`, sha256Hex(code)); n != 1 {
		t.Fatalf("stored rows by hash: %d", n)
	}
	if n, _ := count(context.Background(), e.db.Read, `SELECT COUNT(*) FROM auth_signin_codes WHERE code_hash = ?`, code); n != 0 {
		t.Fatal("code stored in plain")
	}

	r := e.expect(200, "", "POST", "/auth/signin-codes/redeem", map[string]any{"code": code}, nil)
	if r["user"].(map[string]any)["email"] != u.email || r["refresh_token"] == "" {
		t.Fatalf("redeem: %v", r)
	}
	e.expect(200, "", "GET", "/households", nil, bearerH(r["access_token"].(string)))
	e.expect(200, "", "POST", "/auth/refresh", map[string]any{"refresh_token": r["refresh_token"]}, nil)

	// Single use.
	e.expect(401, "Invalid or expired sign-in code", "POST", "/auth/signin-codes/redeem", map[string]any{"code": code}, nil)
	// Unknown.
	e.expect(401, "Invalid or expired sign-in code", "POST", "/auth/signin-codes/redeem", map[string]any{"code": "nope"}, nil)
	// Minting needs a session.
	e.expect(401, "", "POST", "/auth/signin-codes", nil, nil)
}

func TestSignInCodeExpiresAndIsReplaced(t *testing.T) {
	e := newEnv(t)
	u := e.register()
	clock := withClock(t, time.Now().UTC())

	old := e.expect(201, "", "POST", "/auth/signin-codes", nil, bearerH(u.access))["code"].(string)
	fresh := e.expect(201, "", "POST", "/auth/signin-codes", nil, bearerH(u.access))["code"].(string)
	// A new code replaces the user's unused one (only the latest QR on screen works).
	e.expect(401, "Invalid or expired sign-in code", "POST", "/auth/signin-codes/redeem", map[string]any{"code": old}, nil)

	*clock = clock.Add(signInCodeTTL + time.Second)
	e.expect(401, "Invalid or expired sign-in code", "POST", "/auth/signin-codes/redeem", map[string]any{"code": fresh}, nil)
}

func TestSignInCodeInactiveUser(t *testing.T) {
	e := newEnv(t)
	u := e.register()
	code := e.expect(201, "", "POST", "/auth/signin-codes", nil, bearerH(u.access))["code"].(string)
	if _, err := e.db.Write.Exec(`UPDATE auth_users SET is_active = 0 WHERE id = ?`, u.id); err != nil {
		t.Fatal(err)
	}
	e.expect(401, "Invalid or expired sign-in code", "POST", "/auth/signin-codes/redeem", map[string]any{"code": code}, nil)
}

func TestSignInCodeRedeemIsRateLimited(t *testing.T) {
	e := newEnv(t, func(m *Module) { m.RateLimit = RateLimit{IPPerMinute: 2} })
	for i := range 3 {
		code, _ := e.do("POST", "/auth/signin-codes/redeem", map[string]any{"code": "x"}, nil)
		if want := map[bool]int{true: 429, false: 401}[i == 2]; code != want {
			t.Fatalf("attempt %d: %d, want %d", i, code, want)
		}
	}
}

// The QR's link names the server the phone should use: the config port on the host the web
// app was reached at.
func TestSignInCodeLink(t *testing.T) {
	e := newEnv(t)
	u := e.register()
	r := httptest.NewRequest("POST", "/auth/signin-codes", nil)
	r.Host = "192.168.1.5:7710"
	r.RemoteAddr = "192.0.2.1:1234"
	r.Header.Set("Authorization", "Bearer "+u.access)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != 201 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var m struct{ Code, URL string }
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	link, err := url.Parse(m.URL)
	if err != nil || link.Scheme != "jarvis" || link.Host != "signin" {
		t.Fatalf("url %q %v", m.URL, err)
	}
	if q := link.Query(); q.Get("server") != "http://192.168.1.5:7700" || q.Get("code") != m.Code {
		t.Fatalf("url %q", m.URL)
	}
}

// Revoking every session (password change, log out everywhere) also kills an unused code, so
// a QR minted just before cannot mint a fresh session after.
func TestSignInCodeDiesWithSessions(t *testing.T) {
	e := newEnv(t)
	u := e.register()
	mint := func(access string) string {
		return e.expect(201, "", "POST", "/auth/signin-codes", nil, bearerH(access))["code"].(string)
	}
	code := mint(u.access)
	e.expect(200, "", "POST", "/auth/change-password", map[string]any{"current_password": u.password, "new_password": "newpassword1"}, bearerH(u.access))
	e.expect(401, "Invalid or expired sign-in code", "POST", "/auth/signin-codes/redeem", map[string]any{"code": code}, nil)

	r := e.expect(200, "", "POST", "/auth/login", map[string]any{"email": u.email, "password": "newpassword1"}, nil)
	code = mint(r["access_token"].(string))
	e.expect(204, "", "POST", "/auth/logout", map[string]any{"refresh_token": r["refresh_token"], "all_devices": true}, nil)
	e.expect(401, "Invalid or expired sign-in code", "POST", "/auth/signin-codes/redeem", map[string]any{"code": code}, nil)
}

// Item #192: the admin web app reached through a tunnel (Host with no port). The link must name
// a server, or the phone redeems on whatever server it knew and reports the code expired: the
// config row's public URL when the operator set one, else the config listener on the LAN.
func TestSignInCodeLinkThroughTunnel(t *testing.T) {
	mint := func(e *env, gateway bool) string {
		u := e.register()
		r := httptest.NewRequest("POST", "/auth/signin-codes", nil)
		r.Host = "admin-staging.example.io"
		r.RemoteAddr = "192.0.2.1:1234"
		if gateway {
			r.Header.Set(httpx.GatewayPrefixHeader, "/api")
		}
		r.Header.Set("Authorization", "Bearer "+u.access)
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, r)
		var m struct{ URL string }
		if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil || rec.Code != 201 {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		link, err := url.Parse(m.URL)
		if err != nil {
			t.Fatal(err)
		}
		return link.Query().Get("server")
	}
	lan := func(m *Module) { m.lanAddr = func() string { return "10.0.0.107" } }
	public := func(m *Module) {
		m.ConfigPublicURL = func(context.Context) string { return "https://config.example.io" }
	}
	for _, gw := range []bool{false, true} {
		if got := mint(newEnv(t, lan, public), gw); got != "https://config.example.io" {
			t.Errorf("gateway=%v, public URL set: server=%q", gw, got)
		}
		if got := mint(newEnv(t, lan), gw); got != "http://10.0.0.107:7700" {
			t.Errorf("gateway=%v, no public URL: server=%q, want the LAN config URL", gw, got)
		}
	}
}

// Setup parity item 6: a new invite answers the QR a phone scans to join, with the same server
// as the sign-in QR; the list does not carry it.
func TestInviteQRLink(t *testing.T) {
	e := newEnv(t)
	u := e.register()
	r := httptest.NewRequest("POST", "/households/"+u.household+"/invites", strings.NewReader(`{}`))
	r.Host = "192.168.1.5:7710"
	r.RemoteAddr = "192.0.2.1:1234"
	r.Header.Set("Authorization", "Bearer "+u.access)
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != 201 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var m struct {
		Code, URL string
		QRSVG     string `json:"qr_svg"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	link, err := url.Parse(m.URL)
	if err != nil || link.Scheme != "jarvis" || link.Host != "join" || !strings.HasPrefix(m.QRSVG, "<svg") {
		t.Fatalf("url %q qr %.20q %v", m.URL, m.QRSVG, err)
	}
	if q := link.Query(); q.Get("server") != "http://192.168.1.5:7700" || q.Get("code") != m.Code {
		t.Fatalf("url %q", m.URL)
	}
	list := e.list("GET", "/households/"+u.household+"/invites", bearerH(u.access))
	if _, ok := list[0]["qr_svg"]; ok {
		t.Fatalf("list carries the QR: %v", list[0])
	}
}
