package cc

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// A board as text (docs/BOARDS.md Q16–Q20), for the web's JSON tab and the board builder. The
// document names things and the server stores ids: a tile is {"device": "Lamp"}, with "room"
// added only when the name alone is ambiguous, or a raw id. Check resolves a document to a
// board (names to ids) and reports each problem at its path; document goes the other way, with
// today's names, so a board survives a rename. A tile whose item is gone reads
// {"device": "<id>", "removed": true}, and Check keeps it as it is (the server never cascades).
//
//	{"name": "Bedtime", "visibility": "household", "tiles": [
//	  {"heading": "Bedroom"}, {"device": "Lamp", "room": "Bedroom"}, {"routine": "Good night", "size": "wide"},
//	  {"camera": "Nursery", "size": "large"}, {"room": "Bedroom"}, {"now_playing": true}]}

// boardDocTypes are the keys that name a tile's type, in the order the editor offers them. "room"
// is a room tile on its own and a qualifier next to device, scene or camera.
var boardDocTypes = []string{"heading", "device", "scene", "camera", "routine", "room", "now_playing", "inbox", "doorbell"}

type boardItem struct{ id, name, room, domain string }

// boardCatalog is what a household's documents can name.
type boardCatalog struct {
	devices, routines, rooms []boardItem
	tiles                    []packageTile // what the household's nodes offer (boards_package.go)
	// units, when set, is a chart series' unit, for the one-unit check (boards_chart.go).
	units func(chartSeries) string
}

func (m *Module) loadBoardCatalog(ctx context.Context, hh string) (*boardCatalog, error) {
	var c boardCatalog
	load := func(dst *[]boardItem, q string) error {
		rows, err := m.deps.DB.Read.QueryContext(ctx, q, hh)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var it boardItem
			if err := rows.Scan(&it.id, &it.name, &it.room, &it.domain); err != nil {
				return err
			}
			*dst = append(*dst, it)
		}
		return rows.Err()
	}
	if err := load(&c.devices, `SELECT d.id, d.name, COALESCE(r.name, ''), d.domain FROM cc_devices d
		LEFT JOIN cc_rooms r ON r.id = d.room_id WHERE d.household_id = ? AND d.is_active = 1 ORDER BY d.rowid`); err != nil {
		return nil, err
	}
	if err := load(&c.routines, `SELECT id, name, '', '' FROM cc_routines WHERE household_id = ? ORDER BY created_at, rowid`); err != nil {
		return nil, err
	}
	if err := load(&c.rooms, `SELECT id, name, '', '' FROM cc_rooms WHERE household_id = ? ORDER BY name`); err != nil {
		return nil, err
	}
	var err error
	if c.tiles, _, err = m.loadPackageTiles(ctx, hh); err != nil {
		return nil, err
	}
	return &c, nil
}

// candidates are the items a tile of this type may point at. A device tile takes any device
// (the apps draw scenes and cameras on it too); scene and camera tiles take only their own.
func (c *boardCatalog) candidates(typ string) []boardItem {
	switch typ {
	case "routine":
		return c.routines
	case "room":
		return c.rooms
	case "scene", "camera", "doorbell":
		domain := typ
		if typ == "doorbell" {
			domain = "camera" // a doorbell tile shows one camera's rings and door visits
		}
		var out []boardItem
		for _, d := range c.devices {
			if d.domain == domain {
				out = append(out, d)
			}
		}
		return out
	default:
		return c.devices
	}
}

// BoardIssue is one problem in a document, at its path (keys and array indexes).
type BoardIssue struct {
	Path    []any  `json:"path"`
	Message string `json:"message"`
}

// BoardResolved is what a name in a document points at, for the editor's hover.
type BoardResolved struct {
	Path []any  `json:"path"`
	Type string `json:"type"`
	ID   string `json:"id"`
	Name string `json:"name"`
	Room string `json:"room,omitempty"`
	// Command is a package tile's command (its package), for "Forecast, Weather".
	Command string `json:"command,omitempty"`
}

// BoardCheck is a checked document: the board to save when Errors is empty.
type BoardCheck struct {
	OK       bool            `json:"ok"`
	Board    *BoardWrite     `json:"board"`
	Errors   []BoardIssue    `json:"errors"`
	Resolved []BoardResolved `json:"resolved"`
}

