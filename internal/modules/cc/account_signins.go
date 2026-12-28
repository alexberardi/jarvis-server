package cc

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// Shared sign-in with Google and Microsoft (docs/SIMPLE-SETUP.md S6 and N1, decision
// docs/decisions/2026-12-24-shared-sign-in.md). Each member signs in once per provider per
// household; packages that declare only provider="google" and their scopes get a fresh access
// token from jarvisd when they run (the SDK's get_access_token, through the node). The sign-in
// asks for every scope the household's packages want, as their nodes report it. It follows the
// connector sign-in (connector_oauth.go): state in memory, PKCE, jarvisd's own callback, tokens
// encrypted with cc's token cipher and refreshed one at a time.

const accountCallbackPath = "/api/v0/accounts/oauth/callback"

// maxPendingSignIns caps a member's unfinished sign-ins, each held in memory until it expires.
const maxPendingSignIns = 5

// accountConfirmTTL is how long an exchanged sign-in waits for its member to confirm the link.
const accountConfirmTTL = 5 * time.Minute

// signInProvider is a built-in sign-in provider.
type signInProvider struct {
	Label     string
	Endpoint  oauth2.Endpoint
	RevokeURL string   // told of a sign-out, best effort; "" when the provider has none
	Scopes    []string // always asked: who signed in, and a refresh token
	Params    []oauth2.AuthCodeOption
	// Jarvis Automation's own app, used unless the household enters its own (Advanced).
	// shortcut: empty until the user registers and verifies the apps; fill them in then.
	ClientID, ClientSecret string
	// Public: PKCE alone, no client secret (Spotify: each home registers its own app, N11).
	Public bool
	// Relay: with oauth.relay_url set, the provider redirects to the relay, which bounces the
	// browser to this install's callback (Spotify takes only HTTPS or loopback redirect URIs). A
	// provider that isn't Public relays only its built-in client, which also exchanges and refreshes
	// through the relay (relayExchange): the relay holds that client's secret, no home does.
	Relay bool
	// ProfileURL names who signed in when the token has no id token: its "email", else "display_name".
	ProfileURL string
	// HomeAccount: a member who hasn't signed in gets the household's home sign-in on a shared node.
	HomeAccount bool
}

// Jarvis Automation's own Google and Microsoft app IDs. Both are public; their secrets are the relay's
// (items 201, 202). A test build can link fake ones with -X ...cc.builtinGoogleClientID=<fake> (item 197).
var (
	builtinGoogleClientID    = "683175564329-fk73ukp0g9jl8h7aiecgr8gjr62u2q4c.apps.googleusercontent.com"
	builtinMicrosoftClientID = "bc90f307-cd29-45f0-b5ac-a7a3dca5c68a" // Entra, multi-tenant and personal accounts
)

// relayProbeTTL is how long relayExchangeLive trusts its last look at the relay.
const relayProbeTTL = 5 * time.Minute

// signInProviders are the built-in providers, by the name packages declare.
var signInProviders = map[string]signInProvider{
	"google": {Label: "Google", ClientID: builtinGoogleClientID,
		Endpoint: oauth2.Endpoint{AuthURL: "https://accounts.google.com/o/oauth2/v2/auth", TokenURL: "https://oauth2.googleapis.com/token",
			AuthStyle: oauth2.AuthStyleInParams}, // one style: no retry that resends a refresh token
		RevokeURL: "https://oauth2.googleapis.com/revoke",
		Scopes:    []string{"openid", "email"},
		Params: []oauth2.AuthCodeOption{oauth2.AccessTypeOffline, oauth2.ApprovalForce,
			oauth2.SetAuthURLParam("include_granted_scopes", "true")},
		Relay: true},
	"microsoft": {Label: "Microsoft", ClientID: builtinMicrosoftClientID,
		Endpoint: oauth2.Endpoint{AuthURL: "https://login.microsoftonline.com/common/oauth2/v2.0/authorize",
			TokenURL:  "https://login.microsoftonline.com/common/oauth2/v2.0/token",
			AuthStyle: oauth2.AuthStyleInParams}, // one style: no retry that resends a refresh token,
		Scopes: []string{"openid", "profile", "email", "offline_access", "User.Read"},
		Params: []oauth2.AuthCodeOption{oauth2.SetAuthURLParam("prompt", "select_account")},
		Relay:  true},
	// No Jarvis-owned app: Spotify's policy has each home register its own (decision 2026-12-24-shared-sign-in).
	"spotify": {Label: "Spotify",
		Endpoint: oauth2.Endpoint{AuthURL: "https://accounts.spotify.com/authorize", TokenURL: "https://accounts.spotify.com/api/token",
			AuthStyle: oauth2.AuthStyleInParams},
		ProfileURL: "https://api.spotify.com/v1/me",
		Public:     true, Relay: true, HomeAccount: true},
}

// signInOrder is the order the accounts list shows them in.
var signInOrder = []string{"google", "microsoft", "spotify"}

func accountClientIDKey(p string) string     { return "accounts." + p + ".client_id" }
func accountClientSecretKey(p string) string { return "accounts." + p + ".client_secret" }

func accountDefinitions() []settings.Definition {
	var out []settings.Definition
	for _, p := range signInOrder {
		prov := signInProviders[p]
		l := prov.Label
		empty := "Empty: Jarvis Automation's app."
		if prov.ClientID == "" && prov.Public {
			empty = "Empty: nobody can sign in with " + l + " yet."
		}
		out = append(out, settings.Definition{Key: accountClientIDKey(p), Category: "accounts", Screen: settings.ScreenAccounts, Type: settings.String, Default: "",
			Description: "Your own " + l + " app's client ID, for signing in with " + l + ". " + empty})
		if !prov.Public {
			out = append(out, settings.Definition{Key: accountClientSecretKey(p), Category: "accounts", Screen: settings.ScreenAccounts, Type: settings.String, Default: "", IsSecret: true,
				Description: "Your own " + l + " app's client secret. Write-only. Used only with your own client ID."})
		}
	}
	return out
}

