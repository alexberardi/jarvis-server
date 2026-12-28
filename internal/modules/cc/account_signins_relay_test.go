package cc

import (
	"bytes"
	"context"
	"crypto/sha256"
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

	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// fakeTokenRelay is jarvis-relay's exchange (item 201): POST /oauth/token?provider=… with the
// built-in client's code (and PKCE verifier) or refresh token; it adds the secret jarvisd never holds.
type fakeTokenRelay struct {
	mu        sync.Mutex
	challenge string
	requests  []url.Values // each accepted request's form, plus "provider" from the query
	// Item 209: /oauth/token wants the household JWT /v1/register issued, like push's /v1/send.
	valid        string   // the JWT /oauth/token accepts (the last one issued)
	registers    int      // /v1/register calls
	registerFail bool     // /v1/register answers 500 (the relay can't register the household)
	auth         []string // every /oauth/token call's "Authorization|X-Household-Id"
}

// jwts is jarvisd's RelayJWT against f (notifications' cache in miniature): cached per household,
// refresh registers again.
func (f *fakeTokenRelay) jwts() func(ctx context.Context, base, hh string, refresh bool) (string, error) {
	var mu sync.Mutex
	cache := map[string]string{}
	return func(ctx context.Context, base, hh string, refresh bool) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if j := cache[hh]; j != "" && !refresh {
			return j, nil
		}
		b, _ := json.Marshal(map[string]string{"household_id": hh})
		res, err := http.Post(base+"/v1/register", "application/json", bytes.NewReader(b))
		if err != nil {
			return "", err
		}
		defer res.Body.Close()
		var out struct{ JWT string }
		if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&out) != nil {
			return "", fmt.Errorf("register: HTTP %d", res.StatusCode)
		}
		cache[hh] = out.JWT
		return out.JWT, nil
	}
}

func newFakeTokenRelay(t *testing.T, live bool) (*fakeTokenRelay, *httptest.Server) {
	t.Helper()
	f := &fakeTokenRelay{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/register", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			HouseholdID string `json:"household_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.registerFail {
			w.WriteHeader(500)
			return
		}
		f.registers++
		f.valid = fmt.Sprintf("jwt-%s-%d", b.HouseholdID, f.registers)
		_ = json.NewEncoder(w).Encode(map[string]string{"jwt": f.valid})
	})
	if live { // a GET answers 405: the probe sees the endpoint
		mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			f.auth = append(f.auth, r.Header.Get("Authorization")+"|"+r.Header.Get("X-Household-Id"))
			ok := f.valid != "" && r.Header.Get("Authorization") == "Bearer "+f.valid && r.Header.Get("X-Household-Id") != ""
			f.mu.Unlock()
			if !ok {
				w.WriteHeader(401)
				return
			}
			_ = r.ParseForm()
			form := url.Values{}
			for k, v := range r.PostForm {
				form[k] = v
			}
			form.Set("provider", r.URL.Query().Get("provider"))
			f.mu.Lock()
			f.requests = append(f.requests, form)
			challenge := f.challenge
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			sum := sha256.Sum256([]byte(form.Get("code_verifier")))
			switch {
			case form.Get("grant_type") == "authorization_code" && form.Get("code") == "code-1" &&
				base64.RawURLEncoding.EncodeToString(sum[:]) == challenge:
				idToken := "e30." + base64.RawURLEncoding.EncodeToString([]byte(`{"email":"jordan@example.com"}`)) + ".sig"
				_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at-1", "token_type": "Bearer", "refresh_token": "rt-1",
					"expires_in": 1, "id_token": idToken, "scope": "openid email https://www.googleapis.com/auth/calendar.readonly"})
			case form.Get("grant_type") == "refresh_token" && form.Get("refresh_token") == "rt-1":
				_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at-2", "token_type": "Bearer", "expires_in": 3600})
			default:
				w.WriteHeader(400)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid_grant"})
			}
		})
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return f, srv
}

