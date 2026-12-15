package connectors

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"
)

// OAuth sign-in for a connector (ALWAYS-ON.md G7, Q11; MCP's authorization spec): discovery
// from the server's 401 (protected-resource metadata, then the authorization server's),
// dynamic client registration, the code flow with PKCE, and refresh. The SDK's own discovery
// refuses private addresses; jarvisd's dial guard decides those instead (Q10), so the few
// metadata fetches are here.

// AuthOAuth: signed in through the server's OAuth; SecretEnc holds an encrypted OAuth.
const AuthOAuth = "oauth"

// OAuth is a connector's sign-in, stored encrypted (JSON) in SecretEnc.
type OAuth struct {
	ClientID     string        `json:"client_id"`
	ClientSecret string        `json:"client_secret,omitempty"`
	AuthURL      string        `json:"auth_url"`
	TokenURL     string        `json:"token_url"`
	Resource     string        `json:"resource,omitempty"` // RFC 8707: the token's audience
	Scopes       []string      `json:"scopes,omitempty"`
	Token        *oauth2.Token `json:"token,omitempty"`
}

// Config is the oauth2 configuration for the sign-in, redirecting to redirect.
func (o OAuth) Config(redirect string) *oauth2.Config {
	style := oauth2.AuthStyleAutoDetect
	if o.ClientSecret == "" {
		style = oauth2.AuthStyleInParams // a public client: its id goes in the form
	}
	return &oauth2.Config{ClientID: o.ClientID, ClientSecret: o.ClientSecret, RedirectURL: redirect, Scopes: o.Scopes,
		Endpoint: oauth2.Endpoint{AuthURL: o.AuthURL, TokenURL: o.TokenURL, AuthStyle: style}}
}

// ErrNoSignIn: the server answered without asking for a sign-in.
var ErrNoSignIn = errors.New("the server doesn't ask for a sign-in")

// Discover finds where the MCP server at mcpURL signs in: its authorization and token
// endpoints, the resource and scopes, and where to register a client ("" when it can't).
func (c Client) Discover(ctx context.Context, mcpURL string) (o OAuth, register string, err error) {
	hc := c.http()
	challenge, err := probe(ctx, hc, mcpURL)
	if err != nil {
		return o, "", err
	}
	u, err := url.Parse(mcpURL)
	if err != nil {
		return o, "", err
	}
	origin := u.Scheme + "://" + u.Host
	path := strings.TrimSuffix(u.EscapedPath(), "/")

	// Protected-resource metadata (RFC 9728): named by the challenge, else at the well-known
	// path for the resource, then at the origin's.
	candidates := []string{origin + "/.well-known/oauth-protected-resource" + path, origin + "/.well-known/oauth-protected-resource"}
	if m := challenge["resource_metadata"]; m != "" {
		candidates = append([]string{m}, candidates...)
	}
	issuer := origin
	o.Resource = mcpURL
	for _, m := range candidates {
		var prm struct {
			Resource             string   `json:"resource"`
			AuthorizationServers []string `json:"authorization_servers"`
			ScopesSupported      []string `json:"scopes_supported"`
		}
		ok, err := getJSON(ctx, hc, m, &prm)
		if err != nil {
			return o, "", err
		}
		if !ok {
			continue
		}
		if len(prm.AuthorizationServers) > 0 {
			issuer = prm.AuthorizationServers[0]
		}
		if prm.Resource != "" {
			o.Resource = prm.Resource
		}
		o.Scopes = prm.ScopesSupported
		break
	}
	if s := challenge["scope"]; s != "" {
		o.Scopes = strings.Fields(s)
	}

	// Authorization-server metadata (RFC 8414, then OpenID Connect discovery).
	iu, err := url.Parse(issuer)
	if err != nil || (iu.Scheme != "http" && iu.Scheme != "https") || iu.Host == "" {
		return o, "", fmt.Errorf("the server named an odd sign-in address %q", issuer)
	}
	iorigin, ipath := iu.Scheme+"://"+iu.Host, strings.TrimSuffix(iu.EscapedPath(), "/")
	metas := []string{iorigin + "/.well-known/oauth-authorization-server" + ipath, iorigin + "/.well-known/openid-configuration" + ipath}
	if ipath != "" {
		metas = append(metas, iorigin+ipath+"/.well-known/openid-configuration")
	}
	for _, m := range metas {
		var asm struct {
			AuthorizationEndpoint string   `json:"authorization_endpoint"`
			TokenEndpoint         string   `json:"token_endpoint"`
			RegistrationEndpoint  string   `json:"registration_endpoint"`
			ScopesSupported       []string `json:"scopes_supported"`
			PKCE                  []string `json:"code_challenge_methods_supported"`
		}
		ok, err := getJSON(ctx, hc, m, &asm)
		if err != nil {
			return o, "", err
		}
		if !ok {
			continue
		}
		if asm.PKCE != nil && !contains(asm.PKCE, "S256") {
			return o, "", errors.New("the server's sign-in doesn't support PKCE (S256)")
		}
		o.AuthURL, o.TokenURL = asm.AuthorizationEndpoint, asm.TokenEndpoint
		if o.Scopes == nil {
			o.Scopes = asm.ScopesSupported
		}
		register = asm.RegistrationEndpoint
		break
	}
	if o.AuthURL == "" {
		// The 2025-03-26 spec's defaults, for a server without metadata.
		o.AuthURL, o.TokenURL, register = iorigin+"/authorize", iorigin+"/token", iorigin+"/register"
	}
	for _, e := range []string{o.AuthURL, o.TokenURL} {
		if p, err := url.Parse(e); err != nil || (p.Scheme != "http" && p.Scheme != "https") {
			return o, "", fmt.Errorf("the server named an odd sign-in address %q", e)
		}
	}
	return o, register, nil
}

