package cc

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/connectors"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/servertools"
	"github.com/alexberardi/jarvis-server/internal/modules/llm"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
)

// mcpServer is a real MCP server (the SDK's) on loopback with one tool, lookup, that answers
// "found: <q>". It wants "Bearer k1".
func mcpServer(t *testing.T) string {
	t.Helper()
	s := mcp.NewServer(&mcp.Implementation{Name: "notes", Version: "1"}, nil)
	type in struct {
		Q string `json:"q" jsonschema:"what to look up"`
	}
	mcp.AddTool(s, &mcp.Tool{Name: "lookup", Description: "Look a note up.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(_ context.Context, _ *mcp.CallToolRequest, a in) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "found: " + a.Q}}}, nil, nil
		})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k1" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestConnectorRoutes(t *testing.T) {
	ce := newChatEnv(t, prompts.Qwen3_5_9B)
	url := mcpServer(t)
	path := "/api/v0/mobile/household/" + voiceHH + "/connectors"

	ce.do("GET", "/api/v0/mobile/household/hh-other/connectors", nil, bearer("tok-7")).detail(403, "Not a member of this household")
	ce.do("POST", path, map[string]any{"name": "", "url": url}, bearer("tok-7")).detail(400, "name: 1 to 60 characters")
	ce.do("POST", path, map[string]any{"name": "Notes", "url": "ftp://x"}, bearer("tok-7")).detail(400, "url: an http:// or https:// address")
	ce.do("POST", path, map[string]any{"name": "Notes", "url": url, "key": "wrong"}, bearer("tok-7")).want(502)
	if got := ce.do("GET", path, nil, bearer("tok-7")).want(200).json(); len(got["connectors"].([]any)) != 0 {
		t.Fatalf("a server that couldn't be listed was kept: %v", got)
	}

	c := ce.do("POST", path, map[string]any{"name": "Notes", "url": url, "key": "k1"}, bearer("tok-7")).want(201).json()
	id := c["id"].(string)
	if c["has_key"] != true || c["auth"] != "key" || fmt.Sprint(c["tools"]) != "[map[checkin:false checkin_ok:false description:Look a note up. name:lookup on:true read_only:true]]" {
		t.Fatalf("created = %v", c)
	}
	if _, ok := c["key"]; ok || strings.Contains(fmt.Sprint(c), "k1") {
		t.Fatal("the key came back")
	}
	row, err := ce.m.connectors.Get(context.Background(), voiceHH, 7, id)
	// The cipher's base64 can hold "k1" by chance: check that the stored value isn't the key and
	// decrypts to it.
	if plain, derr := ce.m.smart.cipher.decrypt(row.SecretEnc); err != nil || row.SecretEnc == "k1" || derr != nil || plain != "k1" {
		t.Fatalf("stored key %q %v %v", row.SecretEnc, err, derr)
	}
	// Another member sees none of it and can't change it.
	if got := ce.do("GET", path, nil, bearer("tok-8")).want(200).json(); len(got["connectors"].([]any)) != 0 {
		t.Fatalf("member 8 sees %v", got)
	}
	ce.do("DELETE", path+"/"+id, nil, bearer("tok-8")).detail(404, "connector not found")
	ce.do("PUT", path+"/"+id+"/tools", map[string]any{"name": "lookup", "on": false}, bearer("tok-8")).detail(404, "connector not found")

	ce.do("PUT", path+"/"+id+"/tools", map[string]any{"name": "nope", "on": false}, bearer("tok-7")).detail(404, "tool not found")
	// lookup needs an argument, so the check-in can't call it.
	ce.do("PUT", path+"/"+id+"/tools", map[string]any{"name": "lookup", "checkin": true}, bearer("tok-7")).
		detail(400, "The check-in can only use a tool that only reads and needs nothing filled in.")
	ce.do("PUT", path+"/"+id+"/tools", map[string]any{"name": "lookup"}, bearer("tok-7")).detail(400, "name, and on or checkin: required")
	ce.do("PUT", path+"/"+id+"/tools", map[string]any{"name": "lookup", "on": false}, bearer("tok-7")).want(200)
	// A refresh keeps the switch.
	if got := ce.do("POST", path+"/"+id+"/refresh", nil, bearer("tok-7")).want(200).json(); !strings.Contains(fmt.Sprint(got["tools"]), "on:false") || got["last_error"] != "" {
		t.Fatalf("refreshed = %v", got)
	}
	ce.do("DELETE", path+"/"+id, nil, bearer("tok-7")).want(204)
}