// Item 201: Google's built-in client signs in through the relay: ready only once the relay has
// /oauth/token, redirected to the relay's bounce with the home's return URL in the state, PKCE,
// no Gmail scopes, and the exchange and refresh go to the relay, never with a secret. A home's own
// app still wins and goes straight to Google.
func TestAccountSignInGoogleRelay(t *testing.T) {
	e := newEnv(t, envOpts{noMQTT: true})
	e.auth.addUser(7, "hh-1", "member")
	n1 := e.createNode("node-1", "hh-1")
	g := newFakeGoogle(t) // own-id only: a built-in request reaching Google fails as invalid_client
	ctx := context.Background()
	path := "/api/v0/mobile/household/hh-1/accounts"
	google := func() map[string]any {
		return e.do("GET", path, nil, bearer("tok-7")).want(200).json()["accounts"].([]any)[0].(map[string]any)
	}
	setRelay := func(u string) {
		if err := e.m.Settings().Set(ctx, settingOAuthRelayURL, u, settings.Scope{}); err != nil {
			t.Fatal(err)
		}
	}

	// No relay, or one without /oauth/token yet: coming soon.
	if a := google(); a["ready"] != false {
		t.Fatalf("no relay: %v", a)
	}
	_, dead := newFakeTokenRelay(t, false)
	setRelay(dead.URL)
	if a := google(); a["ready"] != false {
		t.Fatalf("relay without /oauth/token: %v", a)
	}
	e.do("POST", path+"/google/sign-in", nil, bearer("tok-7")).want(409)

	relay, srv := newFakeTokenRelay(t, true)
	e.m.RelayJWT = relay.jwts()
	setRelay(srv.URL + "/")
	if a := google(); a["ready"] != true || !strings.HasSuffix(a["callback_url"].(string), accountCallbackPath) {
		t.Fatalf("live relay: %v", a) // callback_url stays what an own app registers
	}

	e.do("PUT", "/api/v0/node/provider-scopes", map[string]any{"providers": map[string]any{"google": []string{
		"https://www.googleapis.com/auth/calendar.readonly", "https://www.googleapis.com/auth/gmail.readonly", "https://mail.google.com/"}}}, n1.h()).want(204)
	au, err := url.Parse(e.do("POST", path+"/google/sign-in", nil, bearer("tok-7")).want(200).json()["authorize_url"].(string))
	if err != nil {
		t.Fatal(err)
	}
	q := au.Query()
	if q.Get("client_id") != builtinGoogleClientID || q.Get("redirect_uri") != srv.URL+"/oauth/bounce" ||
		q.Get("scope") != "openid email https://www.googleapis.com/auth/calendar.readonly" || q.Get("code_challenge_method") != "S256" {
		t.Fatalf("authorize url = %s", au)
	}
	var st struct{ T, R string }
	if b, err := base64.RawURLEncoding.DecodeString(q.Get("state")); err != nil || json.Unmarshal(b, &st) != nil ||
		st.T == "" || st.R != e.srv.URL+accountCallbackPath {
		t.Fatalf("state = %s (%+v)", q.Get("state"), st)
	}
	relay.mu.Lock()
	relay.challenge = q.Get("code_challenge")
	relay.mu.Unlock()

	// The relay bounces the browser back with the state as sent; jarvisd exchanges through the relay.
	rec := httptest.NewRecorder()
	e.m.handleAccountCallback(rec, httptest.NewRequest("GET", accountCallbackPath+"?code=code-1&state="+url.QueryEscape(q.Get("state")), nil))
	loc, _ := url.Parse(rec.Header().Get("Location"))
	if rec.Code != http.StatusFound || loc.Query().Get("confirm") == "" {
		t.Fatalf("callback = %d %s, location %s", rec.Code, rec.Body, loc)
	}
	e.do("POST", path+"/pending/"+loc.Query().Get("confirm")+"/confirm", nil, bearer("tok-7")).want(204)
	if a := google(); a["signed_in"] != true || a["email"] != "jordan@example.com" || a["needs_more"] != false {
		t.Fatalf("signed in = %v", a) // Gmail isn't asked of the built-in client, so it doesn't nag
	}
	relay.mu.Lock()
	relay.valid = "rotated" // the relay no longer takes jarvisd's cached JWT
	relay.mu.Unlock()

	// The first token expires at once: the hand-off refreshes it through the relay.
	if b := string(e.do("GET", "/api/v0/node/provider-token/google?user_id=7", nil, n1.h()).want(200).body); !strings.Contains(b, `"access_token":"at-2"`) {
		t.Fatalf("hand-off = %s", b)
	}
	relay.mu.Lock()
	if len(relay.requests) != 2 {
		t.Fatalf("relay requests = %v", relay.requests)
	}
	ex, rf := relay.requests[0], relay.requests[1]
	// Item 209: each token call carries the household JWT; the stale one got a 401, one register, one retry.
	if strings.Join(relay.auth, ",") != "Bearer jwt-hh-1-1|hh-1,Bearer jwt-hh-1-1|hh-1,Bearer jwt-hh-1-2|hh-1" || relay.registers != 2 {
		t.Fatalf("relay auth = %v, registers %d", relay.auth, relay.registers)
	}
	relay.mu.Unlock()
	if ex.Get("provider") != "google" || ex.Get("code") != "code-1" || ex.Get("code_verifier") == "" ||
		ex.Get("redirect_uri") != srv.URL+"/oauth/bounce" || ex.Get("client_id") != builtinGoogleClientID || ex.Has("client_secret") {
		t.Fatalf("exchange = %v", ex)
	}
	if rf.Get("provider") != "google" || rf.Get("grant_type") != "refresh_token" || rf.Get("refresh_token") != "rt-1" || rf.Has("client_secret") {
		t.Fatalf("refresh = %v", rf)
	}
	g.mu.Lock()
	if len(g.grants) != 0 {
		t.Fatalf("Google's token endpoint was called: %v", g.grants)
	}
	g.mu.Unlock()

	// A home's own app wins: jarvisd's own callback, Gmail asked, straight to Google.
	for k, v := range map[string]string{"accounts.google.client_id": "own-id", "accounts.google.client_secret": "own-secret"} {
		if err := e.m.Settings().Set(ctx, k, v, settings.Scope{HouseholdID: "hh-1"}); err != nil {
			t.Fatal(err)
		}
	}
	au, _ = url.Parse(e.do("POST", path+"/google/sign-in", nil, bearer("tok-7")).want(200).json()["authorize_url"].(string))
	q = au.Query()
	if q.Get("client_id") != "own-id" || q.Get("redirect_uri") != e.srv.URL+accountCallbackPath || !strings.Contains(q.Get("scope"), "gmail.readonly") {
		t.Fatalf("own app authorize url = %s", au)
	}
	g.mu.Lock()
	g.challenge = q.Get("code_challenge")
	g.mu.Unlock()
	finishAccountSignIn(t, e, g, au.String())
	g.mu.Lock()
	if strings.Join(g.grants, ",") != "authorization_code" || strings.Contains(strings.Join(g.auth, ","), "Bearer") {
		t.Fatalf("own app token requests = %v, auth %v", g.grants, g.auth) // never the relay JWT
	}
	g.mu.Unlock()
	relay.mu.Lock()
	if len(relay.auth) != 3 {
		t.Fatalf("own app reached the relay: %v", relay.auth)
	}
	relay.mu.Unlock()
}

