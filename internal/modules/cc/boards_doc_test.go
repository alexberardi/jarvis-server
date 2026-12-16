package cc

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// seedBoardCatalog gives boardHH two rooms, devices (two Lamps in different rooms), a scene, a
// camera and a routine; another household has a device of its own.
func seedBoardCatalog(t *testing.T, e *env) {
	t.Helper()
	for _, q := range []string{
		`INSERT INTO cc_rooms (id, household_id, name, normalized_name) VALUES ('rm-bed', 'hh-boards', 'Bedroom', 'bedroom'), ('rm-off', 'hh-boards', 'Office', 'office')`,
		`INSERT INTO cc_devices (id, household_id, room_id, entity_id, name, domain) VALUES
			('d-lamp-bed', 'hh-boards', 'rm-bed', 'light.bed_lamp', 'Lamp', 'light'),
			('d-lamp-off', 'hh-boards', 'rm-off', 'light.office_lamp', 'Lamp', 'light'),
			('d-fan', 'hh-boards', 'rm-bed', 'fan.ceiling', 'Ceiling fan', 'fan'),
			('d-movie', 'hh-boards', NULL, 'scene.movie', 'Movie time', 'scene'),
			('d-cam', 'hh-boards', NULL, 'camera.nursery', 'Nursery', 'camera'),
			('d-old', 'hh-boards', NULL, 'light.old', 'Old lamp', 'light')`,
		`UPDATE cc_devices SET is_active = 0 WHERE id = 'd-old'`,
		`INSERT INTO cc_devices (id, household_id, entity_id, name, domain) VALUES ('d-theirs', 'hh-other', 'light.theirs', 'Porch', 'light')`,
		`INSERT INTO cc_routines (id, household_id, slug, name) VALUES ('rt-night', 'hh-boards', 'good-night', 'Good night')`,
	} {
		if _, err := e.d.Write.ExecContext(context.Background(), q); err != nil {
			t.Fatal(q, err)
		}
	}
}

// asJSON is v as JSON with object keys sorted, so a string literal can be compared to it.
func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var norm any
	if err := json.Unmarshal(b, &norm); err != nil {
		t.Fatal(err)
	}
	b, err = json.Marshal(norm)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestBoardCheckResolvesNamesToIDs(t *testing.T) {
	e := newEnv(t)
	tok := e.auth.addUser(5, boardHH, authn.RoleMember)
	seedBoardCatalog(t, e)
	doc := map[string]any{"name": " Bedtime ", "visibility": "household", "tiles": []any{
		map[string]any{"heading": "Bedroom"},
		map[string]any{"device": "lamp", "room": "bedroom"},
		map[string]any{"device": "Ceiling fan"},
		map[string]any{"routine": "Good night", "size": "wide"},
		map[string]any{"camera": "Nursery", "size": "large"},
		map[string]any{"scene": "Movie time"},
		map[string]any{"room": "Bedroom"},
		map[string]any{"now_playing": true},
		map[string]any{"device": "d-fan"}, // a raw id
		map[string]any{"device": "dev_gone", "removed": true},
	}}
	r := e.do("POST", boardsBase(boardHH)+"/check", doc, bearer(tok)).want(200).json()
	if r["ok"] != true || len(r["errors"].([]any)) != 0 {
		t.Fatalf("check: %v", r)
	}
	want := `{"name":"Bedtime","visibility":"household","tiles":[` +
		`{"type":"heading","size":"full","text":"Bedroom"},{"type":"device","size":"small","ref":"d-lamp-bed"},` +
		`{"type":"device","size":"small","ref":"d-fan"},{"type":"routine","size":"wide","ref":"rt-night"},` +
		`{"type":"camera","size":"large","ref":"d-cam"},{"type":"scene","size":"small","ref":"d-movie"},` +
		`{"type":"room","size":"small","ref":"rm-bed"},{"type":"now_playing","size":"wide"},` +
		`{"type":"device","size":"small","ref":"d-fan"},{"type":"device","size":"small","ref":"dev_gone"}]}`
	if got := asJSON(t, r["board"]); got != asJSON(t, json.RawMessage(want)) {
		t.Fatalf("board:\n got %s\nwant %s", got, want)
	}
	// Hover: what each name points at.
	first := r["resolved"].([]any)[0].(map[string]any)
	if asJSON(t, first) != `{"id":"d-lamp-bed","name":"Lamp","path":["tiles",1,"device"],"room":"Bedroom","type":"device"}` {
		t.Fatalf("resolved: %v", first)
	}
	// The checked board saves as it is through the boards API.
	e.do("POST", boardsBase(boardHH), r["board"], bearer(tok)).want(201)
}

