package cc

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// tileEnv is a member, a live node n1 offering the shopping tiles and answering tile data
// requests, and a board with the shopping list, the personal count and a device tile.
type tileEnv struct {
	*env
	tok   string
	n1    testNode
	node  *fakeDataNode
	board string
}

func newTileEnv(t *testing.T) *tileEnv {
	e := newEnv(t)
	te := &tileEnv{env: e, tok: e.auth.addUser(7, boardHH, authn.RoleMember)}
	te.n1 = e.createNode("n1", boardHH)
	te.node = e.respondingNode(te.n1, "tiles")
	raw, _ := json.Marshal(shoppingTiles())
	e.m.recordTileReport(context.Background(), "n1", raw)
	te.online()
	b := e.do("POST", boardsBase(boardHH), map[string]any{"name": "Kitchen", "visibility": "household", "tiles": []any{
		map[string]any{"type": "device", "size": "small", "ref": "d1"},
		map[string]any{"type": "package", "size": "wide", "ref": "shopping.items", "params": map[string]any{"list_name": "Groceries"}},
		map[string]any{"type": "package", "size": "small", "ref": "shopping.count"},
	}}, bearer(te.tok)).want(201).json()
	te.board = b["id"].(string)
	return te
}

// freshReports stamps every node's tile report as just sent: after a clock jump jarvisd would
// otherwise ask for a new report_tools, which the fake node never answers, and settle would
// wait out tileReportWait (10 s) for each look.
func (e *env) freshReports() {
	if _, err := e.d.Write.Exec(`UPDATE cc_node_board_tiles SET reported_at = ?`, dbTime(e.clock())); err != nil {
		e.t.Fatal(err)
	}
}

func (te *tileEnv) online() {
	if _, err := te.d.Write.Exec(`UPDATE cc_nodes SET last_seen = ?, contacted = 1`, dbTime(te.now)); err != nil {
		te.t.Fatal(err)
	}
}

// get is the board's tile data by ref, after the fetches it started have finished.
func (te *tileEnv) get(tok string) map[string]map[string]any {
	te.t.Helper()
	r := te.do("GET", boardsBase(boardHH)+"/"+te.board+"/tile-data", nil, bearer(tok)).want(200).json()
	te.m.tasks.settle()
	out := map[string]map[string]any{}
	for _, x := range r["tiles"].([]any) {
		v := x.(map[string]any)
		out[v["ref"].(string)] = v
	}
	return out
}

func listAnswer(title string) map[string]any {
	return map[string]any{"ok": true, "data": map[string]any{"shape": "list", "rows": []any{map[string]any{"title": title}}, "buttons": []any{}}}
}

// The first look starts the fetches; the next returns the data, cached, and asks again only
// once the tile's refresh time has passed.
func TestTileDataFetchedAndCached(t *testing.T) {
	te := newTileEnv(t)
	te.node.set(func(_ string, p map[string]any) any {
		if p["tile_id"] == "count" {
			return map[string]any{"ok": true, "data": map[string]any{"shape": "value", "value": "3", "buttons": []any{}}}
		}
		return listAnswer("Milk")
	})

	first := te.get(te.tok)
	if len(first) != 2 || first["shopping.items"]["state"] != tileLoading || first["shopping.items"]["index"] != float64(1) {
		t.Fatalf("first look: %v", first)
	}
	if te.node.count() != 2 {
		t.Fatalf("fetches: %d", te.node.count())
	}
	got := te.get(te.tok)
	items := got["shopping.items"]
	if items["state"] != tileReady || items["data"].(map[string]any)["rows"].([]any)[0].(map[string]any)["title"] != "Milk" ||
		items["title"] != "Shopping list" || items["shape"] != "list" || items["as_of"] == nil || items["node_id"] != "n1" ||
		len(items["sizes"].([]any)) != 2 {
		t.Fatalf("cached: %v", items)
	}
	if te.node.count() != 2 {
		t.Fatalf("a fresh entry was fetched again: %d", te.node.count())
	}

	te.node.set(func(string, map[string]any) any { return listAnswer("Eggs") })
	te.advance(301 * time.Second) // the list refreshes every 300 s, the count every 900 s
	te.online()
	te.get(te.tok)
	if te.node.count() != 3 {
		t.Fatalf("after its refresh time: %d fetches", te.node.count())
	}
	_, p := te.node.last()
	if p["tile_id"] != "items" || p["params"].(map[string]any)["list_name"] != "Groceries" || p["user_id"] != nil {
		t.Fatalf("household tile asked with %v", p)
	}
	if rows := te.get(te.tok)["shopping.items"]["data"].(map[string]any)["rows"].([]any); rows[0].(map[string]any)["title"] != "Eggs" {
		t.Fatalf("refreshed: %v", rows)
	}
}

