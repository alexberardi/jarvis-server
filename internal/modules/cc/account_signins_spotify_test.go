package cc

import (
	"context"
	"crypto/sha256"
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

// fakeSpotify is Spotify's sign-in as jarvisd sees it: a public client (PKCE, no secret), no id
// token, and a profile endpoint naming who signed in. Each code grants a token named after it.
type fakeSpotify struct {
	mu         sync.Mutex
	challenges map[string]string // code -> the challenge the test saw on the authorize URL
	redirects  []string          // redirect_uri of each code exchange
}

func newFakeSpotify(t *testing.T) *fakeSpotify {
	t.Helper()
	f := &fakeSpotify{challenges: map[string]string{}}
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("POST /api/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Form.Get("client_id") != "spot-id" || r.Form.Has("client_secret") {
			writeJSON(w, 401, map[string]any{"error": "invalid_client"})
			return
		}
		code := r.Form.Get("code")
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if ch, ok := f.challenges[code]; !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != ch {
			writeJSON(w, 400, map[string]any{"error": "invalid_grant"})
			return
		}
		f.redirects = append(f.redirects, r.Form.Get("redirect_uri"))
		writeJSON(w, 200, map[string]any{"access_token": "at-" + code, "token_type": "Bearer", "refresh_token": "rt-" + code,
			"expires_in": 3600, "scope": "user-modify-playback-state"})
	})
	mux.HandleFunc("GET /v1/me", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"display_name": "Jordan (" + strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ") + ")"})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	old := signInProviders["spotify"]
	p := old
	p.Endpoint.AuthURL, p.Endpoint.TokenURL, p.ProfileURL = srv.URL+"/authorize", srv.URL+"/api/token", srv.URL+"/v1/me"
	signInProviders["spotify"] = p
	t.Cleanup(func() { signInProviders["spotify"] = old })
	return f
}

// signIn runs a member's Spotify sign-in to the end, confirmed in their own session (#114); the
// callback gets back the state as sent.
func (f *fakeSpotify) signIn(e *env, tok, code string) *url.URL {
	e.t.Helper()
	au, err := url.Parse(e.do("POST", "/api/v0/mobile/household/hh-1/accounts/spotify/sign-in", nil, bearer(tok)).want(200).json()["authorize_url"].(string))
	if err != nil {
		e.t.Fatal(err)
	}
	f.finish(e, tok, code, au, au.Query().Get("state"))
	return au
}

// finish plays the provider (or the relay) sending the browser back with code and state, then
// tok's member confirming the link.
func (f *fakeSpotify) finish(e *env, tok, code string, au *url.URL, state string) {
	e.t.Helper()
	f.mu.Lock()
	f.challenges[code] = au.Query().Get("code_challenge")
	f.mu.Unlock()
	rec := httptest.NewRecorder()
	e.m.handleAccountCallback(rec, httptest.NewRequest("GET", accountCallbackPath+"?code="+code+"&state="+url.QueryEscape(state), nil))
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || rec.Code != http.StatusFound || loc.Query().Get("confirm") == "" {
		e.t.Fatalf("callback = %d %s, location %s", rec.Code, rec.Body, loc)
	}
	pending := "/api/v0/mobile/household/hh-1/accounts/pending/" + loc.Query().Get("confirm")
	if p := e.do("GET", pending, nil, bearer(tok)).want(200).json(); p["label"] != "Spotify" || p["email"] != "Jordan (at-"+code+")" {
		e.t.Fatalf("pending = %v", p) // no id token: named by the profile
	}
	e.do("POST", pending+"/confirm", nil, bearer(tok)).want(204)
}

