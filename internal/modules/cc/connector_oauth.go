package cc

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/connectors"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// OAuth sign-in for MCP connectors (ALWAYS-ON.md G7 slice 2, Q11). The member starts it
// (POST …/connectors/{id}/sign-in) and opens the returned address; the sign-in redirects to
// jarvisd's own callback, at the address the member reached jarvisd on (oauth.external_url
// when set), never through the cloud relay (it only bounces to app schemes). The callback's
// state is the capability: one use, ten minutes, held in memory (a restart drops sign-ins
// under way).

const (
	connectorCallbackPath = "/api/v0/connectors/oauth/callback"
	connectorSignInTTL    = 10 * time.Minute
)

// connectorSignIn is a sign-in under way, keyed by its state.
type connectorSignIn struct {
	hh, id   string
	uid      int64
	oauth    connectors.OAuth
	verifier string
	redirect string
	app      bool // the phone: finish on jarvis://auth-complete so its browser closes
	expires  time.Time
}

// connectorCallbackURL is where the sign-in comes back: the address this request reached
// jarvisd on (through the web app's gateway, its /api/cc prefix too), or oauth.external_url.
func (m *Module) connectorCallbackURL(ctx context.Context, r *http.Request) string {
	base := m.externalBase(ctx, r)
	if m.settings.String(ctx, settingOAuthExternalURL, settings.Scope{}) == "" {
		base += r.Header.Get(httpx.GatewayPrefixHeader)
	}
	return base + connectorCallbackPath
}

// POST …/connectors/{id}/sign-in {"app"?}: discovers the server's sign-in, registers Jarvis
// with it and returns {"authorize_url"} for the member to open.
func (m *Module) handleConnectorSignIn(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, ok := m.threadCaller(w, r, u)
	if !ok {
		return
	}
	var body struct {
		App          bool   `json:"app"`
		ClientID     string `json:"client_id"`     // for a server that doesn't let Jarvis register itself
		ClientSecret string `json:"client_secret"` // with it, when the provider gave one
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&body); err != nil {
			detail(w, http.StatusBadRequest, "invalid body")
			return
		}
	}
	body.ClientID, body.ClientSecret = strings.TrimSpace(body.ClientID), strings.TrimSpace(body.ClientSecret)
	if len(body.ClientID) > 512 || len(body.ClientSecret) > 512 || body.ClientID == "" && body.ClientSecret != "" {
		detail(w, http.StatusBadRequest, "client_id: up to 512 characters, required with client_secret")
		return
	}
	c, err := m.connectors.Get(r.Context(), hh, u.ID, r.PathValue("id"))
	if errors.Is(err, connectors.ErrNotFound) {
		detail(w, http.StatusNotFound, "connector not found")
		return
	} else if err != nil {
		m.internalError(w, err)
		return
	}
	if c.Auth != connectors.AuthOAuth {
		detail(w, http.StatusConflict, "This connector doesn't sign in with OAuth")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), connectorTimeout)
	defer cancel()
	cl := m.connectorClient()
	o, register, err := cl.Discover(ctx, c.URL)
	if err != nil {
		detailCode(w, http.StatusBadGateway, "Couldn't find the server's sign-in: "+err.Error(), "connector_unreachable")
		return
	}
	redirect := m.connectorCallbackURL(r.Context(), r)
	if body.ClientID == "" && register == "" {
		// The client entered last time, kept with the sign-in.
		if plain, err := m.smart.cipher.decrypt(c.SecretEnc); c.SecretEnc != "" && err == nil {
			var old connectors.OAuth
			if json.Unmarshal([]byte(plain), &old) == nil {
				body.ClientID, body.ClientSecret = old.ClientID, old.ClientSecret
			}
		}
	}
	switch {
	case body.ClientID != "":
		o.ClientID, o.ClientSecret = body.ClientID, body.ClientSecret
	case register == "":
		httpx.WriteJSON(w, http.StatusConflict, map[string]any{"code": "connector_no_registration", "callback_url": redirect,
			"detail": "This server doesn't let Jarvis register itself. Create an app (an OAuth client) on its site with " +
				redirect + " as the callback address, then enter its client ID here."})
		return
	default:
		if o, err = cl.Register(ctx, register, redirect, o); err != nil {
			detailCode(w, http.StatusBadGateway, err.Error()+". If it wants an https address, set the OAuth external URL to "+
				"one that reaches Jarvis.", "connector_unreachable")
			return
		}
	}
	now := m.now()
	m.connectorSignIns.Range(func(k, v any) bool { // sign-ins never finished
		if now.After(v.(*connectorSignIn).expires) {
			m.connectorSignIns.Delete(k)
		}
		return true
	})
	state, verifier := tokenURLSafe(32), oauth2.GenerateVerifier()
	m.connectorSignIns.Store(state, &connectorSignIn{hh: hh, id: c.ID, uid: u.ID, oauth: o, verifier: verifier,
		redirect: redirect, app: body.App, expires: now.Add(connectorSignInTTL)})
	opts := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier)}
	if o.Resource != "" {
		opts = append(opts, oauth2.SetAuthURLParam("resource", o.Resource))
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"authorize_url": o.Config(redirect).AuthCodeURL(state, opts...)})
}