// accountClient is the app a household signs in with: its own when it entered one, else
// Jarvis Automation's. An empty ID: neither is set up.
func (m *Module) accountClient(ctx context.Context, hh, p string) (id, secret string) {
	sc := settings.Scope{HouseholdID: hh}
	if id := strings.TrimSpace(m.settings.String(ctx, accountClientIDKey(p), sc)); id != "" {
		if signInProviders[p].Public {
			return id, ""
		}
		return id, strings.TrimSpace(m.settings.String(ctx, accountClientSecretKey(p), sc))
	}
	prov := signInProviders[p]
	if relayExchange(p, prov.ClientID) && !m.relayExchangeLive(ctx, p) {
		return "", "" // the built-in client works only through the relay's exchange: coming soon until it does
	}
	return prov.ClientID, prov.ClientSecret
}

// relayExchange: client id of p is a built-in client whose code exchange and refresh go through
// the relay (POST <relay>/oauth/token?provider=p), which holds its secret.
func relayExchange(p, id string) bool {
	prov := signInProviders[p]
	return prov.Relay && !prov.Public && id != "" && id == prov.ClientID
}

// oauthRelay is oauth.relay_url without a trailing slash, or "".
func (m *Module) oauthRelay(ctx context.Context) string {
	return strings.TrimRight(strings.TrimSpace(m.settings.String(ctx, settingOAuthRelayURL, settings.Scope{})), "/")
}

type relayProbe struct {
	live  bool
	until time.Time
}