func TestBoardCheckReportsEachProblemAtItsPath(t *testing.T) {
	e := newEnv(t)
	tok := e.auth.addUser(5, boardHH, authn.RoleMember)
	seedBoardCatalog(t, e)
	doc := map[string]any{"name": "", "visibility": "everyone", "colour": "blue", "tiles": []any{
		map[string]any{"device": "Lamp"},
		map[string]any{"device": "Ceiling fann"},
		map[string]any{"camera": "Nursery", "size": "small"},
		map[string]any{"device": "Ceiling fan", "sise": "wide"},
		map[string]any{"routine": "Good night", "room": "Bedroom"},
		map[string]any{"device": "Lamp", "scene": "Movie time"},
		map[string]any{"device": "Porch"},    // another household's
		map[string]any{"device": "d-theirs"}, // nor by its id
		map[string]any{"device": "Old lamp"}, // inactive
		map[string]any{"camera": "Movie time"},
		"Lamp",
		map[string]any{"now_playing": "yes"},
	}}
	r := e.do("POST", boardsBase(boardHH)+"/check", doc, bearer(tok)).want(200).json()
	if r["ok"] != false || r["board"] != nil {
		t.Fatalf("check: %v", r)
	}
	got := map[string]string{}
	for _, x := range r["errors"].([]any) {
		is := x.(map[string]any)
		got[asJSON(t, is["path"])] = is["message"].(string)
	}
	want := map[string]string{
		`["name"]`:                   "a board name is 1 to 60 characters",
		`["visibility"]`:             `visibility is "private" or "household"`,
		`["colour"]`:                 `unknown key "colour": a board has name, visibility and tiles`,
		`["tiles",0,"device"]`:       "Lamp is in Bedroom and Office: add a room",
		`["tiles",1,"device"]`:       `no device called "Ceiling fann" (did you mean Ceiling fan?)`,
		`["tiles",2,"size"]`:         "camera tiles are wide or large",
		`["tiles",3,"sise"]`:         `unknown key "sise"`,
		`["tiles",4,"room"]`:         `"room" only says which room a device, scene or camera is in`,
		`["tiles",5]`:                "a tile is one thing: device or scene, not both",
		`["tiles",6,"device"]`:       `no device called "Porch"`,
		`["tiles",7,"device"]`:       `no device called "d-theirs"`,
		`["tiles",8,"device"]`:       `no device called "Old lamp"`,
		`["tiles",9,"camera"]`:       `no camera called "Movie time"`,
		`["tiles",10]`:               `a tile is an object, like {"device": "Lamp"}`,
		`["tiles",11,"now_playing"]`: `now playing is {"now_playing": true}`,
	}
	for p, msg := range want {
		if got[p] != msg {
			t.Errorf("%s: got %q, want %q", p, got[p], msg)
		}
	}
	if len(got) != len(want) {
		t.Errorf("errors: %v", got)
	}
	e.do("POST", boardsBase(boardHH)+"/check", []any{1}, bearer(tok)).want(400)
}

func TestBoardDocumentNamesTodaysItems(t *testing.T) {
	e := newEnv(t)
	tok := e.auth.addUser(5, boardHH, authn.RoleMember)
	other := e.auth.addUser(6, boardHH, authn.RoleMember)
	seedBoardCatalog(t, e)
	tiles := []any{
		map[string]any{"type": "heading", "size": "full", "text": "Bedroom"},
		map[string]any{"type": "device", "size": "small", "ref": "d-lamp-bed"},
		map[string]any{"type": "device", "size": "wide", "ref": "d-fan"},
		map[string]any{"type": "camera", "size": "wide", "ref": "d-cam"},
		map[string]any{"type": "routine", "size": "small", "ref": "rt-night"},
		map[string]any{"type": "room", "size": "small", "ref": "rm-off"},
		map[string]any{"type": "now_playing", "size": "wide"},
		map[string]any{"type": "device", "size": "small", "ref": "d-gone"},
	}
	b := e.do("POST", boardsBase(boardHH), map[string]any{"name": "Bedtime", "visibility": "private", "tiles": tiles}, bearer(tok)).want(201).json()
	id := b["id"].(string)
	// A rename after saving shows in the document: the board stores ids.
	if _, err := e.d.Write.ExecContext(context.Background(), `UPDATE cc_devices SET name = 'Big fan' WHERE id = 'd-fan'`); err != nil {
		t.Fatal(err)
	}
	doc := e.do("GET", boardsBase(boardHH)+"/"+id+"/document", nil, bearer(tok)).want(200).json()
	want := `{"name":"Bedtime","tiles":[{"heading":"Bedroom"},{"device":"Lamp","room":"Bedroom"},{"device":"Big fan","size":"wide"},` +
		`{"camera":"Nursery"},{"routine":"Good night"},{"room":"Office"},{"now_playing":true},{"device":"d-gone","removed":true}],"visibility":"private"}`
	if got := asJSON(t, doc); got != asJSON(t, json.RawMessage(want)) {
		t.Fatalf("document:\n got %s\nwant %s", got, want)
	}
	// The document checks back to the same board.
	r := e.do("POST", boardsBase(boardHH)+"/check", doc, bearer(tok)).want(200).json()
	if r["ok"] != true || asJSON(t, r["board"].(map[string]any)["tiles"]) != asJSON(t, tiles) {
		t.Fatalf("round trip: %v", r)
	}
	// Someone who can't see the board gets no document.
	e.do("GET", boardsBase(boardHH)+"/"+id+"/document", nil, bearer(other)).want(404)
	e.do("GET", boardsBase(boardHH)+"/nope/document", nil, bearer(tok)).want(404)
}