// Register registers Jarvis as a client of the sign-in (RFC 7591), redirecting to redirect.
func (c Client) Register(ctx context.Context, endpoint, redirect string, o OAuth) (OAuth, error) {
	body, _ := json.Marshal(map[string]any{"client_name": "Jarvis Automation", "redirect_uris": []string{redirect},
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
		"token_endpoint_auth_method": "none", "scope": strings.Join(o.Scopes, " ")})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return o, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	res, err := c.http().Do(req)
	if err != nil {
		return o, err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<16))
	if res.StatusCode/100 != 2 {
		return o, fmt.Errorf("registering with the sign-in failed: %s %s", res.Status, strings.TrimSpace(string(b)))
	}
	var r struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if err := json.Unmarshal(b, &r); err != nil || r.ClientID == "" {
		return o, errors.New("the sign-in's registration gave no client id")
	}
	o.ClientID, o.ClientSecret = r.ClientID, r.ClientSecret
	return o, nil
}

// TokenContext is ctx carrying the client's HTTP for oauth2's exchange and refresh.
func (c Client) TokenContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, c.http())
}

func (c Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

// probe sends an unauthenticated initialize and returns the Bearer challenge's parameters
// from the 401, or ErrNoSignIn when the server answers without one.
func probe(ctx context.Context, hc *http.Client, mcpURL string) (map[string]string, error) {
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},` +
		`"clientInfo":{"name":"jarvis","version":"1"}}}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, mcpURL, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	res, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		return nil, ErrNoSignIn
	}
	out := map[string]string{}
	cs, _ := oauthex.ParseWWWAuthenticate(res.Header.Values("WWW-Authenticate"))
	for _, c := range cs {
		if strings.EqualFold(c.Scheme, "bearer") {
			for k, v := range c.Params {
				out[strings.ToLower(k)] = v
			}
		}
	}
	return out, nil
}

// getJSON fetches u into v: false for a 404 or another client error (not there), an error
// for anything else that isn't JSON.
func getJSON(ctx context.Context, hc *http.Client, u string, v any) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := hc.Do(req)
	if err != nil {
		return false, err
	}
	defer res.Body.Close()
	if res.StatusCode/100 == 4 {
		return false, nil
	}
	if res.StatusCode/100 != 2 {
		return false, fmt.Errorf("%s: %s", u, res.Status)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(v); err != nil {
		return false, fmt.Errorf("%s: %w", u, err)
	}
	return true, nil
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