func TestAccountSignInSpotify(t *testing.T) {
	e := newEnv(t, envOpts{noMQTT: true})
	e.auth.addUser(7, "hh-1", "admin")
	e.auth.addUser(8, "hh-1", "member")
	e.auth.addUser(9, "hh-1", "child")
	f := newFakeSpotify(t)
	ctx := context.Background()
	path := "/api/v0/mobile/household/hh-1/accounts"

	// No Jarvis-owned app and no secret: only a client ID under Advanced.
	for _, d := range accountDefinitions() {
		if d.Key == "accounts.spotify.client_secret" {
			t.Fatal("spotify has a client secret setting")
		}
	}
	e.do("POST", path+"/spotify/sign-in", nil, bearer("tok-8")).
		detail(409, "Spotify sign-in isn't set up yet. An admin can enter your own Spotify app's client ID under Accounts, Advanced.")
	if err := e.m.Settings().Set(ctx, "accounts.spotify.client_id", "spot-id", settings.Scope{}); err != nil {
		t.Fatal(err)
	}

	// Without the relay: jarvisd's own callback, the state as it is.
	au := f.signIn(e, "tok-7", "c7")
	if q := au.Query(); q.Get("redirect_uri") != e.srv.URL+accountCallbackPath || q.Get("code_challenge_method") != "S256" {
		t.Fatalf("authorize url = %s", au)
	}

	// With the relay: Spotify redirects to the relay, which reads the install's callback off the state.
	if err := e.m.Settings().Set(ctx, settingOAuthRelayURL, "https://relay.example/", settings.Scope{}); err != nil {
		t.Fatal(err)
	}
	au = f.signIn(e, "tok-8", "c8")
	q := au.Query()
	raw, _ := base64.RawURLEncoding.DecodeString(q.Get("state"))
	var st struct{ T, R string }
	if json.Unmarshal(raw, &st) != nil || st.T == "" || st.R != e.srv.URL+accountCallbackPath || q.Get("redirect_uri") != "https://relay.example/oauth/bounce" {
		t.Fatalf("authorize url = %s, state = %s", au, raw)
	}
	f.mu.Lock()
	if got := strings.Join(f.redirects, ","); got != e.srv.URL+accountCallbackPath+",https://relay.example/oauth/bounce" {
		t.Fatalf("exchange redirect_uris = %s", got) // the same one the sign-in asked with
	}
	f.mu.Unlock()
	// A relay that hands back only the csrf key works too.
	au, _ = url.Parse(e.do("POST", path+"/spotify/sign-in", nil, bearer("tok-8")).want(200).json()["authorize_url"].(string))
	raw, _ = base64.RawURLEncoding.DecodeString(au.Query().Get("state"))
	_ = json.Unmarshal(raw, &st)
	f.finish(e, "tok-8", "c8b", au, st.T)

	list := e.do("GET", path, nil, bearer("tok-7")).want(200).json()["accounts"].([]any)
	acct := list[2].(map[string]any)
	if acct["provider"] != "spotify" || acct["signed_in"] != true || acct["email"] != "Jordan (at-c7)" || acct["public"] != true ||
		acct["home_account"] != true || acct["home"] != false || acct["home_set"] != false || acct["callback_url"] != "https://relay.example/oauth/bounce" {
		t.Fatalf("my spotify = %v", acct)
	}

	// The home's account: none yet, so a member who hasn't signed in gets nothing.
	n1 := e.createNode("node-1", "hh-1") // shared: an admin set it up
	personal := e.createNode("node-8", "hh-1")
	desk := e.createNode("desk-1", "hh-1")
	if _, err := e.d.Write.Exec(`UPDATE cc_nodes SET shared = 0, owner_user_id = 9 WHERE node_id = 'node-8'`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.d.Write.Exec(`UPDATE cc_nodes SET node_kind = 'desktop', owner_user_id = 9 WHERE node_id = 'desk-1'`); err != nil {
		t.Fatal(err)
	}
	tok := "/api/v0/node/provider-token/spotify?user_id="
	if b := e.do("GET", tok+"8", nil, n1.h()).want(200).json(); b["access_token"] != "at-c8b" || b["account"] != "own" {
		t.Fatalf("own = %v", b)
	}
	e.do("GET", tok+"9", nil, n1.h()).want(404)

	// Only an admin, signed in, marks their own sign-in as the home's.
	e.do("PUT", path+"/spotify/home", nil, bearer("tok-8")).want(403)
	e.do("PUT", path+"/google/home", nil, bearer("tok-7")).want(404)
	e.do("PUT", path+"/spotify/home", nil, bearer("tok-7")).want(204)
	if acct := e.do("GET", path, nil, bearer("tok-8")).want(200).json()["accounts"].([]any)[2].(map[string]any); acct["home"] != false || acct["home_set"] != true {
		t.Fatalf("member's spotify = %v", acct)
	}
	if acct := e.do("GET", path, nil, bearer("tok-7")).want(200).json()["accounts"].([]any)[2].(map[string]any); acct["home"] != true {
		t.Fatalf("admin's spotify = %v", acct)
	}

	// A shared node plays as the home's account for the child; a personal node or a computer never.
	if b := e.do("GET", tok+"9", nil, n1.h()).want(200).json(); b["access_token"] != "at-c7" || b["account"] != "home" {
		t.Fatalf("fallback = %v", b)
	}
	if b := e.do("GET", tok+"8", nil, n1.h()).want(200).json(); b["access_token"] != "at-c8b" || b["account"] != "own" {
		t.Fatalf("own after home = %v", b)
	}
	e.do("GET", tok+"9", nil, personal.h()).want(404)
	e.do("GET", tok+"9", nil, desk.h()).want(404)
	e.do("GET", "/api/v0/node/provider-token/google?user_id=9", nil, n1.h()).want(404) // only a HomeAccount provider

	// Cleared by DELETE, and by its member signing out or leaving.
	e.do("DELETE", path+"/spotify/home", nil, bearer("tok-7")).want(204)
	e.do("GET", tok+"9", nil, n1.h()).want(404)
	e.do("PUT", path+"/spotify/home", nil, bearer("tok-7")).want(204)
	e.do("DELETE", path+"/spotify", nil, bearer("tok-7")).want(204)
	e.do("GET", tok+"9", nil, n1.h()).want(404)
	e.do("PUT", path+"/spotify/home", nil, bearer("tok-7")).detail(409, "Sign in with Spotify first")
	f.signIn(e, "tok-7", "c7b")
	if acct := e.do("GET", path, nil, bearer("tok-7")).want(200).json()["accounts"].([]any)[2].(map[string]any); acct["home"] != false {
		t.Fatalf("signing in again made it the home's: %v", acct)
	}
}

// The home's account goes with its member leaving the household. No fake provider here: the
// purge's revoke runs after the test, and Spotify has nothing to revoke.
func TestAccountHomePurge(t *testing.T) {
	e := newEnv(t, envOpts{noMQTT: true})
	e.auth.addUser(7, "hh-1", "admin")
	e.auth.addUser(9, "hh-1", "child")
	n1 := e.createNode("node-1", "hh-1")
	ctx := context.Background()
	if err := e.m.saveAccountSignIn(ctx, "hh-1", 7, "spotify", "Sam", "", accountTokens{ClientID: "spot-id",
		Token: &oauth2.Token{AccessToken: "at-7", RefreshToken: "rt-7", Expiry: time.Now().Add(time.Hour)}}); err != nil {
		t.Fatal(err)
	}
	e.do("PUT", "/api/v0/mobile/household/hh-1/accounts/spotify/home", nil, bearer("tok-7")).want(204)
	tok := "/api/v0/node/provider-token/spotify?user_id=9"
	if b := e.do("GET", tok, nil, n1.h()).want(200).json(); b["access_token"] != "at-7" || b["account"] != "home" {
		t.Fatalf("fallback = %v", b)
	}
	tx, err := e.d.Write.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := e.m.PurgeUserHousehold(ctx, tx, 7, "hh-1"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var home int
	if err := e.d.Read.QueryRow(`SELECT COUNT(*) FROM cc_account_signins WHERE home = 1`).Scan(&home); err != nil || home != 0 {
		t.Fatal("the home account outlived its member:", home, err)
	}
	e.do("GET", tok, nil, n1.h()).want(404)
}
