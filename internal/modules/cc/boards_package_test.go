package cc

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// shoppingTiles is a report_tools answer whose shopping command offers two tiles, plus one
// jarvisd can't show (an unknown shape), which is not kept.
func shoppingTiles() map[string]any {
	return map[string]any{"client_tools": []any{}, "installed_packages": []any{}, "available_commands": []any{
		map[string]any{"command_name": "shopping", "board_tiles": []any{
			map[string]any{"id": "items", "title": "Shopping list", "description": "What's on a list", "shape": "list",
				"sizes": []any{"wide", "large"}, "scope": "household", "refresh_seconds": 300, "params": []any{
					map[string]any{"name": "list_name", "type": "string", "required": true, "default_value": nil, "enum_values": []any{"Groceries", "Hardware"}},
					map[string]any{"name": "limit", "type": "int", "required": false, "default_value": 5, "enum_values": nil},
				}},
			map[string]any{"id": "count", "title": "Items to buy", "shape": "value", "sizes": []any{"small", "wide"},
				"scope": "personal", "refresh_seconds": 900, "params": []any{}},
			map[string]any{"id": "gauge", "title": "Spending", "shape": "gauge", "sizes": []any{"large"},
				"scope": "household", "refresh_seconds": 900, "params": []any{}},
		}},
		map[string]any{"command_name": "get_weather"},
	}}
}

// seedTileReport stores a node's report as report_tools would have, reported now.
func seedTileReport(t *testing.T, e *env, node, hh string, report map[string]any) {
	t.Helper()
	if _, err := e.d.Write.Exec(`INSERT INTO cc_nodes (node_id, room, household_id) VALUES (?, 'kitchen', ?)`, node, hh); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(report)
	e.m.recordTileReport(context.Background(), node, raw)
}