// Item 202: Microsoft's built-in Jarvis app (Entra, authority common) signs in through the relay like
// Google's: coming soon without it, the relay's bounce with PKCE and no secret, the exchange and refresh at
// <relay>/oauth/token?provider=microsoft. A home's own app goes straight to Microsoft.
func TestAccountSignInMicrosoftRelay(t *testing.T) {
	e := newEnv(t, envOpts{noMQTT: true})
	e.auth.addUser(7, "hh-1", "member")
	n1 := e.createNode("node-1", "hh-1")
	ctx := context.Background()
	path := "/api/v0/mobile/household/hh-1/accounts"
	microsoft := func() map[string]any {
		return e.do("GET", path, nil, bearer("tok-7")).want(200).json()["accounts"].([]any)[1].(map[string]any)
	}
	if a := microsoft(); a["provider"] != "microsoft" || a["ready"] != false {
		t.Fatalf("no relay: %v", a)
	}
	relay, srv := newFakeTokenRelay(t, true)
	e.m.RelayJWT = relay.jwts()
	if err := e.m.Settings().Set(ctx, settingOAuthRelayURL, srv.URL, settings.Scope{}); err != nil {
		t.Fatal(err)
	}
	if a := microsoft(); a["ready"] != true {
		t.Fatalf("live relay: %v", a)
	}
	e.do("PUT", "/api/v0/node/provider-scopes", map[string]any{"providers": map[string]any{"microsoft": []string{"Calendars.ReadWrite", "Mail.Send"}}}, n1.h()).want(204)
	au, err := url.Parse(e.do("POST", path+"/microsoft/sign-in", nil, bearer("tok-7")).want(200).json()["authorize_url"].(string))
	if err != nil {
		t.Fatal(err)
	}
	q := au.Query()
	if au.Host != "login.microsoftonline.com" || !strings.HasPrefix(au.Path, "/common/") || q.Get("client_id") != "bc90f307-cd29-45f0-b5ac-a7a3dca5c68a" ||
		q.Get("redirect_uri") != srv.URL+"/oauth/bounce" || q.Get("code_challenge_method") != "S256" || q.Has("client_secret") ||
		q.Get("scope") != "openid profile email offline_access User.Read Calendars.ReadWrite Mail.Send" || q.Get("prompt") != "select_account" {
		t.Fatalf("authorize url = %s", au)
	}
	relay.mu.Lock()
	relay.challenge = q.Get("code_challenge")
	relay.registerFail = true // item 209: no household JWT, so the exchange can't happen
	relay.mu.Unlock()
	rec := httptest.NewRecorder()
	e.m.handleAccountCallback(rec, httptest.NewRequest("GET", accountCallbackPath+"?code=code-1&state="+url.QueryEscape(q.Get("state")), nil))
	if !strings.Contains(rec.Body.String(), "The Microsoft sign-in didn&#39;t finish. Try again from Accounts.") {
		t.Fatalf("no JWT: callback = %d %s", rec.Code, rec.Body)
	}
	relay.mu.Lock()
	relay.registerFail = false
	relay.mu.Unlock()
	au, _ = url.Parse(e.do("POST", path+"/microsoft/sign-in", nil, bearer("tok-7")).want(200).json()["authorize_url"].(string))
	q = au.Query()
	relay.mu.Lock()
	relay.challenge = q.Get("code_challenge")
	relay.mu.Unlock()
	rec = httptest.NewRecorder()
	e.m.handleAccountCallback(rec, httptest.NewRequest("GET", accountCallbackPath+"?code=code-1&state="+url.QueryEscape(q.Get("state")), nil))
	loc, _ := url.Parse(rec.Header().Get("Location"))
	if rec.Code != http.StatusFound || loc.Query().Get("confirm") == "" {
		t.Fatalf("callback = %d %s, location %s", rec.Code, rec.Body, loc)
	}
	e.do("POST", path+"/pending/"+loc.Query().Get("confirm")+"/confirm", nil, bearer("tok-7")).want(204)
	if a := microsoft(); a["signed_in"] != true || a["email"] != "jordan@example.com" {
		t.Fatalf("signed in = %v", a)
	}
	// The relay drops the JWT and can't issue another: the refresh fails as an expired sign-in.
	relay.mu.Lock()
	relay.valid, relay.registerFail = "rotated", true
	relay.mu.Unlock()
	if _, _, err := e.m.accountToken(ctx, "hh-1", 7, "microsoft"); !errors.Is(err, errSignInExpired) {
		t.Fatalf("refresh without a JWT: %v", err)
	}
	relay.mu.Lock()
	relay.registerFail = false
	relay.mu.Unlock()
	if b := string(e.do("GET", "/api/v0/node/provider-token/microsoft?user_id=7", nil, n1.h()).want(200).body); !strings.Contains(b, `"access_token":"at-2"`) {
		t.Fatalf("hand-off = %s", b)
	}
	relay.mu.Lock()
	reqs := relay.requests
	relay.mu.Unlock()
	if len(reqs) != 2 || strings.Join(relay.auth, ",") != "Bearer jwt-hh-1-1|hh-1,Bearer jwt-hh-1-1|hh-1,Bearer jwt-hh-1-1|hh-1,Bearer jwt-hh-1-2|hh-1" ||
		reqs[0].Get("provider") != "microsoft" || reqs[0].Has("client_secret") ||
		reqs[1].Get("provider") != "microsoft" || reqs[1].Get("grant_type") != "refresh_token" || reqs[1].Has("client_secret") {
		t.Fatalf("relay requests = %v", reqs)
	}

	// A home's own app wins: jarvisd's own callback, no relay.
	for k, v := range map[string]string{"accounts.microsoft.client_id": "own-id", "accounts.microsoft.client_secret": "own-secret"} {
		if err := e.m.Settings().Set(ctx, k, v, settings.Scope{HouseholdID: "hh-1"}); err != nil {
			t.Fatal(err)
		}
	}
	au, _ = url.Parse(e.do("POST", path+"/microsoft/sign-in", nil, bearer("tok-7")).want(200).json()["authorize_url"].(string))
	if q := au.Query(); q.Get("client_id") != "own-id" || q.Get("redirect_uri") != e.srv.URL+accountCallbackPath {
		t.Fatalf("own app authorize url = %s", au)
	}
}