// A personal tile is asked for and cached per viewer: one member never sees another's (P2).
func TestTileDataPersonalPerViewer(t *testing.T) {
	te := newTileEnv(t)
	other := te.auth.addUser(8, boardHH, authn.RoleMember)
	te.node.set(func(_ string, p map[string]any) any {
		if p["tile_id"] != "count" {
			return listAnswer("Milk")
		}
		uid, _ := p["user_id"].(float64)
		return map[string]any{"ok": true, "data": map[string]any{"shape": "value", "value": map[float64]string{7: "3", 8: "9"}[uid], "buttons": []any{}}}
	})
	te.get(te.tok)
	te.get(other)
	mine := te.get(te.tok)["shopping.count"]["data"].(map[string]any)["value"]
	theirs := te.get(other)["shopping.count"]["data"].(map[string]any)["value"]
	if mine != "3" || theirs != "9" {
		t.Fatalf("member 7 sees %v, member 8 sees %v", mine, theirs)
	}
}

// No node online: the last data, as of when it was fetched, and the node it came from; a node
// with no answer is not asked again for a minute (P5).
func TestTileDataOffline(t *testing.T) {
	te := newTileEnv(t)
	te.node.set(func(string, map[string]any) any { return listAnswer("Milk") })
	te.get(te.tok)
	te.advance(time.Hour)
	te.freshReports()
	got := te.get(te.tok)["shopping.items"]
	if got["state"] != tileOffline || got["node_name"] != "kitchen" || got["data"] == nil || got["as_of"] == nil {
		t.Fatalf("offline: %v", got)
	}

	te.online()
	te.node.set(func(string, map[string]any) any { return []byte("garbled") }) // online, no usable answer
	before := te.node.count()
	te.get(te.tok)
	te.get(te.tok)
	if n := te.node.count() - before; n != 2 { // one each for the list and the count, once
		t.Fatalf("asked %d times", n)
	}
}

// A package gone from every node is "not installed"; a tile its package dropped, params that no
// longer fit and tile_data failing are errors (P8).
func TestTileDataErrors(t *testing.T) {
	te := newTileEnv(t)
	te.node.set(func(_ string, p map[string]any) any {
		return map[string]any{"ok": false, "code": "failed", "error": "list service is down"}
	})
	te.get(te.tok)
	if got := te.get(te.tok)["shopping.items"]; got["state"] != tileError || got["error"] != "list service is down" {
		t.Fatalf("failed: %v", got)
	}

	// An update drops the count tile and the Groceries choice.
	rep := shoppingTiles()
	cmd := rep["available_commands"].([]any)[0].(map[string]any)
	cmd["board_tiles"] = cmd["board_tiles"].([]any)[:1]
	cmd["board_tiles"].([]any)[0].(map[string]any)["params"].([]any)[0].(map[string]any)["enum_values"] = []any{"Hardware"}
	raw, _ := json.Marshal(rep)
	te.m.recordTileReport(context.Background(), "n1", raw)
	got := te.get(te.tok)
	if got["shopping.count"]["state"] != tileError || got["shopping.items"]["state"] != tileError ||
		got["shopping.items"]["error"] != "list_name is one of Hardware" {
		t.Fatalf("after the update: %v", got)
	}

	raw, _ = json.Marshal(map[string]any{"available_commands": []any{}})
	te.m.recordTileReport(context.Background(), "n1", raw)
	if got := te.get(te.tok)["shopping.items"]; got["state"] != tileNotInstalled || got["command"] != "shopping" {
		t.Fatalf("uninstalled: %v", got)
	}
}