// relayExchangeLive: the relay at oauth.relay_url has /oauth/token for p (a GET answers anything but a
// 404 or a 5xx), looked at once per relayProbeTTL. Until it does, p's built-in app stays coming soon.
func (m *Module) relayExchangeLive(ctx context.Context, p string) bool {
	relay := m.oauthRelay(ctx)
	if relay == "" {
		return false
	}
	probe := relay + "/oauth/token?provider=" + url.QueryEscape(p)
	if v, ok := m.relayProbe.Load(probe); ok && m.now().Before(v.(relayProbe).until) {
		return v.(relayProbe).live
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	live := false
	if req, err := http.NewRequestWithContext(ctx, http.MethodGet, probe, nil); err == nil {
		if res, err := m.connectorClient().HTTP.Do(req); err == nil {
			res.Body.Close()
			live = res.StatusCode != http.StatusNotFound && res.StatusCode < 500
		}
	}
	m.relayProbe.Store(probe, relayProbe{live: live, until: m.now().Add(relayProbeTTL)})
	return live
}

// isGmailScope: Google verifies Gmail scopes only after a paid CASA assessment, so the built-in
// client asks them only when a member presses Connect Gmail, and only those the Email package
// asks (gmailPackage, item 232): a Calendar-only member never sees a Gmail consent.
// gmailPackage is the one package whose Gmail scopes the built-in client may ask.
const gmailPackage = "email"

// gmailScopes is the Gmail scopes the Email package asks, among ps.
func gmailScopes(ps []packageScope) []string {
	var out []string
	for _, s := range ps {
		if s.Package == gmailPackage && isGmailScope(s.Scope) && !slices.Contains(out, s.Scope) {
			out = append(out, s.Scope)
		}
	}
	return out
}

func isGmailScope(s string) bool {
	return s == "https://mail.google.com/" || strings.HasPrefix(s, "https://www.googleapis.com/auth/gmail.")
}

// accountTokens is what secret_enc holds: the app the member signed in with and its tokens.
type accountTokens struct {
	ClientID     string        `json:"client_id"`
	ClientSecret string        `json:"client_secret,omitempty"`
	Token        *oauth2.Token `json:"token"`
}

// config is t's OAuth config; relay (oauthRelay) takes the token endpoint of a relayExchange client.
func (t accountTokens) config(p, relay string) *oauth2.Config {
	e := signInProviders[p].Endpoint
	if relay != "" && relayExchange(p, t.ClientID) { // provider in the query: a refresh can't add body fields
		e.TokenURL = relay + "/oauth/token?provider=" + url.QueryEscape(p)
		e.AuthStyle = oauth2.AuthStyleInParams // never a Basic header: the relay's Authorization is the household JWT
	}
	return &oauth2.Config{ClientID: t.ClientID, ClientSecret: t.ClientSecret, Endpoint: e}
}

// accountTokenContext carries the HTTP client for t's token calls: for a relayExchange client, one that
// sends the household's relay JWT (and refreshes it once on a 401).
func (m *Module) accountTokenContext(ctx context.Context, p, hh string, t accountTokens) context.Context {
	c := m.connectorClient()
	if relay := m.oauthRelay(ctx); relay != "" && relayExchange(p, t.ClientID) && m.RelayJWT != nil {
		next := c.HTTP.Transport
		c.HTTP.Transport = relayJWTTransport{next: next, hh: hh,
			jwt: func(ctx context.Context, refresh bool) (string, error) { return m.RelayJWT(ctx, relay, hh, refresh) }}
	}
	return c.TokenContext(ctx)
}

// relayJWTTransport adds the household's relay JWT to each request, like push's /v1/send.
type relayJWTTransport struct {
	next http.RoundTripper
	hh   string
	jwt  func(ctx context.Context, refresh bool) (string, error)
}

func (t relayJWTTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	send := func(r *http.Request, refresh bool) (*http.Response, error) {
		j, err := t.jwt(r.Context(), refresh)
		if err != nil {
			if r.Body != nil {
				r.Body.Close()
			}
			return nil, fmt.Errorf("relay JWT: %w", err)
		}
		r = r.Clone(r.Context())
		r.Header.Set("Authorization", "Bearer "+j)
		r.Header.Set("X-Household-Id", t.hh)
		return t.next.RoundTrip(r)
	}
	res, err := send(req, false)
	if err != nil || res.StatusCode != http.StatusUnauthorized || req.GetBody == nil {
		return res, err
	}
	body, err := req.GetBody() // the cached JWT went stale: register again and retry once
	if err != nil {
		return res, nil
	}
	res.Body.Close()
	retry := req.Clone(req.Context())
	retry.Body = body
	return send(retry, true)
}

// accountSignIn is a sign-in under way, keyed by its state. Once the code is exchanged
// (tokens.Token set) it is keyed by a fresh confirm id instead, until its member confirms it from
// their own Jarvis session: the browser that finished it may not be theirs (login CSRF).
type accountSignIn struct {
	hh, provider string
	uid          int64
	tokens       accountTokens
	scopes       string
	verifier     string
	redirect     string
	app          bool
	expires      time.Time
	email        string // exchanged: who signed in, and what they granted
	granted      string
}

// accountRow is a stored sign-in.
type accountRow struct {
	email, scopes, secretEnc string
	home                     bool // the household's home sign-in for this provider
}

var (
	errNotSignedIn   = errors.New("not signed in")
	errSignInExpired = errors.New("sign-in expired")
)

func (m *Module) registerAccountRoutes(mux *http.ServeMux) {
	const path = "/api/v0/mobile/household/{household_id}/accounts"
	mux.HandleFunc("GET "+path, m.user(m.handleListAccounts))
	mux.HandleFunc("POST "+path+"/{provider}/sign-in", m.user(m.handleAccountSignIn))
	mux.HandleFunc("DELETE "+path+"/{provider}", m.user(m.handleAccountSignOut))
	for _, p := range signInOrder { // named: {provider}/home would clash with pending/{confirm} below
		if signInProviders[p].HomeAccount {
			h := m.user(func(w http.ResponseWriter, r *http.Request, u authn.User) { m.handleAccountHome(w, r, u, p) })
			mux.HandleFunc("PUT "+path+"/"+p+"/home", h)
			mux.HandleFunc("DELETE "+path+"/"+p+"/home", h)
		}
	}
	mux.HandleFunc("GET "+path+"/pending/{confirm}", m.user(m.handlePendingAccount))
	mux.HandleFunc("POST "+path+"/pending/{confirm}/confirm", m.user(m.handleConfirmAccount))
	mux.HandleFunc("DELETE "+path+"/pending/{confirm}", m.user(m.handleCancelAccount))
	mux.HandleFunc("GET "+accountCallbackPath, m.handleAccountCallback) // the state is the capability
	mux.HandleFunc("PUT /api/v0/node/provider-scopes", m.node(m.handleProviderScopes))
	mux.HandleFunc("GET /api/v0/node/provider-token/{provider}", m.node(m.handleProviderToken))
}

// providerOf is the path's provider, or a 404.
func providerOf(w http.ResponseWriter, r *http.Request) (string, bool) {
	p := r.PathValue("provider")
	if _, ok := signInProviders[p]; !ok {
		detail(w, http.StatusNotFound, "No such sign-in provider")
		return "", false
	}
	return p, true
}

// packageScope is one scope a package asks of a provider ("" package: the node didn't say).
type packageScope struct {
	Scope   string `json:"scope"`
	Package string `json:"package"`
}

// memberPackageScopes is every scope of p that uid's sign-in should hold, with the package
// asking, sorted: what packages ask on the household's shared nodes (an admin set them up) and
// on uid's own nodes. Another member's node can't widen uid's sign-in, whatever it reports
// (loop item #125); a shared node reporting itself as a computer counts only for its owner.
func (m *Module) memberPackageScopes(ctx context.Context, hh string, uid int64, p string) ([]packageScope, error) {
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT s.package, s.scopes FROM cc_provider_scopes s JOIN cc_nodes n ON n.node_id = s.node_id
		WHERE s.household_id = ? AND s.provider = ? AND (n.owner_user_id = ?
			OR (n.shared = 1 AND NOT (COALESCE(n.node_kind, '') = 'desktop' OR COALESCE(n.install_mode, '') = 'desktop-agent')))`, hh, p, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []packageScope{}
	for rows.Next() {
		var pkg, s string
		if err := rows.Scan(&pkg, &s); err != nil {
			return nil, err
		}
		for _, sc := range strings.Fields(s) {
			out = append(out, packageScope{Scope: sc, Package: pkg})
		}
	}
	slices.SortFunc(out, func(a, b packageScope) int {
		return cmp.Or(strings.Compare(a.Scope, b.Scope), strings.Compare(a.Package, b.Package))
	})
	return slices.Compact(out), rows.Err()
}

// usedFor names the add-ons a sign-in holding granted serves: each package in ps whose every
// scope is granted, as "Calendar", sorted (item 254). Web and phone show it as "Used for: …".
func usedFor(ps []packageScope, granted []string) []string {
	missing := map[string]bool{}
	for _, s := range ps {
		missing[s.Package] = missing[s.Package] || !slices.Contains(granted, s.Scope)
	}
	out := []string{}
	for pkg, miss := range missing {
		if !miss && pkg != "" { // "": an old node's report names no add-on
			out = append(out, toolDisplayName(pkg))
		}
	}
	slices.Sort(out)
	return out
}

// memberScopes is memberPackageScopes' scopes alone.
func (m *Module) memberScopes(ctx context.Context, hh string, uid int64, p string) ([]string, error) {
	ps, err := m.memberPackageScopes(ctx, hh, uid, p)
	out := make([]string, 0, len(ps))
	for _, s := range ps {
		out = append(out, s.Scope)
	}
	return slices.Compact(out), err
}

func (m *Module) accountRow(ctx context.Context, hh string, uid int64, p string) (accountRow, error) {
	var a accountRow
	err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT email, scopes, secret_enc, home FROM cc_account_signins
		WHERE household_id = ? AND user_id = ? AND provider = ?`, hh, uid, p).Scan(&a.email, &a.scopes, &a.secretEnc, &a.home)
	if errors.Is(err, sql.ErrNoRows) {
		return a, errNotSignedIn
	}
	return a, err
}

