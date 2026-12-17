package cc

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/connectors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// tasksServer is an MCP server with due (reads, no arguments; answers *due) and lookup (needs q).
func tasksServer(t *testing.T, due *string, mu *sync.Mutex) string {
	t.Helper()
	s := mcp.NewServer(&mcp.Implementation{Name: "tasks", Version: "1"}, nil)
	mcp.AddTool(s, &mcp.Tool{Name: "due", Description: "Tasks due.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			mu.Lock()
			defer mu.Unlock()
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: *due}}}, nil, nil
		})
	type in struct {
		Q string `json:"q"`
	}
	mcp.AddTool(s, &mcp.Tool{Name: "lookup", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(context.Context, *mcp.CallToolRequest, in) (*mcp.CallToolResult, any, error) {
			t.Error("the check-in called a tool that needs arguments")
			return &mcp.CallToolResult{}, nil, nil
		})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL
}

// A connector tool switched into the check-in is called every run; only entries that changed
// since the last call are new items, and nothing new means no model call.
func TestCheckinConnectorTools(t *testing.T) {
	ce := newCheckinEnv(t)
	ce.model.sort = `{"items":[]}`
	ce.model.brief = "Brief."
	var mu sync.Mutex
	due := `{"tasks":[{"title":"Pay rent","due":"today"},{"title":"Call vet","due":"friday"}]}`
	ctx := context.Background()
	c, err := ce.m.connectors.Create(ctx, connectors.Connector{HouseholdID: sigHH, UserID: checkinUser, Name: "Tasks",
		Slug: "tasks", URL: tasksServer(t, &due, &mu), Auth: connectors.AuthNone})
	if err != nil {
		t.Fatal(err)
	}
	if c, err = ce.m.refreshConnectorTools(ctx, c); err != nil || len(c.Tools) != 2 {
		t.Fatalf("tools %v %v", c.Tools, err)
	}
	for i := range c.Tools {
		c.Tools[i].Checkin = true // lookup too: CheckinOK must keep it out
		if c.Tools[i].Name == "lookup" && c.Tools[i].CheckinOK() {
			t.Fatal("a tool with a required argument is check-in OK")
		}
	}
	if err := ce.m.connectors.SetTools(ctx, sigHH, checkinUser, c.ID, c.Tools, ""); err != nil {
		t.Fatal(err)
	}
	// A refresh keeps the switch.
	if c, err = ce.m.refreshConnectorTools(ctx, c); err != nil || !c.Tools[0].Checkin && !c.Tools[1].Checkin {
		t.Fatalf("refresh dropped the check-in switch: %v %v", c.Tools, err)
	}
	ledger := func() []string {
		rows, err := ce.m.deps.DB.Read.Query(`SELECT title FROM cc_checkin_items WHERE kind = 'connector' ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			_ = rows.Scan(&s)
			out = append(out, s)
		}
		return out
	}

	ce.enable("email")
	ce.run(time.Date(2026, 12, 12, 7, 5, 0, 0, nyc))
	if got := ledger(); len(got) != 0 {
		t.Fatalf("read with the connector source off: %v", got)
	}

	ce.enable("connector")
	ce.run(time.Date(2026, 12, 12, 8, 5, 0, 0, nyc))
	if got := strings.Join(ledger(), "|"); got != "Pay rent|Call vet" {
		t.Fatalf("first run: %q", got)
	}
	sorts, _ := ce.model.calls()

	ce.run(time.Date(2026, 12, 12, 9, 5, 0, 0, nyc))
	if s, _ := ce.model.calls(); s != sorts {
		t.Fatal("sorted again with nothing new")
	}

	mu.Lock()
	due = `{"tasks":[{"title":"Pay rent","due":"today"},{"title":"Call vet","due":"today"}]}`
	mu.Unlock()
	ce.run(time.Date(2026, 12, 12, 10, 5, 0, 0, nyc))
	if got := strings.Join(ledger(), "|"); got != "Pay rent|Call vet|Call vet" {
		t.Fatalf("after a change: %q", got)
	}
	if s, _ := ce.model.calls(); s != sorts+1 {
		t.Fatalf("the change was not sorted: %d sorts", s)
	}
}

func TestCheckinEntries(t *testing.T) {
	for in, want := range map[string]int{`[1,2,3]`: 3, `{"a":[1,2]}`: 2, `{"a":1,"b":2}`: 1, "plain text": 1, " ": 0,
		// Real connectors (Linear, Todoist) wrap their one list in paging fields.
		`{"issues":[{"id":"JAR-3"},{"id":"JAR-4"}],"hasNextPage":false}`: 2,
		`{"tasks":[{"id":"t1"}],"nextCursor":null,"totalCount":1}`:       1,
		`{"projects":[],"hasNextPage":false}`:                            0,
		`{"a":[1],"b":[2]}`:                                              1, // two lists: no telling which is the answer
	} {
		if got := len(checkinEntries(in)); got != want {
			t.Errorf("%q: %d entries, want %d", in, got, want)
		}
	}
	for e, want := range map[string]string{`{"subject":"Lease"}`: "Lease", `{"id":"t1","content":"Text dad about pickle ball"}`: "Text dad about pickle ball"} {
		if got := checkinEntryTitle(e); got != want {
			t.Errorf("title %q, want %q", got, want)
		}
	}
}

func TestCheckinBriefTitle(t *testing.T) {
	for h, want := range map[int]string{7: "Your morning brief", 11: "Your morning brief", 12: "Your afternoon brief", 22: "Your evening brief"} {
		if got := checkinBriefTitle(h); got != want {
			t.Errorf("%d: %q, want %q", h, got, want)
		}
	}
}

// A run with many items gives the sort room to answer every one, and a long item (an answer the
// check-in can't split, up to the client's 16000 runes) goes to the model capped as the ledger keeps it.
func TestCheckinSortFitsManyLongItems(t *testing.T) {
	ce := newCheckinEnv(t)
	ce.model.sort = `{"items":[]}`
	ce.model.brief = "Brief."
	var mu sync.Mutex
	var tasks []string
	for i := range checkinNewMax {
		tasks = append(tasks, fmt.Sprintf(`{"title":"Task %d"}`, i))
	}
	due := `{"tasks":[` + strings.Join(tasks, ",") + `],"hasMore":false}`
	ctx := context.Background()
	c, err := ce.m.connectors.Create(ctx, connectors.Connector{HouseholdID: sigHH, UserID: checkinUser, Name: "Tasks",
		Slug: "tasks", URL: tasksServer(t, &due, &mu), Auth: connectors.AuthNone})
	if err != nil {
		t.Fatal(err)
	}
	if c, err = ce.m.refreshConnectorTools(ctx, c); err != nil {
		t.Fatal(err)
	}
	for i := range c.Tools {
		c.Tools[i].Checkin = c.Tools[i].Name == "due"
	}
	if err := ce.m.connectors.SetTools(ctx, sigHH, checkinUser, c.ID, c.Tools, ""); err != nil {
		t.Fatal(err)
	}
	ce.enable("connector")
	ce.run(time.Date(2026, 12, 12, 8, 5, 0, 0, nyc))
	if len(ce.model.asks) != 1 {
		t.Fatalf("%d sorts", len(ce.model.asks))
	}
	// An indented answer (what a model writes after a long prompt) takes about 40 tokens an item.
	if got := *ce.model.asks[0].MaxTokens; got < 60*checkinNewMax {
		t.Errorf("sort max tokens %d for %d items", got, checkinNewMax)
	}

	mu.Lock()
	due = strings.Repeat("lorem ipsum ", 2000)
	mu.Unlock()
	ce.run(time.Date(2026, 12, 12, 9, 5, 0, 0, nyc))
	if len(ce.model.asks) != 2 {
		t.Fatalf("%d sorts", len(ce.model.asks))
	}
	if user := *ce.model.asks[1].Messages[len(ce.model.asks[1].Messages)-1].Content.Text; len(user) > 1500 {
		t.Errorf("sort prompt %d bytes for one item: its text not capped", len(user))
	}
}

// The same task from two of a connector's tools (Todoist's find-tasks and find-tasks-by-date,
// each with its own fields) is one item; a changed title is new again.
func TestCheckinConnectorSameItemFromTwoTools(t *testing.T) {
	ce := newCheckinEnv(t)
	ce.model.sort = `{"items":[]}`
	ce.model.brief = "Brief."
	var mu sync.Mutex
	a := `{"tasks":[{"id":"t1","content":"Pay rent","priority":"p1"}]}`
	b := `{"results":[{"id":"t1","content":"Pay rent","dueDate":"2026-12-12"},{"title":"No id"}]}`
	s := mcp.NewServer(&mcp.Implementation{Name: "todo", Version: "1"}, nil)
	for name, text := range map[string]*string{"find-tasks": &a, "find-tasks-by-date": &b} {
		mcp.AddTool(s, &mcp.Tool{Name: name, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
			func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
				mu.Lock()
				defer mu.Unlock()
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: *text}}}, nil, nil
			})
	}
	srv := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil))
	t.Cleanup(srv.Close)
	ctx := context.Background()
	c, err := ce.m.connectors.Create(ctx, connectors.Connector{HouseholdID: sigHH, UserID: checkinUser, Name: "Todo",
		Slug: "todo", URL: srv.URL, Auth: connectors.AuthNone})
	if err != nil {
		t.Fatal(err)
	}
	if c, err = ce.m.refreshConnectorTools(ctx, c); err != nil {
		t.Fatal(err)
	}
	for i := range c.Tools {
		c.Tools[i].Checkin = true
	}
	if err := ce.m.connectors.SetTools(ctx, sigHH, checkinUser, c.ID, c.Tools, ""); err != nil {
		t.Fatal(err)
	}
	titles := func() string {
		rows, err := ce.m.deps.DB.Read.Query(`SELECT title FROM cc_checkin_items WHERE kind = 'connector' ORDER BY title`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			_ = rows.Scan(&s)
			out = append(out, s)
		}
		return strings.Join(out, "|")
	}
	ce.enable("connector")
	ce.run(time.Date(2026, 12, 12, 8, 5, 0, 0, nyc))
	if got := titles(); got != "No id|Pay rent" {
		t.Fatalf("first run: %q", got)
	}
	mu.Lock()
	a = `{"tasks":[{"id":"t1","content":"Pay rent today","priority":"p1"}]}`
	mu.Unlock()
	ce.run(time.Date(2026, 12, 12, 9, 5, 0, 0, nyc))
	if got := titles(); got != "No id|Pay rent|Pay rent today" {
		t.Fatalf("after a rename: %q", got)
	}
}