// A countdown that has reached zero is asked again before its refresh time ("Dryer done", P5).
func TestTileDataCountdownRefreshes(t *testing.T) {
	te := newTileEnv(t)
	ends := te.now.Add(2 * time.Minute).Format(time.RFC3339)
	te.node.set(func(string, map[string]any) any {
		return map[string]any{"ok": true, "data": map[string]any{"shape": "status", "title": "Dryer", "status": "Drying", "ends_at": ends, "buttons": []any{}}}
	})
	te.get(te.tok)
	te.get(te.tok)
	before := te.node.count()
	te.advance(3 * time.Minute)
	te.online()
	te.get(te.tok)
	if te.node.count() != before+2 { // both tiles counted down; neither's refresh time has passed
		t.Fatalf("countdown at zero: %d fetches, was %d", te.node.count(), before)
	}
}

// Only a member who can see the board gets its tiles' data.
func TestTileDataAccess(t *testing.T) {
	te := newTileEnv(t)
	te.node.set(func(string, map[string]any) any { return listAnswer("Milk") })
	outsider := te.auth.addUser(9, "hh-other", authn.RoleMember)
	te.do("GET", boardsBase(boardHH)+"/"+te.board+"/tile-data", nil, bearer(outsider)).want(403)
	other := te.auth.addUser(8, boardHH, authn.RoleMember)
	priv := te.do("POST", boardsBase(boardHH), map[string]any{"name": "Mine", "tiles": []any{
		map[string]any{"type": "package", "size": "wide", "ref": "shopping.items", "params": map[string]any{"list_name": "Groceries"}},
	}}, bearer(te.tok)).want(201).json()["id"].(string)
	te.do("GET", boardsBase(boardHH)+"/"+priv+"/tile-data", nil, bearer(other)).want(404)
	if te.node.count() != 0 {
		t.Fatalf("a refused look fetched %d", te.node.count())
	}
}

// A callback of the tile's command run on a node (a button tap) makes its tiles due at once (P1).
func TestTileDataRefreshesAfterACallback(t *testing.T) {
	te := newTileEnv(t)
	te.node.set(func(string, map[string]any) any { return listAnswer("Milk") })
	te.get(te.tok)
	te.get(te.tok)
	before := te.node.count()

	id := te.do("POST", "/api/v0/callbacks", map[string]any{"command_name": "shopping", "callback_name": "check_off",
		"data": map[string]any{"item": "Milk"}, "target_node_id": "n1", "navigation_type": "stack"}, bearer(te.tok)).want(201).json()["id"].(string)
	te.get(te.tok)
	if te.node.count() != before {
		t.Fatalf("refreshed before the callback finished: %d", te.node.count()-before)
	}
	te.node.set(func(string, map[string]any) any { return listAnswer("Eggs") })
	te.advance(time.Second)
	te.online()
	te.do("POST", "/api/v0/callbacks/"+id+"/result", map[string]any{"success": true}, te.n1.h()).want(200)
	te.get(te.tok)
	if te.node.count() != before+2 { // the list and the count, both shopping's
		t.Fatalf("after the callback: %d fetches", te.node.count()-before)
	}
	if rows := te.get(te.tok)["shopping.items"]["data"].(map[string]any)["rows"].([]any); rows[0].(map[string]any)["title"] != "Eggs" {
		t.Fatalf("after the tap: %v", rows)
	}
	if te.node.count() != before+2 {
		t.Fatalf("asked again after the refresh: %d", te.node.count()-before)
	}
}

