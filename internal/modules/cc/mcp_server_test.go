package cc

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/connectors"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"
)

type mcpBearer struct{ tok string }

func (b mcpBearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.tok)
	return http.DefaultTransport.RoundTrip(r)
}

// mcpConnect is an MCP client session on the sandbox's endpoint with tok.
func (ce *chatEnv) mcpConnect(tok string) (*mcp.ClientSession, error) {
	cl := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	return cl.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: ce.srv.URL + mcpPath,
		HTTPClient: &http.Client{Transport: mcpBearer{tok}}, MaxRetries: -1}, nil)
}

func (ce *chatEnv) mcpSession(tok string) *mcp.ClientSession {
	ce.t.Helper()
	s, err := ce.mcpConnect(tok)
	if err != nil {
		ce.t.Fatal(err)
	}
	ce.t.Cleanup(func() { s.Close() })
	return s
}

func mcpToolNames(t *testing.T, s *mcp.ClientSession) []string {
	t.Helper()
	var out []string
	for tool, err := range s.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, tool.Name)
	}
	return out
}

func mcpCallText(t *testing.T, s *mcp.ClientSession, name string, args map[string]any) (string, *mcp.CallToolResult) {
	t.Helper()
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	return res.Content[0].(*mcp.TextContent).Text, res
}

func (ce *chatEnv) newMCPToken(userTok, hh string, days int) map[string]any {
	ce.t.Helper()
	return ce.do("POST", "/api/v0/mobile/household/"+hh+"/mcp-tokens", map[string]any{"name": "Claude Code", "expires_in_days": days},
		bearer(userTok)).want(201).json()
}

func TestMCPTokenRoutes(t *testing.T) {
	ce := newChatEnv(t, prompts.Gemma4)
	path := "/api/v0/mobile/household/" + voiceHH + "/mcp-tokens"
	ce.do("GET", "/api/v0/mobile/household/hh-other/mcp-tokens", nil, bearer("tok-7")).detail(403, "Not a member of this household")
	ce.do("POST", path, map[string]any{"name": " "}, bearer("tok-7")).detail(400, "name: 1 to 60 characters")
	ce.do("POST", path, map[string]any{"name": "x", "expires_in_days": 7}, bearer("tok-7")).detail(400, "expires_in_days: 0, 30 or 90")

	c := ce.newMCPToken("tok-7", voiceHH, 30)
	tok, id := c["token"].(string), c["id"].(string)
	if !strings.HasPrefix(tok, mcpTokenPrefix) || len(tok) < 40 || c["expires_at"] != "2026-11-05T12:00:00Z" || c["last_used_at"] != nil {
		t.Fatalf("created = %v", c)
	}
	var stored string
	if err := ce.d.Read.QueryRow(`SELECT token_hash FROM cc_mcp_tokens WHERE id = ?`, id).Scan(&stored); err != nil || stored != mcpTokenHash(tok) {
		t.Fatalf("stored %q %v", stored, err)
	}
	list := ce.do("GET", path, nil, bearer("tok-7")).want(200).json()["tokens"].([]any)
	if len(list) != 1 || strings.Contains(string(ce.do("GET", path, nil, bearer("tok-7")).body), tok) {
		t.Fatalf("list = %v", list)
	}
	// Another member sees none of it and can't revoke it.
	if got := ce.do("GET", path, nil, bearer("tok-8")).want(200).json()["tokens"].([]any); len(got) != 0 {
		t.Fatalf("member 8 sees %v", got)
	}
	ce.do("DELETE", path+"/"+id, nil, bearer("tok-8")).detail(404, "token not found")

	// Using it records the last use.
	ce.mcpSession(tok)
	list = ce.do("GET", path, nil, bearer("tok-7")).want(200).json()["tokens"].([]any)
	if list[0].(map[string]any)["last_used_at"] != "2026-10-06T12:00:00Z" {
		t.Fatalf("last use = %v", list)
	}
	ce.do("DELETE", path+"/"+id, nil, bearer("tok-7")).want(204)
	if _, err := ce.mcpConnect(tok); err == nil {
		t.Fatal("a revoked token still connects")
	}
}

