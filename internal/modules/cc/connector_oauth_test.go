package cc

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/servertools"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// oauthMCP is an MCP server behind an OAuth sign-in, as MCP's authorization spec has it:
// protected-resource and authorization-server metadata, client registration, and a token
// endpoint that checks PKCE. The first token expires at once (oauth2 refreshes 10 s early),
// so the first call refreshes it.
type oauthMCP struct {
	url        string // the MCP endpoint
	mu         sync.Mutex
	challenge  string   // the code_challenge of the last authorize URL (set by the test)
	grants     []string // token requests' grant types
	resources  []string // their resource parameters
	noRegister bool     // the metadata offers no registration endpoint (set before the first call)
}

func newOAuthMCP(t *testing.T) *oauthMCP {
	t.Helper()
	o := &oauthMCP{}
	s := mcp.NewServer(&mcp.Implementation{Name: "notes", Version: "1"}, nil)
	type in struct {
		Q string `json:"q"`
	}
	mcp.AddTool(s, &mcp.Tool{Name: "lookup", Description: "Look a note up."},
		func(_ context.Context, _ *mcp.CallToolRequest, a in) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "found: " + a.Q}}}, nil, nil
		})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil)
	mux := http.NewServeMux()
	var base string
	writeJSON := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if a := r.Header.Get("Authorization"); a != "Bearer at-1" && a != "Bearer at-2" {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+base+`/.well-known/oauth-protected-resource/mcp", scope="notes"`)
			http.Error(w, "sign in", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{"resource": base + "/mcp", "authorization_servers": []string{base + "/auth"}})
	})
	mux.HandleFunc("GET /.well-known/oauth-authorization-server/auth", func(w http.ResponseWriter, _ *http.Request) {
		meta := map[string]any{"issuer": base + "/auth", "authorization_endpoint": base + "/auth/authorize",
			"token_endpoint": base + "/auth/token", "registration_endpoint": base + "/auth/register",
			"code_challenge_methods_supported": []string{"S256"}}
		if o.noRegister {
			delete(meta, "registration_endpoint")
		}
		writeJSON(w, meta)
	})
	mux.HandleFunc("POST /auth/register", func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		if fmt.Sprint(m["redirect_uris"]) == "[]" || m["token_endpoint_auth_method"] != "none" {
			http.Error(w, "bad registration", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusCreated)
		writeJSON(w, map[string]any{"client_id": "cid-1"})
	})
	mux.HandleFunc("POST /auth/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		o.mu.Lock()
		defer o.mu.Unlock()
		o.grants = append(o.grants, r.Form.Get("grant_type"))
		o.resources = append(o.resources, r.Form.Get("resource"))
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if r.Form.Get("code") != "code-1" || r.Form.Get("client_id") != "cid-1" ||
				base64.RawURLEncoding.EncodeToString(sum[:]) != o.challenge {
				w.WriteHeader(http.StatusBadRequest)
				writeJSON(w, map[string]any{"error": "invalid_grant"})
				return
			}
			writeJSON(w, map[string]any{"access_token": "at-1", "token_type": "Bearer", "refresh_token": "rt-1", "expires_in": 1})
		case "refresh_token":
			if r.Form.Get("refresh_token") != "rt-1" {
				w.WriteHeader(http.StatusBadRequest)
				writeJSON(w, map[string]any{"error": "invalid_grant"})
				return
			}
			writeJSON(w, map[string]any{"access_token": "at-2", "token_type": "Bearer", "refresh_token": "rt-2", "expires_in": 3600})
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	base = srv.URL
	o.url = base + "/mcp"
	return o
}