// Item 202: a refused consent (a work tenant that blocks unverified apps) shows the provider's own
// words, on the page and to the app.
func TestAccountSignInRefusedShowsProviderError(t *testing.T) {
	e := newEnv(t, envOpts{noMQTT: true})
	e.auth.addUser(7, "hh-1", "member")
	relay, srv := newFakeTokenRelay(t, true)
	e.m.RelayJWT = relay.jwts()
	if err := e.m.Settings().Set(context.Background(), settingOAuthRelayURL, srv.URL, settings.Scope{}); err != nil {
		t.Fatal(err)
	}
	const desc = "AADSTS90094: An administrator of Contoso has set a policy that prevents you from granting <Jarvis>."
	for _, app := range []bool{false, true} {
		au, _ := url.Parse(e.do("POST", "/api/v0/mobile/household/hh-1/accounts/microsoft/sign-in", map[string]any{"app": app}, bearer("tok-7")).want(200).json()["authorize_url"].(string))
		rec := httptest.NewRecorder()
		e.m.handleAccountCallback(rec, httptest.NewRequest("GET", accountCallbackPath+"?"+url.Values{"error": {"access_denied"},
			"error_description": {desc}, "state": {au.Query().Get("state")}}.Encode(), nil))
		if app {
			loc, _ := url.Parse(rec.Header().Get("Location"))
			if rec.Code != http.StatusFound || loc.Query().Get("provider") != "microsoft" || loc.Query().Get("error") != desc {
				t.Fatalf("app: %d %s", rec.Code, loc)
			}
			continue
		}
		if b := rec.Body.String(); !strings.Contains(b, "AADSTS90094: An administrator of Contoso has set a policy that prevents you from granting &lt;Jarvis&gt;.") ||
			!strings.Contains(b, "work or school") {
			t.Fatalf("page = %s", b)
		}
	}
}