// TestMCPAuth: no token, a wrong one, an expired one, a member who left, then the failure limit.
func TestMCPAuth(t *testing.T) {
	ce := newChatEnv(t, prompts.Gemma4)
	post := func(tok string) *resp {
		h := hdr{"Content-Type": "application/json", "Accept": "application/json, text/event-stream"}
		if tok != "" {
			h["Authorization"] = "Bearer " + tok
		}
		return ce.do("POST", mcpPath, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, h)
	}
	post("").detail(401, "Invalid, expired or revoked token")
	post("tok-7").want(401) // a sign-in token is not an MCP token
	post(mcpTokenPrefix + "nope").want(401)

	tok := ce.newMCPToken("tok-7", voiceHH, 30)["token"].(string)
	if r := post(tok).want(200); !strings.Contains(string(r.body), "tools") {
		t.Fatalf("tools/list = %s", string(r.body))
	}
	ce.advance(30 * 24 * time.Hour)
	post(tok).want(401)

	left := ce.newMCPToken("tok-8", voiceHH, 0)["token"].(string)
	post(left).want(200)
	ce.auth.removeMember(8, voiceHH)
	post(left).want(401)

	good := ce.newMCPToken("tok-7", voiceHH, 0)["token"].(string)
	for range mcpAuthFailLimit {
		post("bad")
	}
	r := post("bad").want(429)
	if r.header.Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
	post(good).want(200) // outsiders' failures never lock out a valid token (shared public-route peer)
	ce.advance(mcpAuthFailWindow)
	post("bad").want(401)
}