// A per-node tile (a built-in's, B2) reads one node: its own, else the primary when it offers the
// tile, else the oldest that does; never another node's data when that one is down, and its
// node must be in the household.
func TestTileDataPerNode(t *testing.T) {
	e := newEnv(t)
	tok := e.auth.addUser(7, boardHH, authn.RoleMember)
	report := func(node string) {
		raw, _ := json.Marshal(map[string]any{"available_commands": []any{map[string]any{"command_name": "shopping_list",
			"board_tiles": []any{map[string]any{"id": "items", "title": "Shopping list", "shape": "list", "sizes": []any{"wide", "large"},
				"scope": "household", "refresh_seconds": 120, "params": []any{}, "per_node": true}}}}})
		e.m.recordTileReport(context.Background(), node, raw)
	}
	nodes := map[string]*fakeDataNode{}
	for _, id := range []string{"n1", "n2"} {
		n := e.createNode(id, boardHH)
		nodes[id] = e.respondingNode(n, "tiles")
		nodes[id].set(func(string, map[string]any) any { return listAnswer("from " + id) })
		report(id)
	}
	e.createNode("x1", "hh-other")
	online := func() {
		if _, err := e.d.Write.Exec(`UPDATE cc_nodes SET last_seen = ?, contacted = 1`, dbTime(e.now)); err != nil {
			t.Fatal(err)
		}
	}
	online()

	tile := func(node string) map[string]any {
		t := map[string]any{"type": "package", "size": "wide", "ref": "shopping_list.items"}
		if node != "" {
			t["node"] = node
		}
		return t
	}
	if r := e.do("POST", boardsBase(boardHH), map[string]any{"name": "K", "tiles": []any{tile("x1")}}, bearer(tok)).want(400).json(); r["details"].([]any)[0] != "body -> tiles -> 0: no such node in this household" {
		t.Fatalf("another household's node: %v", r)
	}
	b := e.do("POST", boardsBase(boardHH), map[string]any{"name": "K", "tiles": []any{tile(""), tile("n2")}}, bearer(tok)).want(201).json()
	if b["tiles"].([]any)[1].(map[string]any)["node"] != "n2" {
		t.Fatalf("node not kept: %v", b["tiles"])
	}
	get := func() []map[string]any {
		t.Helper()
		r := e.do("GET", boardsBase(boardHH)+"/"+b["id"].(string)+"/tile-data", nil, bearer(tok)).want(200).json()
		e.m.tasks.settle()
		var out []map[string]any
		for _, x := range r["tiles"].([]any) {
			out = append(out, x.(map[string]any))
		}
		return out
	}
	rows := func(v map[string]any) any {
		d, _ := v["data"].(map[string]any)
		if d == nil {
			return nil
		}
		return d["rows"].([]any)[0].(map[string]any)["title"]
	}

	get()
	got := get()
	if got[0]["node"] != "n1" || rows(got[0]) != "from n1" || got[1]["node"] != "n2" || rows(got[1]) != "from n2" || got[0]["per_node"] != true {
		t.Fatalf("no primary: %v", got)
	}
	if fmt.Sprint(got[0]["nodes"]) != "[n1 n2]" {
		t.Fatalf("offering nodes: %v", got[0]["nodes"])
	}
	e.m.settings.Set(context.Background(), settingPrimaryNode, "n2", scopeHN(boardHH, ""))
	get()
	if got = get(); got[0]["node"] != "n2" || rows(got[0]) != "from n2" {
		t.Fatalf("primary n2: %v", got[0])
	}

	// n2 down, n1 up: n2's tiles stay n2's, offline with its last data.
	e.advance(time.Hour)
	e.freshReports()
	if _, err := e.d.Write.Exec(`UPDATE cc_nodes SET last_seen = ? WHERE node_id = 'n1'`, dbTime(e.now)); err != nil {
		t.Fatal(err)
	}
	before := nodes["n1"].count()
	got = get()
	if got[1]["state"] != tileOffline || rows(got[1]) != "from n2" || got[1]["node_name"] != "kitchen" || nodes["n1"].count() != before {
		t.Fatalf("n2 down: %v, n1 asked %d times", got[1], nodes["n1"].count()-before)
	}
}

