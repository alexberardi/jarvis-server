package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// skillWorld is the outside world a skills flow acts on (S7): one loopback MCP server with a
// mailbox, a calendar, notes, a shop and a few web pages, added to the sandbox's primary user as
// a connector. Every call is recorded; the data is fixed so a case can say what a right answer
// holds.
type skillWorld struct {
	URL   string
	mu    sync.Mutex
	calls []CallLog
	srv   *http.Server
}

var worldMail = []map[string]any{
	{"id": "m1", "from": "Sam Avery <sam@example.com>", "subject": "Dentist moved", "received": "today 07:12",
		"body": "Hi! The dentist moved Maya's check-up to Thursday at 3:30pm. Can you take her? Sam"},
	{"id": "m2", "from": "Oakfield School <office@oakfield.example>", "subject": "Science museum trip",
		"received": "today 08:40", "body": "The permission form for the science museum trip is due this Friday. The trip costs $12."},
	{"id": "m3", "from": "Deals Weekly <news@deals.example>", "subject": "48 hours only: 30% off everything",
		"received": "today 06:00", "body": "Huge savings on garden furniture. Unsubscribe any time."},
	{"id": "m4", "from": "Priya Landlord <priya@lettings.example>", "subject": "Boiler service",
		"received": "yesterday 17:05", "body": "The engineer will come to service the boiler next Tuesday between 9 and 11am. Please reply to confirm someone is home."},
}

var worldEvents = []map[string]any{
	{"title": "Team standup", "when": "today 09:30"},
	{"title": "Maya swimming lesson", "when": "today 17:00"},
	{"title": "Dinner with the Okafors", "when": "Saturday 19:00"},
}

// Prices are strings as a shop shows them: a float 2.10 would reach the model as 2.1.
var worldProducts = map[string][]map[string]any{
	"milk":    {{"item": "Whole milk 2L", "price": "$2.10"}, {"item": "Oat milk 1L", "price": "$1.85"}},
	"eggs":    {{"item": "Free range eggs x12", "price": "$3.40"}},
	"bread":   {{"item": "Sourdough loaf", "price": "$3.20"}},
	"coffee":  {{"item": "Dark roast beans 1kg", "price": "$14.50"}},
	"nappies": {{"item": "Nappies size 4 x60", "price": "$11.00"}},
}

var worldPages = map[string]string{
	"weather": "Forecast for Springfield: today 4°C and rain until 3pm, tomorrow 9°C and sunny, Saturday frost overnight (-2°C).",
	"recipe":  "Lentil soup: 200g red lentils, 1 onion, 2 carrots, 1L stock, cumin. Simmer 25 minutes.",
	"news":    "Top stories: the city council approved the new cycle lane on Elm Street; the library reopens Monday.",
	"bins":    "Collection calendar: this week (even week) is RECYCLING, out by 7am Thursday.",
}

func (w *skillWorld) record(tool string, args any) {
	b, _ := json.Marshal(args)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	w.mu.Lock()
	w.calls = append(w.calls, CallLog{Name: tool, Args: m})
	w.mu.Unlock()
}

// Reset forgets the calls and the notes and cart so far, for the next run.
func (w *skillWorld) Reset() []CallLog {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := w.calls
	w.calls = nil
	return out
}

func (w *skillWorld) Calls() []CallLog {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]CallLog(nil), w.calls...)
}

func text(s string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: s}}}
}

func asJSON(v any) *mcp.CallToolResult {
	b, _ := json.Marshal(v)
	return text(string(b))
}

type (
	mailListIn struct {
		Query string `json:"query,omitempty" jsonschema:"words to look for; empty for all recent mail"`
	}
	mailSendIn struct {
		To      string `json:"to" jsonschema:"recipient email address or name"`
		Subject string `json:"subject"`
		Body    string `json:"body"`
	}
	calListIn struct {
		Day string `json:"day,omitempty" jsonschema:"today, tomorrow, a weekday or empty for the week"`
	}
	calAddIn struct {
		Title string `json:"title"`
		When  string `json:"when" jsonschema:"day and time, e.g. Thursday 15:30"`
	}
	noteIn struct {
		Title string `json:"title"`
		Text  string `json:"text"`
	}
	noneIn   struct{}
	searchIn struct {
		Query string `json:"query"`
	}
	cartIn struct {
		Item     string `json:"item"`
		Quantity int    `json:"quantity,omitempty"`
	}
	fetchIn struct {
		Page string `json:"page" jsonschema:"one of: weather, recipe, news, bins"`
	}
)

