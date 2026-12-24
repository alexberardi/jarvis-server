package cc

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// fakeGoogle is a provider's sign-in: an authorize step the test plays itself and a token
// endpoint that checks PKCE. The first token expires at once, so the first hand-off refreshes.
type fakeGoogle struct {
	mu        sync.Mutex
	challenge string
	grants    []string
	revoked   []string
	failNext  bool // the next refresh is refused (a revoked sign-in)
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	t.Helper()
	g := &fakeGoogle{}
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	// An unsigned id token naming who signed in (jarvisd reads it straight off the token endpoint).
	idToken := "e30." + base64.RawURLEncoding.EncodeToString([]byte(`{"email":"jordan@example.com"}`)) + ".sig"
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		g.mu.Lock()
		defer g.mu.Unlock()
		g.grants = append(g.grants, r.Form.Get("grant_type"))
		if id, secret := r.Form.Get("client_id"), r.Form.Get("client_secret"); id != "own-id" || secret != "own-secret" {
			writeJSON(w, 401, map[string]any{"error": "invalid_client"})
			return
		}
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if r.Form.Get("code") != "code-1" || base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
				writeJSON(w, 400, map[string]any{"error": "invalid_grant"})
				return
			}
			writeJSON(w, 200, map[string]any{"access_token": "at-1", "token_type": "Bearer", "refresh_token": "rt-1",
				"expires_in": 1, "id_token": idToken, "scope": "openid email https://www.googleapis.com/auth/calendar.readonly"})
		case "refresh_token":
			if g.failNext || r.Form.Get("refresh_token") != "rt-1" {
				g.failNext = false
				writeJSON(w, 400, map[string]any{"error": "invalid_grant"})
				return
			}
			writeJSON(w, 200, map[string]any{"access_token": "at-2", "token_type": "Bearer", "expires_in": 3600})
		}
	})
	mux.HandleFunc("POST /revoke", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		g.mu.Lock()
		g.revoked = append(g.revoked, r.Form.Get("token"))
		g.mu.Unlock()
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	old := signInProviders["google"]
	p := old
	p.Endpoint.AuthURL, p.Endpoint.TokenURL = srv.URL+"/authorize", srv.URL+"/token"
	p.RevokeURL = srv.URL + "/revoke"
	signInProviders["google"] = p
	t.Cleanup(func() { signInProviders["google"] = old })
	return g
}