// A node saying its commands' tiles changed (P9) fetches the entries someone is looking at at
// once, only in its own household; one nobody has looked at lately waits for the next look.
func TestTilesChangedFetchesWhatSomeoneSees(t *testing.T) {
	te := newTileEnv(t)
	te.node.set(func(string, map[string]any) any { return listAnswer("Milk") })
	te.get(te.tok)
	te.get(te.tok)
	before := te.node.count()
	changed := func(n testNode, body any) {
		t.Helper()
		te.do("POST", "/api/v0/node/tiles-changed", body, n.h()).want(204)
		te.m.tasks.settle()
	}

	other := te.createNode("x1", "hh-other")
	te.online()
	te.do("POST", "/api/v0/node/tiles-changed", map[string]any{"commands": []any{"shopping"}}, other.h()).want(204)
	te.do("POST", "/api/v0/node/tiles-changed", map[string]any{"commands": []any{"weather"}}, te.n1.h()).want(204)
	te.m.tasks.settle()
	if te.node.count() != before {
		t.Fatalf("another household's node or another command fetched: %d", te.node.count()-before)
	}

	te.node.set(func(string, map[string]any) any { return listAnswer("Eggs") })
	te.advance(time.Second)
	te.online()
	changed(te.n1, map[string]any{"commands": []any{"shopping"}})
	if te.node.count() != before+2 { // the list and the count, before anyone asks again
		t.Fatalf("after tiles-changed: %d fetches", te.node.count()-before)
	}
	if rows := te.get(te.tok)["shopping.items"]["data"].(map[string]any)["rows"].([]any); rows[0].(map[string]any)["title"] != "Eggs" {
		t.Fatalf("after the change: %v", rows)
	}

	// Nobody looking for a while: not fetched now, but due on the next look.
	te.advance(3 * time.Minute)
	te.online()
	before = te.node.count()
	changed(te.n1, map[string]any{"commands": []any{"shopping"}})
	if te.node.count() != before {
		t.Fatalf("fetched with nobody looking: %d", te.node.count()-before)
	}
	te.get(te.tok)
	if te.node.count() != before+2 {
		t.Fatalf("not due on the next look: %d", te.node.count()-before)
	}

	te.do("POST", "/api/v0/node/tiles-changed", map[string]any{"commands": "shopping"}, te.n1.h()).want(400)
	many := make([]any, 51)
	for i := range many {
		many[i] = "c"
	}
	te.do("POST", "/api/v0/node/tiles-changed", map[string]any{"commands": many}, te.n1.h()).want(400)
	te.do("POST", "/api/v0/node/tiles-changed", map[string]any{"commands": []any{"shopping"}}, nil).want(400) // no node key, as every /node route
}

// A risky command's tile says so, so the apps ask before running its buttons (P1); others don't.
func TestTileDataSaysRisky(t *testing.T) {
	te := newTileEnv(t)
	te.node.set(func(string, map[string]any) any { return listAnswer("Milk") }) // an unanswered fetch waits out tileDataWait
	got := te.get(te.tok)
	if _, has := got["shopping.items"]["risky"]; has {
		t.Fatalf("not risky: %v", got["shopping.items"])
	}
	rep := shoppingTiles()
	rep["available_commands"].([]any)[0].(map[string]any)["is_risky"] = true
	raw, _ := json.Marshal(rep)
	te.m.recordTileReport(context.Background(), "n1", raw)
	if got = te.get(te.tok); got["shopping.items"]["risky"] != true || got["shopping.count"]["risky"] != true {
		t.Fatalf("risky: %v", got)
	}
}