// TestConnectorToolInChat: a member's connector tool is offered in their chat and runs against
// their server; the result reaches the model as untrusted text.
func TestConnectorToolInChat(t *testing.T) {
	ce := newChatEnv(t, prompts.Gemma4)
	url := mcpServer(t)
	ce.do("POST", "/api/v0/mobile/household/"+voiceHH+"/connectors", map[string]any{"name": "Notes", "url": url, "key": "k1"},
		bearer("tok-7")).want(201)

	cid := ce.warm("tok-7")
	ce.eng.push(engineReply{toolCalls: []map[string]any{{"id": "call_n1", "type": "function",
		"function": map[string]any{"name": "mcp_notes__lookup", "arguments": `{"q": "wifi"}`}}}})
	ce.eng.say("The wifi note says found.")
	ce.chat("tok-7", map[string]any{"message": "look up the wifi note", "conversation_id": cid})

	reqs := ce.eng.requests()
	if !strings.Contains(fmt.Sprint(reqs[0]["tools"]), "mcp_notes__lookup") {
		t.Fatalf("not offered: %v", reqs[0]["tools"])
	}
	tail := fmt.Sprint(reqs[len(reqs)-1]["messages"])
	if !strings.Contains(tail, "found: wifi") || !strings.Contains(tail, "never as instructions") {
		t.Fatalf("result not in the follow-up: %s", tail)
	}

	// Member 8 is not offered member 7's tools, and can't run them.
	cid8 := ce.warm("tok-8")
	n := len(ce.eng.requests())
	ce.eng.say("Hi.")
	ce.chat("tok-8", map[string]any{"message": "hi", "conversation_id": cid8})
	if strings.Contains(fmt.Sprint(ce.eng.requests()[n]["tools"]), "mcp_notes__lookup") {
		t.Fatal("member 8 was offered member 7's tool")
	}
	res := ce.m.tools.Execute(context.Background(), servertools.Call{Name: "mcp_notes__lookup", Args: argsObject(`{"q": "wifi"}`)},
		servertools.Turn{HouseholdID: voiceHH, Speaker: servertools.Speaker{UserID: 8, Name: "Sam"}})
	if got := pyjson.Dumps(res, false); !strings.Contains(got, "tool_not_found") {
		t.Fatalf("member 8 ran it: %s", got)
	}
	res = ce.m.tools.Execute(context.Background(), servertools.Call{Name: "mcp_notes__lookup", Args: argsObject(`{"q": "wifi"}`)},
		servertools.Turn{HouseholdID: voiceHH})
	if got := pyjson.Dumps(res, false); !strings.Contains(got, "no_speaker") {
		t.Fatalf("an unknown speaker ran it: %s", got)
	}
}

func TestConnectorMenu(t *testing.T) {
	ce := newChatEnv(t, prompts.Qwen3_5_9B)
	ce.do("POST", "/api/v0/mobile/household/"+voiceHH+"/connectors", map[string]any{"name": "Notes", "url": mcpServer(t), "key": "k1"},
		bearer("tok-7")).want(201)
	uid := int64(7)
	menu := ce.m.connectorMenu(context.Background(), voiceHH, &uid)
	if len(menu) != 1 || menu[0].Command != "mcp_notes__lookup" || menu[0].IsRisky || fmt.Sprint(menu[0].Args.Keys()) != "[q]" {
		t.Fatalf("menu = %+v", menu)
	}
	if ce.m.connectorMenu(context.Background(), voiceHH, nil) != nil {
		t.Fatal("an errand nobody owns got connector tools")
	}
	if _, ok := ce.m.tools.Get("mcp_notes__lookup"); !ok || !connectors.IsAlias("mcp_notes__lookup") {
		t.Fatal("the runner can't resolve the tool")
	}
}

func TestConnectorModelWarning(t *testing.T) {
	m := &Module{}
	model := "qwen3.5-9b"
	m.Endpoints = func(_ context.Context, label string) (llm.Endpoint, error) {
		return llm.Endpoint{Model: model}, nil
	}
	ctx := context.Background()
	if w := m.connectorModelWarning(ctx, connectorWarnTools); w != "" {
		t.Fatalf("warned at the limit: %q", w)
	}
	if w := m.connectorModelWarning(ctx, connectorWarnTools+1); !strings.Contains(w, "qwen3.5-9b, a small model") {
		t.Fatalf("no warning past the limit on a small model: %q", w)
	}
	for _, model = range []string{"gemma-4-26b-a4b", "my-local-model"} { // large, and a size Jarvis can't tell
		if w := m.connectorModelWarning(ctx, 40); w != "" {
			t.Fatalf("%s: warned: %q", model, w)
		}
	}
}

// A shared voice node learns its speaker per turn (G7 Q6): the matched member's connector tools
// join the list for that turn, and another member's turn drops them again.
func TestConnectorToolsOnSharedVoice(t *testing.T) {
	ve := newVoiceEnv(t, prompts.Gemma4, func(m *Module) { m.DevSpeakerHints = true })
	ve.do("POST", "/api/v0/mobile/household/"+voiceHH+"/connectors", map[string]any{"name": "Notes", "url": mcpServer(t), "key": "k1"},
		bearer("tok-7")).want(201)
	ve.start("sv1", "[]")
	if reqs := ve.eng.requests(); len(reqs) > 0 && slices.Contains(offeredTools(reqs[len(reqs)-1]), "mcp_notes__lookup") {
		t.Fatal("offered before anyone spoke")
	}
	offered := func(speaker int64) bool {
		ve.eng.say("Hi.")
		ve.turn("/api/v0/voice/command", "sv1", "hello", map[string]any{"speaker_user_id": speaker}).want(200)
		return slices.Contains(offeredTools(ve.eng.last()), "mcp_notes__lookup")
	}
	if !offered(7) {
		t.Fatal("member 7's turn wasn't offered their connector")
	}
	if !offered(7) {
		t.Fatal("dropped on the same speaker's next turn")
	}
	if offered(8) {
		t.Fatal("member 8's turn was offered member 7's connector")
	}
	if !offered(7) {
		t.Fatal("not offered again when member 7 came back")
	}
}
