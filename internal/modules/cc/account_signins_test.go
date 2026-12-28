package cc

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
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
	auth      []string // each token call's Authorization header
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
		g.auth = append(g.auth, r.Header.Get("Authorization"))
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
	desk7 := e.createNode("desk-7", "hh-1")    // user 7's computer
	desk8 := e.createNode("desk-8", "hh-1")    // user 8's computer
	deskNone := e.createNode("desk-0", "hh-1") // a computer nobody is signed in on
	for id, owner := range map[string]any{"desk-7": 7, "desk-8": 8, "desk-0": nil} {
		if _, err := e.d.Write.Exec(`UPDATE cc_nodes SET node_kind = 'desktop', owner_user_id = ? WHERE node_id = ?`, owner, id); err != nil {
			t.Fatal(err)
		}
	}
	g := newFakeGoogle(t)
	path := "/api/v0/mobile/household/hh-1/accounts"
	ctx := context.Background()

	// No app yet: a plain answer that points to Advanced.
	list := e.do("GET", path, nil, bearer("tok-7")).want(200).json()["accounts"].([]any)
	if len(list) != 3 || list[0].(map[string]any)["provider"] != "google" || list[0].(map[string]any)["ready"] != false {
		t.Fatalf("accounts = %v", list)
	}
	e.do("POST", path+"/google/sign-in", nil, bearer("tok-7")).
		detail(409, "Google sign-in isn't set up yet. An admin can set it up under Accounts > Advanced.")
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
	// User 8's own computer asks for Drive: it widens user 8's sign-in, never user 7's.
	drive := "https://www.googleapis.com/auth/drive"
	e.do("PUT", scopes, map[string]any{"packages": map[string]any{"files": map[string]any{"google": []string{drive}}}}, desk8.h()).want(204)
	var pkg string
	if err := e.d.Read.QueryRow(`SELECT package FROM cc_provider_scopes WHERE node_id = 'desk-8'`).Scan(&pkg); err != nil || pkg != "files" {
		t.Fatalf("package = %q, %v", pkg, err)
	}
	au8, _ := url.Parse(e.do("POST", path+"/google/sign-in", nil, bearer("tok-8")).want(200).json()["authorize_url"].(string))
	if sc := au8.Query().Get("scope"); !strings.Contains(sc, drive) || !strings.Contains(sc, "calendar.readonly") {
		t.Fatalf("user 8's scopes = %s", sc)
	}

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
	// The callback stores nothing: it sends the browser to Accounts to confirm the link there.
	loc := finishAccountSignIn(t, e, g, au.String())
	confirm := loc.Query().Get("confirm")
	if loc.Path != "/accounts" || confirm == "" || confirm == q.Get("state") {
		t.Fatalf("callback sent the browser to %s", loc)
	}
	if _, err := e.m.accountRow(ctx, "hh-1", 7, "google"); !errors.Is(err, errNotSignedIn) {
		t.Fatalf("stored before the member confirmed: %v", err)
	}
	e.do("GET", "/api/v0/accounts/oauth/callback?code=code-1&state="+url.QueryEscape(q.Get("state")), nil, nil).want(400)
	pending := path + "/pending/" + confirm
	if p := e.do("GET", pending, nil, bearer("tok-7")).want(200).json(); p["provider"] != "google" || p["label"] != "Google" ||
		p["email"] != "jordan@example.com" || p["user"] != "user7@example.com" || p["household"] != "Household hh-1" {
		t.Fatalf("pending = %v", p)
	}
	e.do("GET", "/api/v0/mobile/household/hh-2/accounts/pending/"+confirm, nil, bearer("tok-7")).want(403) // not their household
	e.do("POST", pending+"/confirm", nil, bearer("tok-7")).want(204)
	e.do("POST", pending+"/confirm", nil, bearer("tok-7")).want(404) // once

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
	if fmt.Sprint(acct["used_for"]) != "[]" {
		t.Fatalf("used_for = %v", acct["used_for"]) // the old report names no add-on (item 254)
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
	// What user 7's own computer asks counts for them too.
	e.do("PUT", scopes, map[string]any{"providers": map[string]any{"google": []string{"https://www.googleapis.com/auth/tasks"}}}, desk7.h()).want(204)
	if got, _ := e.m.memberScopes(ctx, "hh-1", 7, "google"); strings.Join(got, " ") != "https://www.googleapis.com/auth/calendar.readonly https://www.googleapis.com/auth/gmail.readonly https://www.googleapis.com/auth/tasks" {
		t.Fatalf("user 7's scopes = %v", got)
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
	e.do("GET", tok+"8", nil, n1.h()).want(404) // not signed in
	// A computer gets only the tokens of the member signed in on it.
	e.do("GET", tok+"7", nil, desk7.h()).want(200)
	e.do("GET", tok+"7", nil, desk8.h()).detail(403, "This computer can only use the sign-in of the member signed in on it")
	e.do("GET", tok+"8", nil, desk7.h()).want(403)
	e.do("GET", tok+"7", nil, deskNone.h()).want(403)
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
	g := newFakeGoogle(t)
	ctx := context.Background()
	for _, hh := range []string{"hh-1", "hh-2", "hh-3"} {
		if err := e.m.saveAccountSignIn(ctx, hh, 7, "google", "jordan@example.com", "openid email",
			accountTokens{ClientID: "own-id", Token: &oauth2.Token{AccessToken: "at", RefreshToken: "rt-" + hh}}); err != nil {
			t.Fatal(err)
		}
		e.m.accountRefresh.Store(accountRefreshKey(hh, 7, "google"), &sync.Mutex{})
	}
	// Revocations run once the purge's transaction ends; wait for them.
	revoked := func(want string) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			g.mu.Lock()
			got := strings.Join(g.revoked, ",")
			g.mu.Unlock()
			if got == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("revoked = %q, want %q", got, want)
			}
		}
	}
	locked := func(hh string) bool { _, ok := e.m.accountRefresh.Load(accountRefreshKey(hh, 7, "google")); return ok }
	rows := func(hh string) int {
		var c int
		if err := e.d.Read.QueryRow(`SELECT COUNT(*) FROM cc_account_signins WHERE user_id = 7 AND household_id LIKE ?`, hh).Scan(&c); err != nil {
			t.Fatal(err)
		}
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
	// A rolled-back purge revokes nothing.
	tx, err := e.d.Write.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := e.m.PurgeUserHousehold(ctx, tx, 7, "hh-1"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	purge(func(tx *sql.Tx) error { return e.m.PurgeUserHousehold(ctx, tx, 7, "hh-1") })
	if rows("hh-1") != 0 || rows("hh-2") != 1 {
		t.Fatal("leaving hh-1:", rows("hh-1"), rows("hh-2"))
	}
	revoked("rt-hh-1")
	if locked("hh-1") || !locked("hh-2") {
		t.Fatal("refresh locks:", locked("hh-1"), locked("hh-2"))
	}
	purge(func(tx *sql.Tx) error { return e.m.PurgeHousehold(ctx, tx, "hh-3") })
	revoked("rt-hh-1,rt-hh-3")
	purge(func(tx *sql.Tx) error { return e.m.PurgeUser(ctx, tx, 7) })
	if rows("%") != 0 {
		t.Fatal("user delete left", rows("%"))
	}
	revoked("rt-hh-1,rt-hh-3,rt-hh-2")
}

// A member removed from the household while signing in: the tokens are revoked, never stored.
func TestAccountSignInRemovedMember(t *testing.T) {
	e := newEnv(t, envOpts{noMQTT: true})
	e.auth.addUser(7, "hh-1", "member")
	g := newFakeGoogle(t)
	ctx := context.Background()
	for k, v := range map[string]string{"accounts.google.client_id": "own-id", "accounts.google.client_secret": "own-secret"} {
		if err := e.m.Settings().Set(ctx, k, v, settings.Scope{}); err != nil {
			t.Fatal(err)
		}
	}
	au, _ := url.Parse(e.do("POST", "/api/v0/mobile/household/hh-1/accounts/google/sign-in", nil, bearer("tok-7")).want(200).json()["authorize_url"].(string))
	g.mu.Lock()
	g.challenge = au.Query().Get("code_challenge")
	g.mu.Unlock()
	e.auth.removeMember(7, "hh-1")
	e.do("GET", "/api/v0/accounts/oauth/callback?code=code-1&state="+url.QueryEscape(au.Query().Get("state")), nil, nil).want(403)
	// Removed between the callback and the confirm: refused.
	e.auth.addUser(8, "hh-1", "member")
	loc := finishAccountSignIn(t, e, g, startAccountSignIn(t, e, "tok-8", nil))
	e.auth.removeMember(8, "hh-1")
	e.do("POST", "/api/v0/mobile/household/hh-1/accounts/pending/"+loc.Query().Get("confirm")+"/confirm", nil, bearer("tok-8")).want(403)
	var c int
	e.d.Read.QueryRow(`SELECT COUNT(*) FROM cc_account_signins`).Scan(&c)
	g.mu.Lock()
	defer g.mu.Unlock()
	if c != 0 || strings.Join(g.revoked, ",") != "rt-1" {
		t.Fatalf("rows = %d, revoked = %v", c, g.revoked)
	}
}

// A member can have at most five sign-ins under way.
func TestAccountSignInPendingCap(t *testing.T) {
	e := newEnv(t, envOpts{noMQTT: true})
	e.auth.addUser(7, "hh-1", "member")
	e.auth.addUser(8, "hh-1", "member")
	if err := e.m.Settings().Set(context.Background(), "accounts.google.client_id", "own-id", settings.Scope{}); err != nil {
		t.Fatal(err)
	}
	path := "/api/v0/mobile/household/hh-1/accounts/google/sign-in"
	for range maxPendingSignIns {
		e.do("POST", path, nil, bearer("tok-7")).want(200)
	}
	e.do("POST", path, nil, bearer("tok-7")).detail(429, "Too many sign-ins started. Finish one, or try again in 10 minutes.")
	e.do("POST", path, nil, bearer("tok-8")).want(200) // per member
}

// setOwnGoogleApp sets the household's own Google app, the one fakeGoogle accepts.
func setOwnGoogleApp(t *testing.T, e *env) {
	t.Helper()
	for k, v := range map[string]string{"accounts.google.client_id": "own-id", "accounts.google.client_secret": "own-secret"} {
		if err := e.m.Settings().Set(context.Background(), k, v, settings.Scope{}); err != nil {
			t.Fatal(err)
		}
	}
}

// startAccountSignIn starts a Google sign-in in hh-1 as tok; it returns the authorize URL.
func startAccountSignIn(t *testing.T, e *env, tok string, body any) string {
	t.Helper()
	return e.do("POST", "/api/v0/mobile/household/hh-1/accounts/google/sign-in", body, bearer(tok)).want(200).json()["authorize_url"].(string)
}

// finishAccountSignIn plays the provider sending a browser back with code-1, in whoever's
// browser opened authorizeURL; it returns where jarvisd sent that browser next.
func finishAccountSignIn(t *testing.T, e *env, g *fakeGoogle, authorizeURL string) *url.URL {
	t.Helper()
	au, err := url.Parse(authorizeURL)
	if err != nil {
		t.Fatal(err)
	}
	g.mu.Lock()
	g.challenge = au.Query().Get("code_challenge")
	g.mu.Unlock()
	rec := httptest.NewRecorder()
	e.m.handleAccountCallback(rec, httptest.NewRequest("GET", accountCallbackPath+"?code=code-1&state="+url.QueryEscape(au.Query().Get("state")), nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("callback = %d %s", rec.Code, rec.Body)
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func (g *fakeGoogle) revokedList() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return strings.Join(g.revoked, ",")
}

func accountRows(t *testing.T, e *env) int {
	t.Helper()
	var c int
	if err := e.d.Read.QueryRow(`SELECT COUNT(*) FROM cc_account_signins`).Scan(&c); err != nil {
		t.Fatal(err)
	}
	return c
}

// Login CSRF (loop item #114): member 7's sign-in link, finished in someone else's browser, never
// lands under member 7. Another user presenting the confirm is refused, and the tokens are revoked.
func TestAccountSignInConfirmOtherUser(t *testing.T) {
	e := newEnv(t, envOpts{noMQTT: true})
	e.auth.addUser(7, "hh-1", "member")
	e.auth.addUser(8, "hh-1", "member")
	e.auth.addUser(9, "hh-2", "member")
	g := newFakeGoogle(t)
	setOwnGoogleApp(t, e)

	// A member of the same household confirms it: refused, revoked, gone for 7 too.
	c1 := finishAccountSignIn(t, e, g, startAccountSignIn(t, e, "tok-7", nil)).Query().Get("confirm")
	e.do("POST", "/api/v0/mobile/household/hh-1/accounts/pending/"+c1+"/confirm", nil, bearer("tok-8")).
		detail(403, "Someone else started this sign-in, so it wasn't linked to you. Start your own from Accounts.")
	if accountRows(t, e) != 0 || g.revokedList() != "rt-1" {
		t.Fatalf("rows = %d, revoked = %s", accountRows(t, e), g.revokedList())
	}
	e.do("POST", "/api/v0/mobile/household/hh-1/accounts/pending/"+c1+"/confirm", nil, bearer("tok-7")).want(404)

	// Someone in another household only looks at it: refused the same way, never shown.
	c2 := finishAccountSignIn(t, e, g, startAccountSignIn(t, e, "tok-7", nil)).Query().Get("confirm")
	if b := e.do("GET", "/api/v0/mobile/household/hh-2/accounts/pending/"+c2, nil, bearer("tok-9")).want(403).body; strings.Contains(string(b), "jordan") {
		t.Fatalf("shown to another user: %s", b)
	}
	e.do("GET", "/api/v0/mobile/household/hh-1/accounts/pending/"+c2, nil, bearer("tok-7")).want(404)
	if accountRows(t, e) != 0 || g.revokedList() != "rt-1,rt-1" {
		t.Fatalf("rows = %d, revoked = %s", accountRows(t, e), g.revokedList())
	}

	// Cancelled by its member: dropped and revoked.
	c3 := finishAccountSignIn(t, e, g, startAccountSignIn(t, e, "tok-7", nil)).Query().Get("confirm")
	e.do("DELETE", "/api/v0/mobile/household/hh-1/accounts/pending/"+c3, nil, bearer("tok-7")).want(204)
	e.do("POST", "/api/v0/mobile/household/hh-1/accounts/pending/"+c3+"/confirm", nil, bearer("tok-7")).want(404)
	if accountRows(t, e) != 0 || g.revokedList() != "rt-1,rt-1,rt-1" {
		t.Fatalf("rows = %d, revoked = %s", accountRows(t, e), g.revokedList())
	}
}

// An exchanged sign-in nobody confirms expires: nothing is stored and its tokens are revoked.
// From the app, the callback hands the confirm to the app's own page.
func TestAccountSignInPendingExpires(t *testing.T) {
	e := newEnv(t, envOpts{noMQTT: true})
	e.auth.addUser(7, "hh-1", "member")
	g := newFakeGoogle(t)
	setOwnGoogleApp(t, e)
	loc := finishAccountSignIn(t, e, g, startAccountSignIn(t, e, "tok-7", map[string]any{"app": true}))
	confirm := loc.Query().Get("confirm")
	if loc.Scheme+"://"+loc.Host != authCompleteURI || loc.Query().Get("provider") != "google" || confirm == "" {
		t.Fatalf("app sent to %s", loc)
	}
	e.advance(accountConfirmTTL + time.Second)
	startAccountSignIn(t, e, "tok-7", nil) // starting another sweeps the expired one
	if g.revokedList() != "rt-1" {
		t.Fatalf("revoked = %s", g.revokedList())
	}
	e.do("POST", "/api/v0/mobile/household/hh-1/accounts/pending/"+confirm+"/confirm", nil, bearer("tok-7")).
		detail(404, "That sign-in has expired. Start it again from Accounts.")

	// Expired, and tried before anything swept it: refused and revoked all the same.
	confirm = finishAccountSignIn(t, e, g, startAccountSignIn(t, e, "tok-7", nil)).Query().Get("confirm")
	e.advance(accountConfirmTTL + time.Second)
	e.do("POST", "/api/v0/mobile/household/hh-1/accounts/pending/"+confirm+"/confirm", nil, bearer("tok-7")).want(404)
	if accountRows(t, e) != 0 || g.revokedList() != "rt-1,rt-1" {
		t.Fatalf("rows = %d, revoked = %s", accountRows(t, e), g.revokedList())
	}
}

// Item 197: a built-in Jarvis app (Google's, Microsoft's) needs the relay (items 201, 202,
// TestAccountSignInGoogleRelay, TestAccountSignInMicrosoftRelay): without one it isn't ready, and the
// home's own app still works.
func TestAccountSignInBuiltinApp(t *testing.T) {
	for _, p := range []string{"google", "microsoft"} {
		old := signInProviders[p]
		prov := old
		prov.ClientID = "builtin-" + p + "-id"
		signInProviders[p] = prov
		t.Cleanup(func() { signInProviders[p] = old })
	}
	e := newEnv(t, envOpts{noMQTT: true})
	e.auth.addUser(7, "hh-1", "member")
	path := "/api/v0/mobile/household/hh-1/accounts"
	ready := map[string]any{}
	for _, a := range e.do("GET", path, nil, bearer("tok-7")).want(200).json()["accounts"].([]any) {
		ready[a.(map[string]any)["provider"].(string)] = a.(map[string]any)["ready"]
	}
	if ready["google"] != false || ready["microsoft"] != false || ready["spotify"] != false {
		t.Fatalf("ready = %v", ready)
	}
	for _, p := range []string{"google", "microsoft"} {
		e.do("POST", path+"/"+p+"/sign-in", nil, bearer("tok-7")).want(409)
		if err := e.m.Settings().Set(context.Background(), "accounts."+p+".client_id", "own-id", settings.Scope{HouseholdID: "hh-1"}); err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(e.do("POST", path+"/"+p+"/sign-in", nil, bearer("tok-7")).want(200).json()["authorize_url"].(string))
		if err != nil || u.Query().Get("client_id") != "own-id" {
			t.Fatalf("%s own app: %v %v", p, u, err)
		}
	}
}