// BoardWrite is the body the boards API's POST and PUT take.
type BoardWrite struct {
	Name       string      `json:"name"`
	Visibility string      `json:"visibility"`
	Tiles      []boardTile `json:"tiles"`
}

type boardDocument struct {
	Name       string           `json:"name"`
	Visibility string           `json:"visibility"`
	Tiles      []map[string]any `json:"tiles"`
}

// check resolves a parsed document against the catalog.
func (c *boardCatalog) check(doc map[string]any) BoardCheck {
	out := BoardCheck{Errors: []BoardIssue{}, Resolved: []BoardResolved{}}
	bad := func(msg string, p ...any) { out.Errors = append(out.Errors, BoardIssue{Path: p, Message: msg}) }
	w := &BoardWrite{Visibility: "private", Tiles: []boardTile{}}

	for k := range doc {
		if k != "name" && k != "visibility" && k != "tiles" {
			bad(fmt.Sprintf("unknown key %q: a board has name, visibility and tiles", k), k)
		}
	}
	if name, ok := doc["name"].(string); !ok || strings.TrimSpace(name) == "" || utf8.RuneCountInString(strings.TrimSpace(name)) > boardMaxNameLen {
		bad("a board name is 1 to 60 characters", "name")
	} else {
		w.Name = strings.TrimSpace(name)
	}
	if v, present := doc["visibility"]; present {
		if s, _ := v.(string); s == "private" || s == "household" {
			w.Visibility = s
		} else {
			bad(`visibility is "private" or "household"`, "visibility")
		}
	}
	tiles, ok := doc["tiles"].([]any)
	if _, present := doc["tiles"]; present && !ok {
		bad("tiles is a list", "tiles")
	}
	if len(tiles) > boardMaxTiles {
		bad("a board has at most 100 tiles", "tiles")
		tiles = tiles[:boardMaxTiles]
	}
	for i, raw := range tiles {
		t, ok := raw.(map[string]any)
		if !ok {
			bad(`a tile is an object, like {"device": "Lamp"}`, "tiles", i)
			continue
		}
		if tile, ok := c.checkTile(t, i, bad, &out.Resolved); ok {
			w.Tiles = append(w.Tiles, tile)
		}
	}
	out.OK = len(out.Errors) == 0
	if out.OK {
		out.Board = w
	}
	return out
}

// checkTile reads one tile; "title" (Q22; not on a heading or now playing) is read here for every type.
func (c *boardCatalog) checkTile(t map[string]any, i int, bad func(string, ...any), resolved *[]BoardResolved) (boardTile, bool) {
	raw, titled := t["title"]
	if titled {
		t = maps.Clone(t)
		delete(t, "title")
	}
	tile, ok := c.checkTileBody(t, i, bad, resolved)
	if titled {
		s, isText := raw.(string)
		s = strings.TrimSpace(s)
		switch {
		case tile.Type == "heading":
			bad(`a heading is its own text; it has no "title"`, "tiles", i, "title")
			ok = false
		case tile.Type == "now_playing":
			bad(`now playing shows what's playing; it has no "title"`, "tiles", i, "title")
			ok = false
		case !isText || utf8.RuneCountInString(s) > boardMaxNameLen:
			bad(`"title" renames the tile on this board: text of up to 60 characters`, "tiles", i, "title")
			ok = false
		default:
			tile.Title = s
		}
	}
	return tile, ok
}