// sealAccount is t encrypted for secret_enc.
func (m *Module) sealAccount(t accountTokens) (string, error) {
	b, err := json.Marshal(t)
	if err != nil {
		return "", err
	}
	return m.smart.cipher.encrypt(string(b))
}

func (m *Module) saveAccountSignIn(ctx context.Context, hh string, uid int64, p, email, scopes string, t accountTokens) error {
	enc, err := m.sealAccount(t)
	if err != nil {
		return err
	}
	now := dbTime(m.now())
	_, err = m.deps.DB.Write.ExecContext(ctx, `INSERT INTO cc_account_signins
		(household_id, user_id, provider, email, scopes, secret_enc, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (household_id, user_id, provider) DO UPDATE SET
		email = excluded.email, scopes = excluded.scopes, secret_enc = excluded.secret_enc, updated_at = excluded.updated_at`,
		hh, uid, p, email, scopes, enc, now, now)
	return err
}

// GET …/accounts: each provider, whether it is set up, and the caller's own sign-in. Never tokens.
func (m *Module) handleListAccounts(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, ok := m.threadCaller(w, r, u)
	if !ok {
		return
	}
	ctx := r.Context()
	out := make([]map[string]any, 0, len(signInOrder))
	for _, p := range signInOrder {
		prov := signInProviders[p]
		id, _ := m.accountClient(ctx, hh, p)
		redirect, _ := m.accountRedirect(ctx, r, p, "")
		a := map[string]any{"provider": p, "label": prov.Label, "ready": id != "", "signed_in": false,
			"email": "", "scopes": []string{}, "needs_more": false, "callback_url": redirect, // what an own app registers
			"public": prov.Public, "home_account": prov.HomeAccount, "home": false, "home_set": false}
		if prov.HomeAccount {
			set, err := m.hasHomeAccount(ctx, hh, p)
			if err != nil {
				m.internalError(w, err)
				return
			}
			a["home_set"] = set
		}
		ps, err := m.memberPackageScopes(ctx, hh, u.ID, p)
		if err != nil {
			m.internalError(w, err)
			return
		}
		a["package_scopes"] = ps // which add-on wants which permission
		gmail := gmailScopes(ps)
		a["gmail_connectable"], a["gmail_connected"] = p == "google" && len(gmail) > 0, false // Connect Gmail (item 232)
		// Before a sign-in: what it would ask (no Gmail on the built-in client, item 232).
		asked := []string{}
		for _, s := range ps {
			if !(relayExchange(p, id) && isGmailScope(s.Scope)) {
				asked = append(asked, s.Scope)
			}
		}
		a["used_for"] = usedFor(ps, asked)
		row, err := m.accountRow(ctx, hh, u.ID, p)
		switch {
		case errors.Is(err, errNotSignedIn):
		case err != nil:
			m.internalError(w, err)
			return
		default:
			granted := strings.Fields(row.scopes)
			a["signed_in"], a["email"], a["scopes"], a["home"] = true, row.email, granted, row.home
			a["used_for"] = usedFor(ps, granted)
			a["needs_more"] = slices.ContainsFunc(ps, func(s packageScope) bool { // Gmail is asked only on Connect Gmail: no nag
				return !slices.Contains(granted, s.Scope) && !(relayExchange(p, id) && isGmailScope(s.Scope))
			})
			a["gmail_connected"] = a["gmail_connectable"] == true && !slices.ContainsFunc(gmail, func(s string) bool { return !slices.Contains(granted, s) })
		}
		out = append(out, a)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"accounts": out})
}