// Item 232: Connect Gmail is the built-in Google sign-in with {"package": "email"}: it adds the
// Gmail scopes Email asks, never another package's; a plain sign-in still asks none, and a member
// whose Email asks no Gmail scope gets a 409. The exchange still goes to the relay with no secret.
func TestAccountSignInConnectGmail(t *testing.T) {
	e := newEnv(t, envOpts{noMQTT: true})
	e.auth.addUser(7, "hh-1", "member")
	n1 := e.createNode("node-1", "hh-1")
	path := "/api/v0/mobile/household/hh-1/accounts"
	google := func() map[string]any {
		return e.do("GET", path, nil, bearer("tok-7")).want(200).json()["accounts"].([]any)[0].(map[string]any)
	}
	relay, srv := newFakeTokenRelay(t, true)
	e.m.RelayJWT = relay.jwts()
	if err := e.m.Settings().Set(context.Background(), settingOAuthRelayURL, srv.URL, settings.Scope{}); err != nil {
		t.Fatal(err)
	}
	const cal, gread, gsend, gmod = "https://www.googleapis.com/auth/calendar.readonly", "https://www.googleapis.com/auth/gmail.readonly",
		"https://www.googleapis.com/auth/gmail.send", "https://www.googleapis.com/auth/gmail.modify"
	report := func(pkgs map[string]any) {
		e.do("PUT", "/api/v0/node/provider-scopes", map[string]any{"packages": pkgs}, n1.h()).want(204)
	}
	scopeOf := func(body any) string {
		au, err := url.Parse(e.do("POST", path+"/google/sign-in", body, bearer("tok-7")).want(200).json()["authorize_url"].(string))
		if err != nil {
			t.Fatal(err)
		}
		return au.Query().Get("scope")
	}

	// Email without Gmail: nothing to connect.
	report(map[string]any{"email": map[string]any{"google": []string{cal}}})
	if a := google(); a["gmail_connectable"] != false || a["gmail_connected"] != false {
		t.Fatalf("no gmail asked: %v", a)
	}
	if c := e.do("POST", path+"/google/sign-in", map[string]any{"package": "email"}, bearer("tok-7")).want(409).json()["code"]; c != "gmail_not_requested" {
		t.Fatalf("code = %v", c)
	}
	e.do("POST", path+"/google/sign-in", map[string]any{"package": "drive"}, bearer("tok-7")).want(400)
	e.do("POST", path+"/microsoft/sign-in", map[string]any{"package": "email"}, bearer("tok-7")).want(400)

	report(map[string]any{"email": map[string]any{"google": []string{gread, gsend}}, "other": map[string]any{"google": []string{cal, gmod}},
		"calendar": map[string]any{"google": []string{cal}}})
	if a := google(); a["gmail_connectable"] != true || a["gmail_connected"] != false {
		t.Fatalf("gmail asked: %v", a)
	}
	usedFor := func() string { return fmt.Sprint(google()["used_for"]) } // item 254
	if u := usedFor(); u != "[Calendar]" {
		t.Fatalf("used_for before sign-in = %s", u) // the built-in sign-in asks no Gmail: not Email, not Other
	}
	if sc := scopeOf(nil); sc != "openid email "+cal {
		t.Fatalf("plain sign-in scope = %s", sc) // a Calendar sign-in never asks Gmail
	}
	au, _ := url.Parse(e.do("POST", path+"/google/sign-in", map[string]any{"package": "email"}, bearer("tok-7")).want(200).json()["authorize_url"].(string))
	q := au.Query()
	if q.Get("scope") != "openid email "+cal+" "+gread+" "+gsend || q.Get("include_granted_scopes") != "true" ||
		q.Get("client_id") != builtinGoogleClientID || q.Get("redirect_uri") != srv.URL+"/oauth/bounce" || q.Get("code_challenge_method") != "S256" {
		t.Fatalf("connect gmail url = %s", au) // no gmail.modify: that's another package's
	}

	relay.mu.Lock()
	relay.challenge = q.Get("code_challenge")
	relay.mu.Unlock()
	rec := httptest.NewRecorder()
	e.m.handleAccountCallback(rec, httptest.NewRequest("GET", accountCallbackPath+"?code=code-1&state="+url.QueryEscape(q.Get("state")), nil))
	loc, _ := url.Parse(rec.Header().Get("Location"))
	e.do("POST", path+"/pending/"+loc.Query().Get("confirm")+"/confirm", nil, bearer("tok-7")).want(204)
	relay.mu.Lock()
	ex := relay.requests[0]
	relay.mu.Unlock()
	if ex.Get("provider") != "google" || ex.Get("client_id") != builtinGoogleClientID || ex.Has("client_secret") {
		t.Fatalf("exchange = %v", ex)
	}
	// The fake relay grants calendar only: signed in, Gmail not yet, and no nag.
	if a := google(); a["signed_in"] != true || a["gmail_connected"] != false || a["needs_more"] != false {
		t.Fatalf("after calendar grant: %v", a)
	}
	if u := usedFor(); u != "[Calendar]" {
		t.Fatalf("used_for after calendar grant = %s", u)
	}
	if _, err := e.m.deps.DB.Write.Exec(`UPDATE cc_account_signins SET scopes = ? WHERE user_id = 7`, "openid email "+cal+" "+gread+" "+gsend); err != nil {
		t.Fatal(err)
	}
	if a := google(); a["gmail_connected"] != true {
		t.Fatalf("after gmail grant: %v", a)
	}
	if u := usedFor(); u != "[Calendar Email]" {
		t.Fatalf("used_for after gmail grant = %s", u) // Other still lacks gmail.modify
	}
}