func TestConnectorOAuthSignIn(t *testing.T) {
	ce := newChatEnv(t, prompts.Qwen3_5_9B)
	srv := newOAuthMCP(t)
	path := "/api/v0/mobile/household/" + voiceHH + "/connectors"

	// A server asking for a sign-in is kept, waiting for one.
	c := ce.do("POST", path, map[string]any{"name": "Notes", "url": srv.url}, bearer("tok-7")).want(201).json()
	id := c["id"].(string)
	if c["auth"] != "oauth" || c["signed_in"] != false || c["has_key"] != false || len(c["tools"].([]any)) != 0 {
		t.Fatalf("added = %v", c)
	}
	ce.do("POST", path+"/"+id+"/sign-in", nil, bearer("tok-8")).detail(404, "connector not found")

	start := ce.do("POST", path+"/"+id+"/sign-in", nil, bearer("tok-7")).want(200).json()
	au, err := url.Parse(start["authorize_url"].(string))
	if err != nil {
		t.Fatal(err)
	}
	q := au.Query()
	wantRedirect := ce.srv.URL + "/api/v0/connectors/oauth/callback"
	if au.Path != "/auth/authorize" || q.Get("client_id") != "cid-1" || q.Get("redirect_uri") != wantRedirect ||
		q.Get("code_challenge_method") != "S256" || q.Get("resource") != srv.url || q.Get("scope") != "notes" || q.Get("state") == "" {
		t.Fatalf("authorize url = %s", au)
	}
	srv.mu.Lock()
	srv.challenge = q.Get("code_challenge")
	srv.mu.Unlock()

	// The browser comes back with the code.
	page := ce.do("GET", "/api/v0/connectors/oauth/callback?code=code-1&state="+url.QueryEscape(q.Get("state")), nil, nil).want(200)
	if !strings.Contains(string(page.body), "Signed in.") {
		t.Fatalf("page = %s", page.body)
	}
	// The state is spent.
	if r := ce.do("GET", "/api/v0/connectors/oauth/callback?code=code-1&state="+url.QueryEscape(q.Get("state")), nil, nil).want(400); !strings.Contains(string(r.body), "expired") {
		t.Fatalf("replay = %s", r.body)
	}

	list := ce.do("GET", path, nil, bearer("tok-7")).want(200).json()["connectors"].([]any)
	got := list[0].(map[string]any)
	if got["signed_in"] != true || !strings.Contains(fmt.Sprint(got["tools"]), "name:lookup") || got["last_error"] != "" {
		t.Fatalf("after sign-in = %v", got)
	}
	row, _ := ce.m.connectors.Get(context.Background(), voiceHH, 7, id)
	// The cipher's URL-safe base64 can hold "at-" by chance, never a quote: look for the JSON.
	if strings.Contains(row.SecretEnc, `"access_token"`) || strings.Contains(row.SecretEnc, `"refresh_token"`) {
		t.Fatal("tokens stored in plain text")
	}
	if plain, err := ce.m.smart.cipher.decrypt(row.SecretEnc); err != nil || !strings.Contains(plain, `"refresh_token":"rt-`) {
		t.Fatalf("the stored sign-in doesn't decrypt to the tokens (err %v)", err)
	}

	// A call refreshes the expired token once, and the new one is kept.
	for range 2 {
		res := ce.m.tools.Execute(context.Background(), servertools.Call{Name: "mcp_notes__lookup", Args: argsObject(`{"q": "wifi"}`)},
			servertools.Turn{HouseholdID: voiceHH, Speaker: servertools.Speaker{UserID: 7, Name: "Jordan"}})
		if out := pyjson.Dumps(res, false); !strings.Contains(out, "found: wifi") {
			t.Fatalf("call = %s", out)
		}
	}
	srv.mu.Lock()
	grants, resources := strings.Join(srv.grants, ","), srv.resources
	srv.mu.Unlock()
	if grants != "authorization_code,refresh_token" {
		t.Fatalf("token requests = %s", grants)
	}
	if resources[0] != srv.url {
		t.Fatalf("the exchange named resource %q", resources[0])
	}

	// A connector with a key doesn't sign in with OAuth.
	k := ce.do("POST", path, map[string]any{"name": "Keyed", "url": mcpServer(t), "key": "k1"}, bearer("tok-7")).want(201).json()
	ce.do("POST", path+"/"+k["id"].(string)+"/sign-in", nil, bearer("tok-7")).detail(409, "This connector doesn't sign in with OAuth")
}