// POST …/accounts/{provider}/sign-in {"app"?, "package"?}: returns {"authorize_url"} for the member
// to open, asking for every scope the member's packages want (memberScopes) but Gmail's on the
// built-in client; {"package": "email"} (Connect Gmail) adds the Gmail scopes Email asks.
func (m *Module) handleAccountSignIn(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, ok := m.threadCaller(w, r, u)
	if !ok {
		return
	}
	p, ok := providerOf(w, r)
	if !ok {
		return
	}
	var body struct {
		App     bool   `json:"app"`
		Package string `json:"package"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&body); err != nil {
			detail(w, http.StatusBadRequest, "invalid body")
			return
		}
	}
	if body.Package != "" && (body.Package != gmailPackage || p != "google") {
		detail(w, http.StatusBadRequest, "package: only email, for google")
		return
	}
	ctx := r.Context()
	prov := signInProviders[p]
	id, secret := m.accountClient(ctx, hh, p)
	if id == "" {
		where := "Accounts > Advanced" // Google and Microsoft: the home's own app is the Advanced option (item 197)
		if prov.Public {
			where = "Accounts"
		}
		detailCode(w, http.StatusConflict, prov.Label+" sign-in isn't set up yet. An admin can set it up under "+where+".",
			"account_provider_not_set_up")
		return
	}
	want, err := m.memberScopes(ctx, hh, u.ID, p)
	if err != nil {
		m.internalError(w, err)
		return
	}
	var extra []string // Connect Gmail: Email's Gmail scopes, never another package's
	if body.Package != "" {
		ps, err := m.memberPackageScopes(ctx, hh, u.ID, p)
		if err != nil {
			m.internalError(w, err)
			return
		}
		if extra = gmailScopes(ps); len(extra) == 0 {
			detailCode(w, http.StatusConflict, "The Email add-on doesn't use Gmail on your devices yet. Update it in Add-ons, then try again.",
				"gmail_not_requested")
			return
		}
	}
	scopes := slices.Concat(prov.Scopes, slices.DeleteFunc(want, func(s string) bool {
		return slices.Contains(prov.Scopes, s) || slices.Contains(extra, s) || (relayExchange(p, id) && isGmailScope(s))
	}), extra)
	now := m.now()
	pending := 0
	// shortcut: an expired exchanged sign-in is revoked only when its member next starts one or
	// tries to confirm it; sweep on a timer if they linger.
	m.accountSignIns.Range(func(k, v any) bool { // sign-ins never finished
		if s := v.(*accountSignIn); now.After(s.expires) {
			m.dropAccountSignIn(ctx, k, s)
		} else if s.uid == u.ID {
			pending++
		}
		return true
	})
	if pending >= maxPendingSignIns {
		detail(w, http.StatusTooManyRequests, "Too many sign-ins started. Finish one, or try again in 10 minutes.")
		return
	}
	redirect, relayed := m.accountRedirect(ctx, r, p, id)
	state, verifier := tokenURLSafe(32), oauth2.GenerateVerifier()
	tokens := accountTokens{ClientID: id, ClientSecret: secret}
	m.accountSignIns.Store(state, &accountSignIn{hh: hh, provider: p, uid: u.ID, tokens: tokens, scopes: strings.Join(scopes, " "),
		verifier: verifier, redirect: redirect, app: body.App, expires: now.Add(connectorSignInTTL)})
	cfg := tokens.config(p, "")
	cfg.RedirectURL, cfg.Scopes = redirect, scopes
	opts := append([]oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier)}, prov.Params...)
	sent := state
	if relayed { // the relay reads where to send the browser on from the state (relayState)
		sent = relayState(state, m.callerBase(ctx, r)+accountCallbackPath)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"authorize_url": cfg.AuthCodeURL(sent, opts...)})
}

// accountRedirect is the redirect URI p's sign-in with client id uses: the OAuth relay's bounce
// for a Relay provider (a Public one, or its built-in client) when the relay is set (relayed),
// else jarvisd's own callback.
func (m *Module) accountRedirect(ctx context.Context, r *http.Request, p, id string) (string, bool) {
	if prov := signInProviders[p]; prov.Relay && (prov.Public || relayExchange(p, id)) {
		if relay := m.oauthRelay(ctx); relay != "" {
			return relay + "/oauth/bounce", true
		}
	}
	return m.callerBase(ctx, r) + accountCallbackPath, false
}

// relayCSRF is the csrf key in a relay state (relayState), or "" when s isn't one.
func relayCSRF(s string) string {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return ""
	}
	var v struct {
		T string `json:"t"`
	}
	if json.Unmarshal(b, &v) != nil {
		return ""
	}
	return v.T
}

// GET /api/v0/accounts/oauth/callback?code&state: exchanges the code and keeps the tokens encrypted.
func (m *Module) handleAccountCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	v, ok := m.accountSignIns.LoadAndDelete(q.Get("state"))
	if !ok { // through the relay, which may hand the state back as it was sent
		if t := relayCSRF(q.Get("state")); t != "" {
			v, ok = m.accountSignIns.LoadAndDelete(t)
		}
	}
	s, _ := v.(*accountSignIn)
	if !ok || s == nil || m.now().After(s.expires) {
		signInPage(w, http.StatusBadRequest, "That sign-in has expired. Start it again from Accounts.")
		return
	}
	label := signInProviders[s.provider].Label
	finish := func(status int, msg, why string) {
		if s.app {
			back := url.Values{"provider": {s.provider}}
			if why != "" {
				back.Set("error", why)
			}
			http.Redirect(w, r, authCompleteURI+"?"+back.Encode(), http.StatusFound)
			return
		}
		signInPage(w, status, msg)
	}
	if q.Get("error") != "" {
		// The provider's own words, e.g. a work tenant that blocks apps from an unverified publisher.
		why := strings.TrimSpace(q.Get("error_description"))
		if len(why) > 500 {
			why = why[:500]
		}
		if why == "" {
			why = q.Get("error")
		}
		msg := "The " + label + " sign-in was refused, so you aren't signed in. " + label + " said: " + why
		if s.provider == "microsoft" {
			msg += " Some work or school accounts need their IT admin to approve Jarvis Automation first."
		}
		finish(http.StatusOK, msg, why)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), connectorTimeout)
	defer cancel()
	cfg := s.tokens.config(s.provider, m.oauthRelay(ctx))
	cfg.RedirectURL = s.redirect
	tok, err := cfg.Exchange(m.accountTokenContext(ctx, s.provider, s.hh, s.tokens), q.Get("code"), oauth2.VerifierOption(s.verifier))
	if err != nil {
		m.deps.Log.Warn("cc: account sign-in didn't finish", "provider", s.provider, "err", err)
		finish(http.StatusOK, "The "+label+" sign-in didn't finish. Try again from Accounts.", "")
		return
	}
	granted, _ := tok.Extra("scope").(string)
	if strings.TrimSpace(granted) == "" {
		granted = s.scopes
	}
	// Removed from the household while signing in: the tokens are dropped, never stored.
	if _, member, err := m.Auth.HouseholdRole(ctx, s.uid, s.hh); err != nil || !member {
		m.revokeAccount(ctx, s.provider, tok)
		finish(http.StatusForbidden, "You aren't a member of this household any more, so you aren't signed in.", "")
		return
	}
	who := idTokenEmail(tok)
	if who == "" {
		who = m.profileName(ctx, s.provider, tok)
	}
	// Not saved here: whoever started it may have sent the link to someone else. The member
	// confirms it from their own Jarvis session; the id goes only to this browser.
	s.tokens.Token, s.email, s.granted, s.expires = tok, who, granted, m.now().Add(accountConfirmTTL)
	confirm := tokenURLSafe(32)
	m.accountSignIns.Store(confirm, s)
	if s.app {
		http.Redirect(w, r, authCompleteURI+"?provider="+url.QueryEscape(s.provider)+"&confirm="+confirm, http.StatusFound)
		return
	}
	// Host-relative: the web app's Accounts page on the address this browser came back to.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Location", "/accounts?confirm="+confirm)
	w.WriteHeader(http.StatusFound)
}

// dropAccountSignIn forgets a sign-in under way, revoking the tokens of one already exchanged.
func (m *Module) dropAccountSignIn(ctx context.Context, k any, s *accountSignIn) {
	if _, ok := m.accountSignIns.LoadAndDelete(k); ok && s.tokens.Token != nil {
		m.revokeAccount(ctx, s.provider, s.tokens.Token)
	}
}

// pendingAccount is the caller's exchanged sign-in {confirm} in the path's household. Another
// user presenting it (the browser that finished someone else's sign-in link) drops it and
// revokes its tokens; so does an expired one.
func (m *Module) pendingAccount(w http.ResponseWriter, r *http.Request, u authn.User) (string, *accountSignIn, bool) {
	hh, ok := m.threadCaller(w, r, u)
	if !ok {
		return "", nil, false
	}
	k := r.PathValue("confirm")
	v, _ := m.accountSignIns.Load(k)
	s, _ := v.(*accountSignIn)
	gone := func() { detail(w, http.StatusNotFound, "That sign-in has expired. Start it again from Accounts.") }
	switch {
	case s == nil || s.tokens.Token == nil:
		gone()
	case s.uid != u.ID:
		m.dropAccountSignIn(r.Context(), k, s)
		detail(w, http.StatusForbidden, "Someone else started this sign-in, so it wasn't linked to you. Start your own from Accounts.")
	case m.now().After(s.expires):
		m.dropAccountSignIn(r.Context(), k, s)
		gone()
	case s.hh != hh:
		gone()
	default:
		return k, s, true
	}
	return "", nil, false
}

// GET …/accounts/pending/{confirm}: what confirming links, for "Link <email> to <user> in <household>?".
func (m *Module) handlePendingAccount(w http.ResponseWriter, r *http.Request, u authn.User) {
	_, s, ok := m.pendingAccount(w, r, u)
	if !ok {
		return
	}
	household := s.hh
	if hs, err := m.memberships(r.Context(), u.ID); err == nil {
		if i := slices.IndexFunc(hs, func(h authn.Membership) bool { return h.HouseholdID == s.hh }); i >= 0 && hs[i].Name != "" {
			household = hs[i].Name
		}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"provider": s.provider, "label": signInProviders[s.provider].Label,
		"email": s.email, "user": u.Email, "household": household})
}

// POST …/accounts/pending/{confirm}/confirm: stores the sign-in under the caller, its member,
// still a member of its household (pendingAccount's threadCaller).
func (m *Module) handleConfirmAccount(w http.ResponseWriter, r *http.Request, u authn.User) {
	k, s, ok := m.pendingAccount(w, r, u)
	if !ok {
		return
	}
	if _, ok := m.accountSignIns.LoadAndDelete(k); !ok { // confirmed or dropped meanwhile
		detail(w, http.StatusNotFound, "That sign-in has expired. Start it again from Accounts.")
		return
	}
	if err := m.saveAccountSignIn(r.Context(), s.hh, s.uid, s.provider, s.email, s.granted, s.tokens); err != nil {
		m.revokeAccount(r.Context(), s.provider, s.tokens.Token)
		m.internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// DELETE …/accounts/pending/{confirm}: the member doesn't link it; its tokens are revoked.
func (m *Module) handleCancelAccount(w http.ResponseWriter, r *http.Request, u authn.User) {
	k, s, ok := m.pendingAccount(w, r, u)
	if !ok {
		return
	}
	m.dropAccountSignIn(r.Context(), k, s)
	w.WriteHeader(http.StatusNoContent)
}

// idTokenEmail is the address in the token response's id token. Not verified: it came straight
// from the provider's token endpoint over TLS, and is only shown.
func idTokenEmail(tok *oauth2.Token) string {
	raw, _ := tok.Extra("id_token").(string)
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return ""
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var c struct {
		Email             string `json:"email"`
		PreferredUsername string `json:"preferred_username"` // Microsoft work accounts
	}
	if json.Unmarshal(b, &c) != nil {
		return ""
	}
	if c.Email != "" {
		return c.Email
	}
	return c.PreferredUsername
}

// profileName is who signed in by p's profile endpoint (email, else display name), best effort.
func (m *Module) profileName(ctx context.Context, p string, tok *oauth2.Token) string {
	u := signInProviders[p].ProfileURL
	if u == "" {
		return ""
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return ""
	}
	tok.SetAuthHeader(req)
	res, err := m.connectorClient().HTTP.Do(req)
	if err != nil {
		m.deps.Log.Warn("cc: account profile not read", "provider", p, "err", err)
		return ""
	}
	defer res.Body.Close()
	var me struct {
		Email       string `json:"email"`
		DisplayName string `json:"display_name"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&me) != nil {
		return ""
	}
	return cmp.Or(me.Email, me.DisplayName)
}