func (c *boardCatalog) checkTileBody(t map[string]any, i int, bad func(string, ...any), resolved *[]BoardResolved) (boardTile, bool) {
	if _, ok := t["tile"]; ok {
		return c.checkPackageTile(t, i, bad, resolved)
	}
	if _, ok := t["chart"]; ok {
		return c.checkChartDoc(t, i, bad, resolved)
	}
	var typ string
	for _, k := range boardDocTypes {
		if _, ok := t[k]; ok && k != "room" {
			if typ != "" {
				bad(fmt.Sprintf("a tile is one thing: %s or %s, not both", typ, k), "tiles", i)
				return boardTile{}, false
			}
			typ = k
		}
	}
	_, hasRoom := t["room"]
	if typ == "" && hasRoom {
		typ = "room"
	}
	if typ == "" {
		bad("a tile needs one of "+strings.Join(boardDocTypes, ", ")+", chart or tile", "tiles", i)
		return boardTile{}, false
	}
	qualified := hasRoom && typ != "room" // "room" next to a device, scene or camera
	allowed := map[string]bool{typ: true, "size": true}
	if qualified {
		allowed["room"] = typ == "device" || typ == "scene" || typ == "camera" || typ == "doorbell"
	}
	if typ != "heading" && typ != "now_playing" && typ != "inbox" {
		allowed["removed"] = true
	}
	if typ == "inbox" {
		allowed["priority"] = true
	}
	ok := true
	for k := range t {
		if !allowed[k] {
			msg := fmt.Sprintf("unknown key %q", k)
			if k == "room" {
				msg = `"room" only says which room a device, scene or camera is in`
			}
			bad(msg, "tiles", i, k)
			ok = false
		}
	}

	tile := boardTile{Type: typ, Size: boardTileSizes[typ][0]}
	if v, present := t["size"]; present {
		s, _ := v.(string)
		if !slices.Contains(boardTileSizes[typ], s) {
			bad(typ+" tiles are "+strings.Join(boardTileSizes[typ], " or "), "tiles", i, "size")
			ok = false
		}
		tile.Size = s
	}

	switch typ {
	case "heading":
		s, _ := t["heading"].(string)
		if s = strings.TrimSpace(s); s == "" || utf8.RuneCountInString(s) > boardMaxNameLen {
			bad("a heading is text of 1 to 60 characters", "tiles", i, "heading")
			return tile, false
		}
		tile.Text = s
		return tile, ok
	case "now_playing":
		if t["now_playing"] != true {
			bad(`now playing is {"now_playing": true}`, "tiles", i, "now_playing")
			return tile, false
		}
		return tile, ok
	case "inbox":
		if t["inbox"] != true {
			bad(`an inbox tile is {"inbox": true}`, "tiles", i, "inbox")
			return tile, false
		}
		if v, present := t["priority"]; present {
			if v != "high" {
				bad(`"priority" is "high" (only high-priority items); leave it out for all unread`, "tiles", i, "priority")
				return tile, false
			}
			tile.Priority = "high"
		}
		return tile, ok
	}

	name, _ := t[typ].(string)
	if name = strings.TrimSpace(name); name == "" {
		bad("name the "+typ+", like {\""+typ+"\": \"…\"}", "tiles", i, typ)
		return tile, false
	}
	room := ""
	if qualified && allowed["room"] {
		room, _ = t["room"].(string)
		room = strings.TrimSpace(room)
	}
	if removed, present := t["removed"]; present {
		if removed != true {
			bad(`"removed" is only ever true; delete the key otherwise`, "tiles", i, "removed")
			return tile, false
		}
		// A tile whose item is gone keeps its id, as the apps show it (Removed).
		tile.Ref = name
		return tile, ok && len(name) <= boardMaxRefLen
	}
	it, msg := c.resolve(typ, name, room)
	if msg != "" {
		bad(msg, "tiles", i, typ)
		return tile, false
	}
	tile.Ref = it.id
	*resolved = append(*resolved, BoardResolved{Path: []any{"tiles", i, typ}, Type: typ, ID: it.id, Name: it.name, Room: it.room})
	return tile, ok
}

// resolve finds the one item a name (or a raw id) means, or says why it can't.
func (c *boardCatalog) resolve(typ, name, room string) (boardItem, string) {
	cands := c.candidates(typ)
	for _, it := range cands {
		if it.id == name {
			return it, ""
		}
	}
	var hits []boardItem
	for _, it := range cands {
		if strings.EqualFold(strings.TrimSpace(it.name), name) && (room == "" || strings.EqualFold(it.room, room)) {
			hits = append(hits, it)
		}
	}
	switch {
	case len(hits) == 1:
		return hits[0], ""
	case len(hits) > 1:
		var rooms []string
		for _, h := range hits {
			r := h.room
			if r == "" {
				r = "no room"
			}
			if !slices.Contains(rooms, r) {
				rooms = append(rooms, r)
			}
		}
		if len(rooms) < len(hits) || room != "" {
			return boardItem{}, fmt.Sprintf("%d %ss are called %q in %s: use its id", len(hits), typ, name, joinAnd(rooms))
		}
		return boardItem{}, fmt.Sprintf("%s is in %s: add a room", name, joinAnd(rooms))
	case room != "":
		return boardItem{}, fmt.Sprintf("no %s called %q in %s", typ, name, room)
	}
	msg := fmt.Sprintf("no %s called %q", typ, name)
	if s := closestName(cands, name); s != "" {
		msg += fmt.Sprintf(" (did you mean %s?)", s)
	}
	return boardItem{}, msg
}