// GET /api/v0/connectors/oauth/callback?code&state: the sign-in's redirect. Exchanges the
// code, keeps the tokens encrypted and lists the server's tools with them.
func (m *Module) handleConnectorCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	v, ok := m.connectorSignIns.LoadAndDelete(q.Get("state"))
	s, _ := v.(*connectorSignIn)
	if !ok || s == nil || m.now().After(s.expires) {
		signInPage(w, http.StatusBadRequest, "That sign-in has expired. Start it again from your connectors.")
		return
	}
	finish := func(status int, msg string) {
		if s.app {
			http.Redirect(w, r, authCompleteURI+"?connector_id="+url.QueryEscape(s.id), http.StatusFound)
			return
		}
		signInPage(w, status, msg)
	}
	if e := q.Get("error"); e != "" {
		if r := []rune(e); len(r) > 100 {
			e = string(r[:100])
		}
		m.connectorFailed(r.Context(), s, "The sign-in was refused: "+e)
		finish(http.StatusOK, "The sign-in was refused, so the connector isn't connected.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), connectorTimeout)
	defer cancel()
	cl := m.connectorClient()
	opts := []oauth2.AuthCodeOption{oauth2.VerifierOption(s.verifier)}
	if s.oauth.Resource != "" {
		opts = append(opts, oauth2.SetAuthURLParam("resource", s.oauth.Resource))
	}
	tok, err := s.oauth.Config(s.redirect).Exchange(cl.TokenContext(ctx), q.Get("code"), opts...)
	if err != nil {
		m.connectorFailed(r.Context(), s, "The sign-in didn't finish: "+err.Error())
		finish(http.StatusOK, "The sign-in didn't finish. Try again from your connectors.")
		return
	}
	s.oauth.Token = tok
	if err := m.saveConnectorOAuth(r.Context(), s.hh, s.uid, s.id, s.oauth); err != nil {
		m.deps.Log.Warn("cc: connector sign-in not saved", "connector", s.id, "err", err)
		finish(http.StatusInternalServerError, "The sign-in couldn't be saved. Try again.")
		return
	}
	c, err := m.connectors.Get(r.Context(), s.hh, s.uid, s.id)
	if err == nil {
		m.refreshConnectorTools(ctx, c)
	}
	finish(http.StatusOK, "Signed in. You can close this window.")
}

// connectorFailed saves a failed sign-in's reason on the connector.
func (m *Module) connectorFailed(ctx context.Context, s *connectorSignIn, reason string) {
	if c, err := m.connectors.Get(ctx, s.hh, s.uid, s.id); err == nil {
		_ = m.connectors.SetTools(ctx, s.hh, s.uid, s.id, c.Tools, reason)
	}
}

func (m *Module) saveConnectorOAuth(ctx context.Context, hh string, uid int64, id string, o connectors.OAuth) error {
	b, err := json.Marshal(o)
	if err != nil {
		return err
	}
	enc, err := m.smart.cipher.encrypt(string(b))
	if err != nil {
		return err
	}
	return m.connectors.SetSecret(ctx, hh, uid, id, enc)
}

// connectorOAuthToken is a signed-in connector's access token, refreshed (and saved) when it
// has expired. One refresh at a time per connector: a refresh token may be single-use.
func (m *Module) connectorOAuthToken(ctx context.Context, c connectors.Connector) (string, error) {
	if c.SecretEnc == "" {
		return "", errors.New("it isn't signed in yet")
	}
	mu, _ := m.connectorRefresh.LoadOrStore(c.ID, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	// Read again under the lock: another call may have just refreshed it.
	if fresh, err := m.connectors.Get(ctx, c.HouseholdID, c.UserID, c.ID); err == nil {
		c = fresh
	}
	plain, err := m.smart.cipher.decrypt(c.SecretEnc)
	if err != nil {
		return "", err
	}
	var o connectors.OAuth
	if err := json.Unmarshal([]byte(plain), &o); err != nil || o.Token == nil {
		return "", errors.New("it isn't signed in yet")
	}
	tok, err := o.Config("").TokenSource(m.connectorClient().TokenContext(ctx), o.Token).Token()
	if err != nil {
		return "", errors.New("its sign-in has expired: sign in again")
	}
	if tok.AccessToken != o.Token.AccessToken {
		o.Token = tok
		if err := m.saveConnectorOAuth(ctx, c.HouseholdID, c.UserID, c.ID, o); err != nil {
			return "", err
		}
	}
	return tok.AccessToken, nil
}

// signInPage is the plain page the sign-in's browser window lands on.
func signInPage(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width">` +
		`<title>Jarvis Automation</title><body style="font-family:system-ui,sans-serif;max-width:32rem;margin:4rem auto;padding:0 1rem">` +
		`<h1 style="font-size:1.25rem">Jarvis Automation</h1><p>` + html.EscapeString(msg) + `</p></body></html>`))
}