// Q22: a tile can be renamed on its board; the title round-trips through the API and the JSON.
func TestBoardTileTitles(t *testing.T) {
	e := newEnv(t)
	tok := e.auth.addUser(5, boardHH, authn.RoleMember)
	seedBoardCatalog(t, e)
	tiles := []any{
		map[string]any{"type": "device", "size": "small", "ref": "d-lamp-bed", "title": "  Kids' lamp "},
		map[string]any{"type": "heading", "size": "full", "text": "Upstairs", "title": "dropped"},
		map[string]any{"type": "device", "size": "small", "ref": "d-fan", "title": ""},
		map[string]any{"type": "now_playing", "size": "wide", "title": "dropped"},
	}
	b := e.do("POST", boardsBase(boardHH), map[string]any{"name": "Kids", "tiles": tiles}, bearer(tok)).want(201).json()
	want := `[{"type":"device","size":"small","ref":"d-lamp-bed","title":"Kids' lamp"},` +
		`{"type":"heading","size":"full","text":"Upstairs"},{"type":"device","size":"small","ref":"d-fan"},{"type":"now_playing","size":"wide"}]`
	if got := asJSON(t, b["tiles"]); got != asJSON(t, json.RawMessage(want)) {
		t.Fatalf("stored:\n got %s\nwant %s", got, want)
	}
	long := map[string]any{"type": "device", "size": "small", "ref": "d-fan", "title": strings.Repeat("x", 61)}
	e.do("POST", boardsBase(boardHH), map[string]any{"name": "K", "tiles": []any{long}}, bearer(tok)).want(400)

	doc := e.do("GET", boardsBase(boardHH)+"/"+b["id"].(string)+"/document", nil, bearer(tok)).want(200).json()
	if got := asJSON(t, doc["tiles"]); got != asJSON(t, json.RawMessage(
		`[{"device":"Lamp","room":"Bedroom","title":"Kids' lamp"},{"heading":"Upstairs"},{"device":"Ceiling fan"},{"now_playing":true}]`)) {
		t.Fatalf("document: %s", got)
	}
	r := e.do("POST", boardsBase(boardHH)+"/check", map[string]any{"name": "Kids", "tiles": []any{
		map[string]any{"tile": "weather.forecast", "removed": true, "size": "wide", "title": "Miami"},
		map[string]any{"heading": "Upstairs", "title": "No"},
		map[string]any{"device": "Ceiling fan", "title": 3},
		map[string]any{"now_playing": true, "title": "Music"},
	}}, bearer(tok)).want(200).json()
	if got := asJSON(t, r["errors"]); got != asJSON(t, json.RawMessage(`[`+
		`{"message":"a heading is its own text; it has no \"title\"","path":["tiles",1,"title"]},`+
		`{"message":"\"title\" renames the tile on this board: text of up to 60 characters","path":["tiles",2,"title"]},`+
		`{"message":"now playing shows what's playing; it has no \"title\"","path":["tiles",3,"title"]}]`)) {
		t.Fatalf("errors: %s", got)
	}
	// A package tile takes a title too.
	r = e.do("POST", boardsBase(boardHH)+"/check", map[string]any{"name": "Kids", "tiles": []any{
		map[string]any{"tile": "weather.forecast", "removed": true, "size": "wide", "title": "Miami"},
	}}, bearer(tok)).want(200).json()
	if r["ok"] != true || r["board"].(map[string]any)["tiles"].([]any)[0].(map[string]any)["title"] != "Miami" {
		t.Fatalf("package tile: %v", r)
	}
}