// A node's report_tools answer keeps its tiles; jarvisd drops one it couldn't show.
func TestPackageTilesRecordedFromReports(t *testing.T) {
	e := newEnv(t)
	tok := e.auth.addUser(7, boardHH, authn.RoleMember)
	n := e.createNode("n1", boardHH)
	c := e.dialNode(n)
	c.subscribe("jarvis/nodes/n1/#")

	done := make(chan *resp, 1)
	go func() { done <- e.do("GET", "/api/v0/mobile/nodes/n1/tools", nil, bearer(tok)) }()
	_, details := command(t, c.next())
	rid := details["request_id"].(string)
	e.do("POST", "/api/v0/commands/"+rid+"/verify", nil, n.h()).want(200)
	e.do("POST", "/api/v0/mobile/node-tool-reports/"+rid, shoppingTiles(), n.h()).want(200)
	(<-done).want(200)

	var tiles string
	if err := e.d.Read.QueryRow(`SELECT tiles FROM cc_node_board_tiles WHERE node_id = 'n1'`).Scan(&tiles); err != nil {
		t.Fatal(err)
	}
	var got []packageTile
	if err := json.Unmarshal([]byte(tiles), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ref() != "shopping.items" || got[1].ref() != "shopping.count" || got[0].Params[0].Enum[1] != "Hardware" {
		t.Fatalf("recorded %s", tiles)
	}
}

// Loading a board's catalog asks a live node with no report for one, in the background; the
// check answers at once from what is stored.
func TestPackageTilesRefreshAStaleNode(t *testing.T) {
	e := newEnv(t)
	tok := e.auth.addUser(7, boardHH, authn.RoleMember)
	n := e.createNode("n1", boardHH)
	c := e.dialNode(n)
	c.subscribe("jarvis/nodes/n1/#")

	doc := map[string]any{"name": "Kitchen", "tiles": []any{map[string]any{"tile": "shopping.items", "params": map[string]any{"list_name": "Groceries"}}}}
	r := e.do("POST", boardsBase(boardHH)+"/check", doc, bearer(tok)).want(200).json()
	if r["ok"] != false {
		t.Fatalf("before a report: %v", r)
	}
	verb, details := command(t, c.next())
	if verb != "report_tools" {
		t.Fatalf("asked %s", verb)
	}
	rid := details["request_id"].(string)
	e.do("POST", "/api/v0/commands/"+rid+"/verify", nil, n.h()).want(200)
	e.do("POST", "/api/v0/mobile/node-tool-reports/"+rid, shoppingTiles(), n.h()).want(200)
	deadline := time.Now().Add(5 * time.Second)
	for {
		r = e.do("POST", boardsBase(boardHH)+"/check", doc, bearer(tok)).want(200).json()
		if r["ok"] == true {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after the report: %v", r)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestPackageTilesInTheBoardDocument(t *testing.T) {
	e := newEnv(t)
	tok := e.auth.addUser(5, boardHH, authn.RoleMember)
	seedTileReport(t, e, "n1", boardHH, shoppingTiles())
	seedTileReport(t, e, "n-theirs", "hh-other", map[string]any{"available_commands": []any{
		map[string]any{"command_name": "theirs", "board_tiles": []any{map[string]any{"id": "t", "title": "Theirs",
			"shape": "value", "sizes": []any{"small"}, "scope": "household", "refresh_seconds": 900, "params": []any{}}}}}})

	doc := map[string]any{"name": "Kitchen", "tiles": []any{
		map[string]any{"tile": "shopping.items", "params": map[string]any{"list_name": "Hardware"}, "size": "large"},
		map[string]any{"tile": "shopping.count", "node": "n1"},
		map[string]any{"tile": "weather.forecast", "params": map[string]any{"location": "Boston"}, "size": "wide", "removed": true},
	}}
	r := e.do("POST", boardsBase(boardHH)+"/check", doc, bearer(tok)).want(200).json()
	if r["ok"] != true {
		t.Fatalf("check: %v", r)
	}
	want := `{"name":"Kitchen","visibility":"private","tiles":[` +
		`{"type":"package","size":"large","ref":"shopping.items","params":{"list_name":"Hardware"}},` +
		`{"type":"package","size":"small","ref":"shopping.count","node":"n1"},` +
		`{"type":"package","size":"wide","ref":"weather.forecast","params":{"location":"Boston"}}]}`
	if got := asJSON(t, r["board"]); got != asJSON(t, json.RawMessage(want)) {
		t.Fatalf("board:\n got %s\nwant %s", got, want)
	}
	if first := asJSON(t, r["resolved"].([]any)[0]); first != `{"command":"shopping","id":"shopping.items","name":"Shopping list","path":["tiles",0,"tile"],"type":"package"}` {
		t.Fatalf("resolved: %s", first)
	}

	// Saved and read back as a document: the same tiles; a default size is left out.
	b := e.do("POST", boardsBase(boardHH), r["board"], bearer(tok)).want(201).json()
	got := e.do("GET", boardsBase(boardHH)+"/"+b["id"].(string)+"/document", nil, bearer(tok)).want(200).json()
	if s := asJSON(t, got["tiles"]); s != asJSON(t, doc["tiles"]) {
		t.Fatalf("document tiles:\n got %s\nwant %s", s, asJSON(t, doc["tiles"]))
	}

	// The package goes away (its node reports no tiles): the document keeps the tile, removed.
	e.m.recordTileReport(context.Background(), "n1", json.RawMessage(`{"available_commands":[]}`))
	got = e.do("GET", boardsBase(boardHH)+"/"+b["id"].(string)+"/document", nil, bearer(tok)).want(200).json()
	if s := asJSON(t, got["tiles"].([]any)[1]); s != `{"node":"n1","removed":true,"size":"small","tile":"shopping.count"}` {
		t.Fatalf("after the package went: %s", s)
	}
}

func TestPackageTileCheckReportsEachProblem(t *testing.T) {
	e := newEnv(t)
	tok := e.auth.addUser(5, boardHH, authn.RoleMember)
	seedTileReport(t, e, "n1", boardHH, shoppingTiles())
	seedTileReport(t, e, "n-theirs", "hh-other", map[string]any{"available_commands": []any{
		map[string]any{"command_name": "theirs", "board_tiles": []any{map[string]any{"id": "t", "title": "Theirs",
			"shape": "value", "sizes": []any{"small"}, "scope": "household", "refresh_seconds": 900, "params": []any{}}}}}})
	doc := map[string]any{"name": "Kitchen", "tiles": []any{
		map[string]any{"tile": "shopping.itemz", "params": map[string]any{"list_name": "Groceries"}},
		map[string]any{"tile": "shopping.items"},
		map[string]any{"tile": "shopping.items", "params": map[string]any{"list_name": "Groceris", "limt": 3}},
		map[string]any{"tile": "shopping.items", "params": map[string]any{"list_name": "Groceries", "limit": 2.5}, "size": "small"},
		map[string]any{"tile": "shopping.items", "params": "Groceries"},
		map[string]any{"tile": "shopping.items", "device": "Lamp"},
		map[string]any{"tile": "theirs.t"},
		map[string]any{"tile": "shopping.count", "colour": "red"},
	}}
	r := e.do("POST", boardsBase(boardHH)+"/check", doc, bearer(tok)).want(200).json()
	got := map[string]string{}
	for _, x := range r["errors"].([]any) {
		is := x.(map[string]any)
		got[asJSON(t, is["path"])] = is["message"].(string)
	}
	want := map[string]string{
		`["tiles",0,"tile"]`:               `no tile "shopping.itemz" (did you mean shopping.items?)`,
		`["tiles",1,"params"]`:             `Shopping list needs "list_name"`,
		`["tiles",2,"params","list_name"]`: "list_name is one of Groceries, Hardware (did you mean Groceries?)",
		`["tiles",2,"params","limt"]`:      `Shopping list has no param "limt" (did you mean limit?)`,
		`["tiles",3,"params","limit"]`:     "limit is a whole number",
		`["tiles",3,"size"]`:               "Shopping list tiles are wide or large",
		`["tiles",4,"params"]`:             "params is an object",
		`["tiles",5]`:                      "a tile is one thing: tile or device, not both",
		`["tiles",6,"tile"]`:               `no tile "theirs.t"`,
		`["tiles",7,"colour"]`:             `unknown key "colour"`,
	}
	for path, msg := range want {
		if got[path] != msg {
			t.Errorf("%s: got %q, want %q", path, got[path], msg)
		}
	}
	if len(got) != len(want) {
		t.Errorf("errors: %v", got)
	}
}

func TestPackageTilesSavedThroughTheBoardsAPI(t *testing.T) {
	e := newEnv(t)
	tok := e.auth.addUser(5, boardHH, authn.RoleMember)
	save := func(tile map[string]any) *resp {
		return e.do("POST", boardsBase(boardHH), map[string]any{"name": "B", "tiles": []any{tile}}, bearer(tok))
	}
	r := save(map[string]any{"type": "package", "size": "large", "ref": "weather.forecast", "params": map[string]any{"location": "Boston"}}).want(201).json()
	if s := asJSON(t, r["tiles"]); s != `[{"params":{"location":"Boston"},"ref":"weather.forecast","size":"large","type":"package"}]` {
		t.Fatalf("saved %s", s)
	}
	save(map[string]any{"type": "package", "size": "wide", "ref": "forecast"}).want(400)
	save(map[string]any{"type": "package", "size": "full", "ref": "weather.forecast"}).want(400)
	save(map[string]any{"type": "package", "size": "wide", "ref": "w.f", "params": map[string]any{"x": strings.Repeat("a", 3000)}}).want(400)
	// Only package tiles keep params.
	r = save(map[string]any{"type": "device", "size": "small", "ref": "d-1", "params": map[string]any{"x": 1}}).want(201).json()
	if s := asJSON(t, r["tiles"]); s != `[{"ref":"d-1","size":"small","type":"device"}]` {
		t.Fatalf("device kept params: %s", s)
	}
	// Favorites holds devices, routines and scenes only.
	e.do("PUT", boardsBase(boardHH)+"/favorites", map[string]any{"tiles": []any{
		map[string]any{"type": "package", "size": "small", "ref": "shopping.count"}}}, bearer(tok)).want(400)
}

func TestPackageTilesInTheBuilderPrompt(t *testing.T) {
	c := &boardCatalog{}
	raw, _ := json.Marshal(shoppingTiles())
	c.tiles, _ = tileReportTiles(raw)
	got := strings.Join(c.packagePrompt(), "\n")
	want := "shopping.items: Shopping list (list; sizes wide, large; params: list_name = Groceries | Hardware (required), limit). What's on a list\n" +
		"shopping.count: Items to buy (value; sizes small, wide)"
	if got != want {
		t.Fatalf("prompt:\n%s\nwant\n%s", got, want)
	}
}

// A chart tile (docs/CHART-TILES.md) is kept wide or large, never small (C8).
func TestPackageTileChartShape(t *testing.T) {
	tile := packageTile{Command: "weather", ID: "hourly", Title: "Hourly", Shape: "chart", Sizes: []string{"wide", "large"}, Scope: "household", Refresh: 900}
	if !tile.valid() {
		t.Fatal("a wide or large chart tile is refused")
	}
	tile.Sizes = []string{"small"}
	if tile.valid() {
		t.Fatal("a small chart tile is kept")
	}
}

// A finished install asks the node for its tiles at once, though its last report is still fresh:
// a tile the package just added is on offer before that report goes stale.
func TestPackageTilesRefreshAfterAnInstall(t *testing.T) {
	e := newEnv(t)
	enablePantry(t, e, boardHH, true)
	tok := e.auth.addUser(7, boardHH, authn.RoleMember)
	n := e.createNode("n1", boardHH)
	c := e.dialNode(n)
	c.subscribe("jarvis/nodes/n1/#")
	raw, _ := json.Marshal(map[string]any{"available_commands": []any{}})
	e.m.recordTileReport(context.Background(), "n1", raw) // fresh, and without the shopping tiles

	const base = "/api/v0/nodes/n1/package-install"
	rid := e.do("POST", base, map[string]any{"command_name": "shopping", "github_repo_url": "https://example.com/r.git", "git_tag": "abc123"},
		bearer(tok)).want(201).json()["id"].(string)
	if pk := c.next(); pk.TopicName != "jarvis/nodes/n1/package-install" {
		t.Fatal(pk.TopicName)
	}
	e.do("POST", base+"/"+rid+"/results", map[string]any{"success": true}, n.h()).want(200)

	verb, details := command(t, c.next())
	if verb != "report_tools" {
		t.Fatalf("after the install: %s", verb)
	}
	rep := details["request_id"].(string)
	e.do("POST", "/api/v0/commands/"+rep+"/verify", nil, n.h()).want(200)
	e.do("POST", "/api/v0/mobile/node-tool-reports/"+rep, shoppingTiles(), n.h()).want(200)
	e.m.tasks.settle()
	doc := map[string]any{"name": "Kitchen", "tiles": []any{map[string]any{"tile": "shopping.items", "params": map[string]any{"list_name": "Groceries"}}}}
	if r := e.do("POST", boardsBase(boardHH)+"/check", doc, bearer(tok)).want(200).json(); r["ok"] != true {
		t.Fatalf("after the report: %v", r)
	}
}