// TestMCPServer drives the endpoint with an MCP client: the member's chat tools are listed (server
// tools, the chat node's tools, their connectors), a light is switched with no confirmation, a node
// image comes back inline and downscaled, and a document as a link that expires.
func TestMCPServer(t *testing.T) {
	ce := newChatEnv(t, prompts.Gemma4)
	ce.do("POST", "/api/v0/households/"+voiceHH+"/devices/import", map[string]any{"devices": []any{
		map[string]any{"entity_id": "light.kitchen", "name": "Kitchen Light", "domain": "light"}}}, bearer("tok-7")).want(201)
	ce.do("POST", "/api/v0/mobile/household/"+voiceHH+"/connectors", map[string]any{"name": "Notes", "url": mcpServer(t), "key": "k1"},
		bearer("tok-7")).want(201)
	s := ce.mcpSession(ce.newMCPToken("tok-7", voiceHH, 0)["token"].(string))

	names := mcpToolNames(t, s)
	for _, want := range []string{"control_device", "get_weather", "mcp_notes__lookup", "remember"} {
		if !slices.Contains(names, want) {
			t.Errorf("%s not offered: %v", want, names)
		}
	}
	if slices.Contains(names, "request_validation") {
		t.Error("request_validation offered")
	}

	ce.pub.actionReply = `{"success": true}`
	text, _ := mcpCallText(t, s, "control_device", map[string]any{"device_name": "kitchen light", "action": "turn_on"})
	if !strings.Contains(text, `"success": true`) || !strings.Contains(text, "light.kitchen") {
		t.Fatalf("control_device = %s", text)
	}
	if got := ce.pub.commands("action"); len(got) != 1 || got[0]["action_name"] != "turn_on" {
		t.Fatalf("node got %v", got)
	}

	// The node turns out to be someone else's computer while the toolset is cached: each call
	// re-checks, so nothing reaches it.
	ce.auth.addUser(7, voiceHH, authn.RoleMember)
	setKind := func(kind, owner any) {
		if _, err := ce.d.Write.Exec(`UPDATE cc_nodes SET node_kind = ?, owner_user_id = ? WHERE node_id = ?`, kind, owner, ce.node.id); err != nil {
			t.Fatal(err)
		}
	}
	setKind("desktop", 8)
	if text, _ := mcpCallText(t, s, "control_device", map[string]any{"device_name": "kitchen light", "action": "turn_off"}); !strings.Contains(text, "no longer use this computer") {
		t.Fatalf("desktop not re-checked: %s", text)
	}
	if got := ce.pub.commands("action"); len(got) != 1 {
		t.Fatalf("node got %v", got)
	}
	setKind(nil, nil)

	if text, _ := mcpCallText(t, s, "mcp_notes__lookup", map[string]any{"q": "wifi"}); !strings.Contains(text, "found: wifi") {
		t.Fatalf("connector = %s", text)
	}

	// A node tool's image: inline, its longest side 1280.
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2560, 1000))); err != nil {
		t.Fatal(err)
	}
	reply, _ := json.Marshal(map[string]any{"output": map[string]any{"success": true, "image_attachments": []any{
		map[string]any{"mime": "image/png", "data": base64.StdEncoding.EncodeToString(buf.Bytes()), "label": "porch"}}}})
	ce.pub.toolReply = string(reply)
	_, res := mcpCallText(t, s, "get_weather", map[string]any{"resolved_datetimes": []string{}})
	if len(res.Content) != 2 {
		t.Fatalf("content = %v", res.Content)
	}
	im := res.Content[1].(*mcp.ImageContent)
	cfg, _, err := image.DecodeConfig(bytes.NewReader(im.Data))
	if err != nil || im.MIMEType != "image/jpeg" || cfg.Width != 1280 || cfg.Height != 500 {
		t.Fatalf("image %s %dx%d %v", im.MIMEType, cfg.Width, cfg.Height, err)
	}

	// A document: a link, valid 15 minutes.
	pdf := "%PDF-1.4 statement"
	reply, _ = json.Marshal(map[string]any{"output": map[string]any{"success": true, "file_attachments": []any{
		map[string]any{"name": "statement.pdf", "data": base64.StdEncoding.EncodeToString([]byte(pdf))}}}})
	ce.pub.toolReply = string(reply)
	text, _ = mcpCallText(t, s, "get_weather", map[string]any{"resolved_datetimes": []string{}})
	var out struct {
		Files []struct {
			URL string `json:"download_url"`
		} `json:"file_attachments"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil || len(out.Files) != 1 || strings.Contains(text, base64.StdEncoding.EncodeToString([]byte(pdf))) {
		t.Fatalf("file result = %s", text)
	}
	u, _ := url.Parse(out.Files[0].URL)
	got := ce.do("GET", u.Path, nil, nil).want(200)
	if string(got.body) != pdf || got.header.Get("Content-Type") != "application/pdf" ||
		!strings.Contains(got.header.Get("Content-Disposition"), "statement.pdf") {
		t.Fatalf("download %s %v", got.body, got.header)
	}
	ce.advance(mcpFileTTL)
	ce.do("GET", u.Path, nil, nil).want(404)
}

// TestMCPIsolation: a token reaches only its own member's tools in its own household.
func TestMCPIsolation(t *testing.T) {
	ce := newChatEnv(t, prompts.Gemma4)
	ce.do("POST", "/api/v0/households/"+voiceHH+"/devices/import", map[string]any{"devices": []any{
		map[string]any{"entity_id": "light.kitchen", "name": "Kitchen Light", "domain": "light"}}}, bearer("tok-7")).want(201)
	ce.do("POST", "/api/v0/mobile/household/"+voiceHH+"/connectors", map[string]any{"name": "Notes", "url": mcpServer(t), "key": "k1"},
		bearer("tok-7")).want(201)

	// Member 8 of the same household: not member 7's connector.
	s8 := ce.mcpSession(ce.newMCPToken("tok-8", voiceHH, 0)["token"].(string))
	if names := mcpToolNames(t, s8); slices.Contains(names, "mcp_notes__lookup") || !slices.Contains(names, "control_device") {
		t.Fatalf("member 8 offered %v", names)
	}
	if res, err := s8.CallTool(context.Background(), &mcp.CallToolParams{Name: "mcp_notes__lookup", Arguments: map[string]any{"q": "x"}}); err == nil &&
		!res.IsError {
		t.Fatalf("member 8 ran member 7's connector: %v", res.Content)
	}

	// Member 7's token in another household: that household's tools only.
	ce.auth.addUser(7, "hh-b", "member")
	sb := ce.mcpSession(ce.newMCPToken("tok-7", "hh-b", 0)["token"].(string))
	names := mcpToolNames(t, sb)
	if slices.Contains(names, "mcp_notes__lookup") || slices.Contains(names, "get_weather") || slices.Contains(names, "control_device") {
		t.Fatalf("hh-b token offered %v", names)
	}
	ce.pub.actionReply = `{"success": true}`
	if res, err := sb.CallTool(context.Background(), &mcp.CallToolParams{Name: "control_device",
		Arguments: map[string]any{"device_name": "kitchen light", "action": "turn_on"}}); err == nil && !res.IsError {
		t.Fatalf("hh-b token switched hh-voice's light: %v", res.Content)
	}
	if got := ce.pub.commands("action"); len(got) != 0 {
		t.Fatalf("node got %v", got)
	}
}

// TestConnectorRefusesJarvis: Jarvis's own MCP endpoint can't be added as a connector, by its
// address or behind another one.
func TestConnectorRefusesJarvis(t *testing.T) {
	ce := newChatEnv(t, prompts.Gemma4)
	path := "/api/v0/mobile/household/" + voiceHH + "/connectors"
	tok := ce.newMCPToken("tok-7", voiceHH, 0)["token"].(string)
	r := ce.do("POST", path, map[string]any{"name": "Me", "url": ce.srv.URL + "/cc" + mcpPath, "key": tok}, bearer("tok-7")).want(400)
	if !strings.Contains(string(r.body), "connector_self") {
		t.Fatalf("by address: %s", string(r.body))
	}
	// Behind a proxy at another path: refused by the server's name.
	target, _ := url.Parse(ce.srv.URL)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req, _ := http.NewRequestWithContext(r.Context(), r.Method, target.String()+mcpPath, r.Body)
		req.Header = r.Header.Clone()
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		defer res.Body.Close()
		for k, v := range res.Header {
			w.Header()[k] = v
		}
		w.WriteHeader(res.StatusCode)
		_, _ = io.Copy(w, res.Body)
	}))
	defer proxy.Close()
	r = ce.do("POST", path, map[string]any{"name": "Me", "url": proxy.URL + "/elsewhere", "key": tok}, bearer("tok-7")).want(400)
	if !strings.Contains(string(r.body), "connector_self") {
		t.Fatalf("by name: %s", string(r.body))
	}
	if got := ce.do("GET", path, nil, bearer("tok-7")).want(200).json(); len(got["connectors"].([]any)) != 0 {
		t.Fatalf("kept: %v", got)
	}
	if _, err := ce.m.connectorClient().Tools(context.Background(), proxy.URL, tok, "x"); !errors.Is(err, connectors.ErrSelf) {
		t.Fatalf("client: %v", err)
	}
}

// TestMCPMayUseNodeFailsClosed: a node record that is gone is left to the offline answer, but a
// failed lookup refuses the call.
func TestMCPMayUseNodeFailsClosed(t *testing.T) {
	ce := newChatEnv(t, prompts.Gemma4)
	s := &mcpSession{tok: mcpToken{UserID: 7}, conv: &conversation{nodeID: "no-such-node"}}
	if !ce.m.mcpMayUseNode(context.Background(), s) {
		t.Error("a missing node record refused")
	}
	s.conv.nodeID = ce.node.id
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if ce.m.mcpMayUseNode(ctx, s) {
		t.Error("a failed lookup allowed")
	}
}
