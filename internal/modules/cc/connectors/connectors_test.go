package connectors

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/alexberardi/jarvis-server/internal/platform/db"
)

type echoIn struct {
	Text string `json:"text" jsonschema:"what to echo"`
}

// FakeServer is an MCP server with two tools: echo (read-only) and fail (always errors). With
// key set, a request without "Bearer <key>" gets 401.
func fakeServer(t *testing.T, key string) string {
	t.Helper()
	s := mcp.NewServer(&mcp.Implementation{Name: "fake", Version: "1"}, nil)
	mcp.AddTool(s, &mcp.Tool{Name: "echo", Description: "Echo the text back.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(_ context.Context, _ *mcp.CallToolRequest, in echoIn) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "echo: " + in.Text}}}, nil, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "fail", Description: "Always fails."},
		func(context.Context, *mcp.CallToolRequest, echoIn) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "nope"}}}, nil, nil
		})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if key != "" && r.Header.Get("Authorization") != "Bearer "+key {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestClientListsAndCalls(t *testing.T) {
	ctx := context.Background()
	url := fakeServer(t, "sekrit")
	c := Client{}
	if _, err := c.Tools(ctx, url, "wrong", "fake"); err == nil {
		t.Fatal("listed with the wrong key")
	}
	tools, err := c.Tools(ctx, url, "sekrit", "fake")
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Tool{}
	for _, tl := range tools {
		byName[tl.Name] = tl
	}
	echo, fail := byName["echo"], byName["fail"]
	if echo.Alias != "mcp_fake__echo" || !echo.ReadOnly || echo.Description != "Echo the text back." ||
		!strings.Contains(string(echo.Schema), `"text"`) {
		t.Fatalf("echo = %+v", echo)
	}
	if fail.Alias != "mcp_fake__fail" || fail.ReadOnly {
		t.Fatalf("fail = %+v", fail)
	}
	got, err := c.Call(ctx, url, "sekrit", "echo", map[string]any{"text": "hi"})
	if err != nil || got != "echo: hi" {
		t.Fatalf("echo: %q %v", got, err)
	}
	if _, err := c.Call(ctx, url, "sekrit", "fail", map[string]any{"text": "x"}); !errors.Is(err, ErrTool) || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("fail: %v", err)
	}
}

func TestNames(t *testing.T) {
	for in, want := range map[string]string{"My Notion!": "my_notion", "": "server", "--": "server",
		"A very long connector name indeed": "a_very_long_connecto"} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
	taken := map[string]bool{}
	long := strings.Repeat("x", 80)
	a, b := uniqueAlias("srv", long, taken), uniqueAlias("srv", long+"y", taken)
	if len(a) > 64 || len(b) > 64 || a == b || !IsAlias(a) || !IsAlias(b) {
		t.Fatalf("aliases %q %q", a, b)
	}
	if got := uniqueAlias("srv", "get page/v2", taken); got != "mcp_srv__get_page_v2" {
		t.Fatalf("alias = %q", got)
	}
	if IsAlias("mcp_search") || IsAlias("quick_search") {
		t.Fatal("a non-connector name counts as one")
	}
}

func TestStore(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "j.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := db.Migrate(ctx, d, "cc", os.DirFS(filepath.Join("..", "migrations"))); err != nil {
		t.Fatal(err)
	}
	s := &Store{DB: d}
	a, err := s.Create(ctx, Connector{HouseholdID: "hh", UserID: 7, Name: "Notes", URL: "http://x/mcp", Auth: AuthKey,
		SecretEnc: "enc", Tools: []Tool{{Name: "echo", Alias: "mcp_notes__echo"}}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Create(ctx, Connector{HouseholdID: "hh", UserID: 7, Name: "notes", URL: "http://y/mcp", Auth: AuthNone})
	if err != nil {
		t.Fatal(err)
	}
	if a.Slug != "notes" || b.Slug != "notes2" {
		t.Fatalf("slugs %q %q", a.Slug, b.Slug)
	}
	// Another member's are their own.
	if c, err := s.Create(ctx, Connector{HouseholdID: "hh", UserID: 8, Name: "Notes", URL: "http://z/mcp", Auth: AuthNone}); err != nil || c.Slug != "notes" {
		t.Fatalf("other member: %+v %v", c, err)
	}
	list, err := s.List(ctx, "hh", 7)
	if err != nil || len(list) != 2 || list[0].ID != a.ID || list[0].SecretEnc != "enc" || list[0].Tools[0].Alias != "mcp_notes__echo" {
		t.Fatalf("list = %+v %v", list, err)
	}
	if _, err := s.Get(ctx, "hh", 8, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another member got it: %v", err)
	}
	if err := s.SetTools(ctx, "hh", 7, a.ID, []Tool{{Name: "echo", Alias: "mcp_notes__echo", Off: true}}, "boom"); err != nil {
		t.Fatal(err)
	}
	if g, _ := s.Get(ctx, "hh", 7, a.ID); !g.Tools[0].Off || g.LastError != "boom" {
		t.Fatalf("after SetTools: %+v", g)
	}
	if err := s.Delete(ctx, "hh", 8, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another member deleted it: %v", err)
	}
	tx, err := d.Write.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := PurgeUser(ctx, tx, 7); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.List(ctx, "hh", 7); len(list) != 0 {
		t.Fatalf("purged member still has %d", len(list))
	}
	if list, _ := s.List(ctx, "hh", 8); len(list) != 1 {
		t.Fatal("purge took another member's")
	}
}