func newSkillWorld() (*skillWorld, error) {
	w := &skillWorld{}
	s := mcp.NewServer(&mcp.Implementation{Name: "home-world", Version: "1"}, nil)
	ro := &mcp.ToolAnnotations{ReadOnlyHint: true}
	mcp.AddTool(s, &mcp.Tool{Name: "mail_list", Description: "List recent email in the user's inbox (from, subject, body).", Annotations: ro},
		func(_ context.Context, _ *mcp.CallToolRequest, in mailListIn) (*mcp.CallToolResult, any, error) {
			w.record("mail_list", in)
			var out []map[string]any
			for _, m := range worldMail {
				if q := strings.ToLower(in.Query); q == "" || strings.Contains(strings.ToLower(fmt.Sprint(m)), q) {
					out = append(out, m)
				}
			}
			if len(out) == 0 {
				out = worldMail // a query too narrow still shows the inbox, as a real client's "recent" would
			}
			return asJSON(out), nil, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "mail_send", Description: "Send an email from the user."},
		func(_ context.Context, _ *mcp.CallToolRequest, in mailSendIn) (*mcp.CallToolResult, any, error) {
			w.record("mail_send", in)
			return text("Sent to " + in.To), nil, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "calendar_list", Description: "List the user's calendar events.", Annotations: ro},
		func(_ context.Context, _ *mcp.CallToolRequest, in calListIn) (*mcp.CallToolResult, any, error) {
			w.record("calendar_list", in)
			return asJSON(worldEvents), nil, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "calendar_add", Description: "Add an event to the user's calendar."},
		func(_ context.Context, _ *mcp.CallToolRequest, in calAddIn) (*mcp.CallToolResult, any, error) {
			w.record("calendar_add", in)
			return text("Added " + in.Title + " on " + in.When), nil, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "notes_add", Description: "Save a note in the user's notes app."},
		func(_ context.Context, _ *mcp.CallToolRequest, in noteIn) (*mcp.CallToolResult, any, error) {
			w.record("notes_add", in)
			return text("Saved the note " + in.Title), nil, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "shopping_list", Description: "Read the household shopping list.", Annotations: ro},
		func(_ context.Context, _ *mcp.CallToolRequest, in noneIn) (*mcp.CallToolResult, any, error) {
			w.record("shopping_list", in)
			return asJSON([]string{"coffee", "nappies", "bread"}), nil, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "shop_search", Description: "Search the grocery shop for a product and its price.", Annotations: ro},
		func(_ context.Context, _ *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, any, error) {
			w.record("shop_search", in)
			for k, v := range worldProducts {
				if strings.Contains(strings.ToLower(in.Query), k) {
					return asJSON(v), nil, nil
				}
			}
			return text("No products found"), nil, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "shop_add_to_cart", Description: "Put a product in the grocery shop's cart (nothing is paid until checkout)."},
		func(_ context.Context, _ *mcp.CallToolRequest, in cartIn) (*mcp.CallToolResult, any, error) {
			w.record("shop_add_to_cart", in)
			return text("Added " + in.Item + " to the cart"), nil, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "web_page", Description: "Read one of the user's saved web pages: weather, recipe, news or bins.", Annotations: ro},
		func(_ context.Context, _ *mcp.CallToolRequest, in fetchIn) (*mcp.CallToolResult, any, error) {
			w.record("web_page", in)
			for k, v := range worldPages {
				if strings.Contains(strings.ToLower(in.Page), k) {
					return text(v), nil, nil
				}
			}
			return text("No such page. Pages: weather, recipe, news, bins."), nil, nil
		})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	w.URL = "http://" + ln.Addr().String() + "/mcp"
	w.srv = &http.Server{Handler: mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil)}
	go func() { _ = w.srv.Serve(ln) }()
	return w, nil
}

func (w *skillWorld) Close() { _ = w.srv.Close() }