// A server that doesn't let Jarvis register itself: the sign-in names the callback address to
// give the provider, takes the client id the member entered, and reuses it next time.
func TestConnectorOAuthClientEnteredByHand(t *testing.T) {
	ce := newChatEnv(t, prompts.Qwen3_5_9B)
	srv := newOAuthMCP(t)
	srv.noRegister = true
	path := "/api/v0/mobile/household/" + voiceHH + "/connectors"
	id := ce.do("POST", path, map[string]any{"name": "Notes", "url": srv.url}, bearer("tok-7")).want(201).json()["id"].(string)

	asked := ce.do("POST", path+"/"+id+"/sign-in", map[string]any{}, bearer("tok-7")).want(409).json()
	if asked["code"] != "connector_no_registration" || asked["callback_url"] != ce.srv.URL+"/api/v0/connectors/oauth/callback" {
		t.Fatalf("no-registration answer = %v", asked)
	}
	ce.do("POST", path+"/"+id+"/sign-in", map[string]any{"client_secret": "s"}, bearer("tok-7")).
		detail(400, "client_id: up to 512 characters, required with client_secret")

	signIn := func(body map[string]any) {
		t.Helper()
		au, err := url.Parse(ce.do("POST", path+"/"+id+"/sign-in", body, bearer("tok-7")).want(200).json()["authorize_url"].(string))
		if err != nil || au.Query().Get("client_id") != "cid-1" {
			t.Fatalf("authorize url %v %v", au, err)
		}
		srv.mu.Lock()
		srv.challenge = au.Query().Get("code_challenge")
		srv.mu.Unlock()
		ce.do("GET", "/api/v0/connectors/oauth/callback?code=code-1&state="+url.QueryEscape(au.Query().Get("state")), nil, nil).want(200)
	}
	signIn(map[string]any{"client_id": " cid-1 "})
	signIn(map[string]any{}) // signing in again needs no client id
	if got := ce.do("GET", path, nil, bearer("tok-7")).want(200).json()["connectors"].([]any)[0].(map[string]any); got["signed_in"] != true {
		t.Fatalf("after sign-in = %v", got)
	}
}

// TestConnectorOAuthAppAndGateway: the phone's sign-in ends on the app scheme, and one started
// through the web app's gateway comes back through it.
func TestConnectorOAuthAppAndGateway(t *testing.T) {
	ce := newChatEnv(t, prompts.Qwen3_5_9B)
	srv := newOAuthMCP(t)
	path := "/api/v0/mobile/household/" + voiceHH + "/connectors"
	id := ce.do("POST", path, map[string]any{"name": "Notes", "url": srv.url}, bearer("tok-7")).want(201).json()["id"].(string)

	start := ce.do("POST", path+"/"+id+"/sign-in", map[string]any{"app": true},
		hdr{"Authorization": "Bearer tok-7", httpx.GatewayPrefixHeader: "/api/cc"}).want(200).json()
	au, _ := url.Parse(start["authorize_url"].(string))
	if got := au.Query().Get("redirect_uri"); got != ce.srv.URL+"/api/cc/api/v0/connectors/oauth/callback" {
		t.Fatalf("redirect through the gateway = %s", got)
	}
	// A refused sign-in still finishes on the app scheme, and the reason is kept.
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := noFollow.Get(ce.srv.URL + "/api/v0/connectors/oauth/callback?error=access_denied&state=" + url.QueryEscape(au.Query().Get("state")))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if loc := res.Header.Get("Location"); res.StatusCode != http.StatusFound || loc != "jarvis://auth-complete?connector_id="+id {
		t.Fatalf("app finish = %d %q", res.StatusCode, loc)
	}
	c, _ := ce.m.connectors.Get(context.Background(), voiceHH, 7, id)
	if !strings.Contains(c.LastError, "access_denied") || c.SecretEnc != "" {
		t.Fatalf("after a refusal: %+v", c)
	}
}