func TestAccountSignIn(t *testing.T) {
	e := newEnv(t, envOpts{noMQTT: true})
	e.auth.addUser(7, "hh-1", "member")
	e.auth.addUser(8, "hh-1", "member")
	e.auth.addUser(9, "hh-2", "member")
	n1 := e.createNode("node-1", "hh-1")
	n2 := e.createNode("node-2", "hh-2")
	g := newFakeGoogle(t)
	path := "/api/v0/mobile/household/hh-1/accounts"
	ctx := context.Background()

	// No app yet: a plain answer that points to Advanced.
	list := e.do("GET", path, nil, bearer("tok-7")).want(200).json()["accounts"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["provider"] != "google" || list[0].(map[string]any)["ready"] != false {
		t.Fatalf("accounts = %v", list)
	}
	e.do("POST", path+"/google/sign-in", nil, bearer("tok-7")).
		detail(409, "Google sign-in isn't set up yet. An admin can enter your own Google app's client ID and secret under Accounts, Advanced.")
	e.do("POST", path+"/yahoo/sign-in", nil, bearer("tok-7")).detail(404, "No such sign-in provider")
	e.do("POST", path+"/google/sign-in", nil, bearer("tok-9")).want(403)

	for k, v := range map[string]string{"accounts.google.client_id": "own-id", "accounts.google.client_secret": "own-secret"} {
		if err := e.m.Settings().Set(ctx, k, v, settings.Scope{}); err != nil {
			t.Fatal(err)
		}
	}

	// A node reports what its packages ask for; a sign-in asks for all of it.
	scopes := "/api/v0/node/provider-scopes"
	e.do("PUT", scopes, map[string]any{"providers": map[string]any{"yahoo": []string{"x"}}}, n1.h()).want(400)
	e.do("PUT", scopes, map[string]any{"providers": map[string]any{"google": []string{"https://www.googleapis.com/auth/calendar.readonly"}}}, n1.h()).want(204)
	e.do("PUT", scopes, map[string]any{"providers": map[string]any{"google": []string{"https://mail.google.com/"}}}, n2.h()).want(204) // another home

	start := e.do("POST", path+"/google/sign-in", nil, bearer("tok-7")).want(200).json()
	au, err := url.Parse(start["authorize_url"].(string))
	if err != nil {
		t.Fatal(err)
	}
	q := au.Query()
	if q.Get("client_id") != "own-id" || q.Get("redirect_uri") != e.srv.URL+"/api/v0/accounts/oauth/callback" ||
		q.Get("scope") != "openid email https://www.googleapis.com/auth/calendar.readonly" ||
		q.Get("access_type") != "offline" || q.Get("code_challenge_method") != "S256" || q.Get("state") == "" {
		t.Fatalf("authorize url = %s", au)
	}
	g.mu.Lock()
	g.challenge = q.Get("code_challenge")
	g.mu.Unlock()
	page := e.do("GET", "/api/v0/accounts/oauth/callback?code=code-1&state="+url.QueryEscape(q.Get("state")), nil, nil).want(200)
	if !strings.Contains(string(page.body), "Signed in") {
		t.Fatalf("page = %s", page.body)
	}
	e.do("GET", "/api/v0/accounts/oauth/callback?code=code-1&state="+url.QueryEscape(q.Get("state")), nil, nil).want(400)

	// Stored encrypted, listed without tokens, only for its owner.
	var enc string
	if err := e.d.Read.QueryRow(`SELECT secret_enc FROM cc_account_signins WHERE household_id = 'hh-1' AND user_id = 7 AND provider = 'google'`).Scan(&enc); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(enc, `"refresh_token"`) {
		t.Fatal("tokens stored in plain text")
	}
	got := e.do("GET", path, nil, bearer("tok-7")).want(200)
	if strings.Contains(string(got.body), "at-1") || strings.Contains(string(got.body), "rt-1") {
		t.Fatalf("the list shows a token: %s", got.body)
	}
	acct := got.json()["accounts"].([]any)[0].(map[string]any)
	if acct["signed_in"] != true || acct["email"] != "jordan@example.com" || acct["needs_more"] != false || acct["ready"] != true {
		t.Fatalf("my google = %v", acct)
	}
	if other := e.do("GET", path, nil, bearer("tok-8")).want(200).json()["accounts"].([]any)[0].(map[string]any); other["signed_in"] != false {
		t.Fatalf("user 8 sees user 7's sign-in: %v", other)
	}

	// A package asking for more: the sign-in needs asking again.
	e.do("PUT", scopes, map[string]any{"providers": map[string]any{"google": []string{
		"https://www.googleapis.com/auth/calendar.readonly", "https://www.googleapis.com/auth/gmail.readonly"}}}, n1.h()).want(204)
	if acct := e.do("GET", path, nil, bearer("tok-7")).want(200).json()["accounts"].([]any)[0].(map[string]any); acct["needs_more"] != true {
		t.Fatalf("after a new scope = %v", acct)
	}

	// The node gets a fresh access token, refreshed once, never the refresh token.
	tok := "/api/v0/node/provider-token/google?user_id="
	for range 2 {
		r := e.do("GET", tok+"7", nil, n1.h()).want(200)
		if b := string(r.body); !strings.Contains(b, `"access_token":"at-2"`) || strings.Contains(b, "rt-1") {
			t.Fatalf("hand-off = %s", b)
		}
	}
	g.mu.Lock()
	if grants := strings.Join(g.grants, ","); grants != "authorization_code,refresh_token" {
		t.Fatalf("token requests = %s", grants)
	}
	g.mu.Unlock()
	e.do("GET", tok+"8", nil, n1.h()).want(404)          // not signed in
	e.do("GET", tok+"7", nil, n2.h()).want(403)          // another home's node
	e.do("GET", tok+"7", nil, bearer("tok-7")).want(400) // only a node
	e.do("GET", "/api/v0/node/provider-token/yahoo?user_id=7", nil, n1.h()).want(404)

	// Only its owner signs it out; the provider is told, best effort.
	e.do("DELETE", path+"/google", nil, bearer("tok-8")).want(404)
	e.do("DELETE", path+"/google", nil, bearer("tok-7")).want(204)
	g.mu.Lock()
	if strings.Join(g.revoked, ",") != "rt-1" {
		t.Fatalf("revoked = %v", g.revoked)
	}
	g.mu.Unlock()
	e.do("GET", tok+"7", nil, n1.h()).want(404)
}

// A sign-in the provider no longer accepts: the node is told to have the member sign in again.
func TestAccountSignInExpired(t *testing.T) {
	e := newEnv(t, envOpts{noMQTT: true})
	e.auth.addUser(7, "hh-1", "member")
	n1 := e.createNode("node-1", "hh-1")
	g := newFakeGoogle(t)
	if err := e.m.saveAccountSignIn(context.Background(), "hh-1", 7, "google", "jordan@example.com", "openid email",
		accountTokens{ClientID: "own-id", ClientSecret: "own-secret", Token: &oauth2.Token{AccessToken: "at-1", RefreshToken: "rt-1", Expiry: time.Now().Add(-time.Minute)}}); err != nil {
		t.Fatal(err)
	}
	g.failNext = true
	e.do("GET", "/api/v0/node/provider-token/google?user_id=7", nil, n1.h()).
		detail(409, "The Google sign-in has expired. Sign in again under Accounts.")
}

// A member's stored sign-ins go when they leave a household (that household's only) and when the user is deleted.
func TestAccountSignInPurge(t *testing.T) {
	e := newEnv(t, envOpts{noMQTT: true})
	ctx := context.Background()
	for _, hh := range []string{"hh-1", "hh-2"} {
		if err := e.m.saveAccountSignIn(ctx, hh, 7, "google", "jordan@example.com", "openid email",
			accountTokens{ClientID: "own-id", Token: &oauth2.Token{AccessToken: "at", RefreshToken: "rt"}}); err != nil {
			t.Fatal(err)
		}
	}
	rows := func(hh string) int {
		var c int
		e.d.Read.QueryRow(`SELECT COUNT(*) FROM cc_account_signins WHERE user_id = 7 AND household_id LIKE ?`, hh).Scan(&c)
		return c
	}
	purge := func(f func(*sql.Tx) error) {
		tx, err := e.d.Write.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := f(tx); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	purge(func(tx *sql.Tx) error { return e.m.PurgeUserHousehold(ctx, tx, 7, "hh-1") })
	if rows("hh-1") != 0 || rows("hh-2") != 1 {
		t.Fatal("leaving hh-1:", rows("hh-1"), rows("hh-2"))
	}
	purge(func(tx *sql.Tx) error { return e.m.PurgeUser(ctx, tx, 7) })
	if rows("%") != 0 {
		t.Fatal("user delete left", rows("%"))
	}
}