// hasHomeAccount reports whether the household has a home sign-in for p.
func (m *Module) hasHomeAccount(ctx context.Context, hh, p string) (bool, error) {
	var n int
	err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT COUNT(*) FROM cc_account_signins
		WHERE household_id = ? AND provider = ? AND home = 1`, hh, p).Scan(&n)
	return n > 0, err
}

// PUT …/accounts/<p>/home: an admin makes their own sign-in the household's home account,
// the one shared nodes use for a member who hasn't signed in (N11). DELETE: no home account.
// The mark is on the sign-in's row, so signing out or leaving the household clears it.
func (m *Module) handleAccountHome(w http.ResponseWriter, r *http.Request, u authn.User, p string) {
	hh := r.PathValue("household_id")
	if err := m.requireRole(r.Context(), u.ID, hh, authn.RoleAdmin); err != nil {
		m.writeErr(w, err)
		return
	}
	err := m.deps.DB.Tx(r.Context(), func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(r.Context(), `UPDATE cc_account_signins SET home = 0
			WHERE household_id = ? AND provider = ? AND home = 1`, hh, p); err != nil {
			return err
		}
		if r.Method != http.MethodPut {
			return nil
		}
		res, err := tx.ExecContext(r.Context(), `UPDATE cc_account_signins SET home = 1
			WHERE household_id = ? AND user_id = ? AND provider = ?`, hh, u.ID, p)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errNotSignedIn
		}
		return nil
	})
	switch {
	case errors.Is(err, errNotSignedIn):
		detail(w, http.StatusConflict, "Sign in with "+signInProviders[p].Label+" first")
	case err != nil:
		m.internalError(w, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// DELETE …/accounts/{provider}: signs the caller out, telling the provider when it can be told.
func (m *Module) handleAccountSignOut(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, ok := m.threadCaller(w, r, u)
	if !ok {
		return
	}
	p, ok := providerOf(w, r)
	if !ok {
		return
	}
	row, err := m.accountRow(r.Context(), hh, u.ID, p)
	if errors.Is(err, errNotSignedIn) {
		detail(w, http.StatusNotFound, "You aren't signed in with "+signInProviders[p].Label)
		return
	} else if err != nil {
		m.internalError(w, err)
		return
	}
	if _, err := m.deps.DB.Write.ExecContext(r.Context(), `DELETE FROM cc_account_signins
		WHERE household_id = ? AND user_id = ? AND provider = ?`, hh, u.ID, p); err != nil {
		m.internalError(w, err)
		return
	}
	m.accountRefresh.Delete(accountRefreshKey(hh, u.ID, p))
	m.revokeSealed(r.Context(), p, row.secretEnc)
	w.WriteHeader(http.StatusNoContent)
}

// revokeSealed revokes a stored sign-in's tokens, best effort.
func (m *Module) revokeSealed(ctx context.Context, p, secretEnc string) {
	if m.smart == nil || m.smart.cipher == nil {
		return
	}
	var t accountTokens
	if plain, err := m.smart.cipher.decrypt(secretEnc); err == nil && json.Unmarshal([]byte(plain), &t) == nil && t.Token != nil {
		m.revokeAccount(ctx, p, t.Token)
	}
}

// purgeAccountSignIns is called in a purge's transaction before it deletes the sign-ins matching
// where: once the transaction ends, each one it really deleted is revoked with the provider
// (best effort) and its refresh lock forgotten. A rolled-back purge revokes nothing.
func (m *Module) purgeAccountSignIns(ctx context.Context, tx *sql.Tx, where string, args ...any) error {
	rows, err := tx.QueryContext(ctx, `SELECT household_id, user_id, provider, secret_enc FROM cc_account_signins WHERE `+where, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	type gone struct {
		hh, p, enc string
		uid        int64
	}
	var all []gone
	for rows.Next() {
		var g gone
		if err := rows.Scan(&g.hh, &g.uid, &g.p, &g.enc); err != nil {
			return err
		}
		all = append(all, g)
	}
	if err := rows.Err(); err != nil || len(all) == 0 {
		return err
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		for _, g := range all {
			// DB.Write is one connection: this waits for the purge's transaction to end.
			var left int
			if err := m.deps.DB.Write.QueryRowContext(ctx, `SELECT COUNT(*) FROM cc_account_signins WHERE secret_enc = ?`, g.enc).Scan(&left); err != nil || left > 0 {
				continue
			}
			m.accountRefresh.Delete(accountRefreshKey(g.hh, g.uid, g.p))
			m.revokeSealed(ctx, g.p, g.enc)
		}
	}()
	return nil
}

// revokeAccount tells the provider a sign-in is gone, best effort: the row is already deleted.
func (m *Module) revokeAccount(ctx context.Context, p string, tok *oauth2.Token) {
	revoke := signInProviders[p].RevokeURL
	t := tok.RefreshToken
	if t == "" {
		t = tok.AccessToken
	}
	if revoke == "" || t == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, revoke, strings.NewReader(url.Values{"token": {t}}.Encode()))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := m.connectorClient().HTTP.Do(req)
	if err != nil {
		m.deps.Log.Warn("cc: sign-out not sent to the provider", "provider", p, "err", err)
		return
	}
	res.Body.Close()
}

// PUT /api/v0/node/provider-scopes {"packages": {"<package>": {"google": [scope, …]}}}: everything
// this node's installed packages ask of each built-in provider, by package, replacing what it
// reported before. {"providers": {"google": […]}} (no package) is still taken, as package "".
func (m *Module) handleProviderScopes(w http.ResponseWriter, r *http.Request, n *nodeCtx) {
	var body struct {
		Packages  map[string]map[string][]string `json:"packages"`
		Providers map[string][]string            `json:"providers"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		detail(w, http.StatusBadRequest, "invalid body")
		return
	}
	if body.Packages == nil {
		body.Packages = map[string]map[string][]string{}
	}
	if len(body.Providers) > 0 {
		body.Packages[""] = body.Providers
	}
	if len(body.Packages) > 200 {
		detail(w, http.StatusBadRequest, "packages: up to 200")
		return
	}
	for pkg, provs := range body.Packages {
		if len(pkg) > 128 {
			detail(w, http.StatusBadRequest, "package: up to 128 characters")
			return
		}
		for p, scopes := range provs {
			if _, ok := signInProviders[p]; !ok {
				detail(w, http.StatusBadRequest, "unknown provider: "+p)
				return
			}
			if len(scopes) > 100 || slices.ContainsFunc(scopes, func(s string) bool {
				return s == "" || len(s) > 512 || strings.ContainsAny(s, " \t\r\n")
			}) {
				detail(w, http.StatusBadRequest, "scopes: up to 100 per provider, each up to 512 characters with no spaces")
				return
			}
		}
	}
	now := dbTime(m.now())
	err := m.deps.DB.Tx(r.Context(), func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(r.Context(), `DELETE FROM cc_provider_scopes WHERE node_id = ?`, n.ID); err != nil {
			return err
		}
		for pkg, provs := range body.Packages {
			for p, scopes := range provs {
				if len(scopes) == 0 {
					continue
				}
				if _, err := tx.ExecContext(r.Context(), `INSERT INTO cc_provider_scopes (household_id, node_id, package, provider, scopes, updated_at)
					VALUES (?, ?, ?, ?, ?, ?)`, n.HouseholdID, n.ID, pkg, p, strings.Join(scopes, " "), now); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		m.internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GET /api/v0/node/provider-token/{provider}?user_id=: a fresh access token for a member of the
// node's household who signed in, for a package's command. Never the refresh token.
func (m *Module) handleProviderToken(w http.ResponseWriter, r *http.Request, n *nodeCtx) {
	p, ok := providerOf(w, r)
	if !ok {
		return
	}
	uid, err := strconv.ParseInt(r.URL.Query().Get("user_id"), 10, 64)
	if err != nil || uid <= 0 {
		detail(w, http.StatusBadRequest, "user_id is required")
		return
	}
	if !slices.Contains(n.HouseholdMemberIDs, uid) {
		detail(w, http.StatusForbidden, "Not a member of this node's household")
		return
	}
	// Only a node an admin set up (shared, recorded at provisioning; loop item #125) gets any
	// member's tokens. Any other node, and a shared one reporting itself as a computer, gets only
	// its owner's: what a node reports never widens this (decision 2026-12-24-shared-sign-in).
	if row := n.row; row == nil || (!row.shared || row.desktop()) && (!row.ownerUserID.Valid || row.ownerUserID.Int64 != uid) {
		msg := "This device can only use the sign-in of the member who set it up. An admin can set it up for everyone."
		if row != nil && row.desktop() {
			msg = "This computer can only use the sign-in of the member signed in on it"
		}
		detail(w, http.StatusForbidden, msg)
		return
	}
	label := signInProviders[p].Label
	account := "own"
	tok, scopes, err := m.accountToken(r.Context(), n.HouseholdID, uid, p)
	// Not signed in: a shared node (never a personal one or a computer) plays as the home's account.
	if errors.Is(err, errNotSignedIn) && signInProviders[p].HomeAccount && n.row.shared && !n.row.desktop() {
		var home int64
		switch qerr := m.deps.DB.Read.QueryRowContext(r.Context(), `SELECT user_id FROM cc_account_signins
			WHERE household_id = ? AND provider = ? AND home = 1`, n.HouseholdID, p).Scan(&home); {
		case qerr == nil:
			account = "home"
			tok, scopes, err = m.accountToken(r.Context(), n.HouseholdID, home, p)
		case !errors.Is(qerr, sql.ErrNoRows):
			err = qerr
		}
	}
	switch {
	case errors.Is(err, errNotSignedIn):
		detailCode(w, http.StatusNotFound, "This person hasn't signed in with "+label+". They can under Accounts.", "account_not_signed_in")
	case errors.Is(err, errSignInExpired):
		detailCode(w, http.StatusConflict, "The "+label+" sign-in has expired. Sign in again under Accounts.", "account_sign_in_expired")
	case err != nil:
		m.internalError(w, err)
	default:
		var expires any
		if !tok.Expiry.IsZero() {
			expires = tok.Expiry.UTC().Format(time.RFC3339)
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"access_token": tok.AccessToken, "expires_at": expires,
			"scopes": strings.Fields(scopes), "account": account}) // account "home": the household's, not this person's
	}
}

// accountToken is a member's access token for p, refreshed (and saved) when it has expired.
// One refresh at a time per sign-in: a refresh token may be single-use.
func (m *Module) accountToken(ctx context.Context, hh string, uid int64, p string) (*oauth2.Token, string, error) {
	mu, _ := m.accountRefresh.LoadOrStore(accountRefreshKey(hh, uid, p), &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	row, err := m.accountRow(ctx, hh, uid, p) // read under the lock: another call may have just refreshed it
	if err != nil {
		return nil, "", err
	}
	plain, err := m.smart.cipher.decrypt(row.secretEnc)
	if err != nil {
		return nil, "", err
	}
	var t accountTokens
	if err := json.Unmarshal([]byte(plain), &t); err != nil || t.Token == nil {
		return nil, "", errSignInExpired
	}
	ctx, cancel := context.WithTimeout(ctx, connectorTimeout)
	defer cancel()
	tok, err := t.config(p, m.oauthRelay(ctx)).TokenSource(m.accountTokenContext(ctx, p, hh, t), t.Token).Token()
	if err != nil {
		m.deps.Log.Warn("cc: account token refresh failed", "provider", p, "err", err)
		return nil, "", errSignInExpired
	}
	if tok.AccessToken != t.Token.AccessToken {
		t.Token = tok
		enc, err := m.sealAccount(t)
		if err != nil {
			return nil, "", err
		}
		// An update, never an insert: a sign-out or purge during the refresh stays signed out.
		if _, err := m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_account_signins SET secret_enc = ?, updated_at = ?
			WHERE household_id = ? AND user_id = ? AND provider = ?`, enc, dbTime(m.now()), hh, uid, p); err != nil {
			return nil, "", err
		}
	}
	return tok, row.scopes, nil
}

func accountRefreshKey(hh string, uid int64, p string) string {
	return hh + "\x00" + strconv.FormatInt(uid, 10) + "\x00" + p
}