func joinAnd(xs []string) string {
	if len(xs) < 2 {
		return strings.Join(xs, "")
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " and " + xs[len(xs)-1]
}

// closestName is the candidate's name nearest to a misspelling, when one is close enough
// (at most a third of the name's letters, and 3, apart).
func closestName(cands []boardItem, name string) string {
	q := []rune(strings.ToLower(name))
	limit := min(3, len(q)/3+1)
	best, bestD := "", limit+1
	for _, it := range cands {
		if d := runeDistance(q, []rune(strings.ToLower(it.name))); d < bestD {
			best, bestD = it.name, d
		}
	}
	return best
}

// runeDistance is the Levenshtein distance between two rune strings.
func runeDistance(a, b []rune) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

// document is a stored board as text, with today's names.
func (c *boardCatalog) document(b *boardRow) boardDocument {
	doc := boardDocument{Name: b.name, Visibility: b.visibility, Tiles: make([]map[string]any, 0, len(b.tiles))}
	for _, t := range b.tiles {
		out := c.tileDocument(t)
		if t.Title != "" {
			out["title"] = t.Title
		}
		doc.Tiles = append(doc.Tiles, out)
	}
	return doc
}

func (c *boardCatalog) tileDocument(t boardTile) map[string]any {
	if t.Type == packageTileType {
		return c.packageDocument(t)
	}
	if t.Type == "chart" {
		return c.chartDocument(t)
	}
	out := map[string]any{}
	switch t.Type {
	case "heading":
		out["heading"] = t.Text
	case "now_playing":
		out["now_playing"] = true
	case "inbox":
		out["inbox"] = true
		if t.Priority != "" {
			out["priority"] = t.Priority
		}
	default:
		cands := c.candidates(t.Type)
		i := slices.IndexFunc(cands, func(it boardItem) bool { return it.id == t.Ref })
		if i < 0 {
			out[t.Type], out["removed"] = t.Ref, true
			break
		}
		it, same := cands[i], 0
		for _, o := range cands {
			if strings.EqualFold(strings.TrimSpace(o.name), strings.TrimSpace(it.name)) {
				same++
			}
		}
		out[t.Type] = it.name
		if same > 1 {
			// A name the room doesn't settle either (two "Lamp"s in one room) stays an id.
			inRoom := 0
			for _, o := range cands {
				if strings.EqualFold(strings.TrimSpace(o.name), strings.TrimSpace(it.name)) && strings.EqualFold(o.room, it.room) {
					inRoom++
				}
			}
			if it.room != "" && inRoom == 1 && t.Type != "routine" && t.Type != "room" {
				out["room"] = it.room
			} else {
				out[t.Type] = it.id
			}
		}
	}
	if t.Size != boardTileSizes[t.Type][0] {
		out["size"] = t.Size
	}
	return out
}

// handleCheckBoard checks a document (the request body) and resolves it to a board. It saves
// nothing: the caller saves the board it returns with the boards API.
func (m *Module) handleCheckBoard(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, _, ok := m.boardCaller(w, r, u)
	if !ok {
		return
	}
	var doc map[string]any
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, boardMaxBodySize)).Decode(&doc); err != nil || doc == nil {
		validationError(w, "body: Input should be a board document (a JSON object)")
		return
	}
	c, err := m.loadBoardCatalog(r.Context(), hh)
	if err != nil {
		m.internalError(w, err)
		return
	}
	c.units = m.unitsFor(r.Context(), hh)
	httpx.WriteJSON(w, http.StatusOK, c.check(doc))
}

// handleBoardDocument is a board the caller can see, as a document.
func (m *Module) handleBoardDocument(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, _, ok := m.boardCaller(w, r, u)
	if !ok {
		return
	}
	ctx := r.Context()
	b, err := m.boardFor(ctx, hh, u.ID, r.PathValue("board_id"))
	if err != nil {
		m.internalError(w, err)
		return
	}
	if b == nil {
		detail(w, http.StatusNotFound, "Board not found")
		return
	}
	c, err := m.loadBoardCatalog(ctx, hh)
	if err != nil {
		m.internalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, c.document(b))
}
