package cc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// Boards (docs/BOARDS.md): the Home screen's pages of tiles. Each member has one Favorites board
// per household, addressed as "favorites", plus custom boards that are private or shared with
// the household. A household board is read by every member and written by its owner or a
// household admin (Q15). Tiles are an ordered list with sizes (no positions), so each app lays
// them out for its own width. Tile refs are not checked against devices or routines: a tile
// whose target is gone renders as "Removed" in the app (no cascade).

const (
	favoritesID      = "favorites"
	boardMaxTiles    = 100
	boardMaxPerUser  = 50
	boardMaxNameLen  = 60
	boardMaxRefLen   = 128
	boardMaxBodySize = 64 << 10
)

// boardTileSizes is every tile type and the sizes it may take (Q6, Q6b).
var boardTileSizes = map[string][]string{
	"device":      {"small", "wide"},
	"routine":     {"small", "wide"},
	"scene":       {"small", "wide"},
	"room":        {"small", "wide"},
	"camera":      {"wide", "large"},
	"now_playing": {"wide"},
	"heading":     {"full"},
	"chart":       {"wide", "large"}, // a device chart (docs/CHART-TILES.md C8)
	"inbox":       {"wide", "large"}, // the viewer's unread inbox items (BOARDS.md Q23)
	"doorbell":    {"wide", "large"}, // a camera's last ring or door visit (BOARDS.md Q25)
	// A package tile's sizes are its shape's (boards_package.go); stored, any of these, so a
	// tile whose shape changed keeps its size for a downgrade (P8).
	packageTileType: {"small", "wide", "large"},
}

type boardTile struct {
	Type string `json:"type"`
	Size string `json:"size"`
	Ref  string `json:"ref,omitempty"`
	Text string `json:"text,omitempty"`
	// Title replaces the tile's own name on this board (BOARDS.md Q22); empty: its own name.
	// Headings and now playing have none: one is its text, the other shows what's playing.
	Title string `json:"title,omitempty"`
	// Params are a package tile's settings (PACKAGE-TILES.md P7); no other tile has them.
	Params map[string]any `json:"params,omitempty"`
	// Node is the node a per-node package tile reads (a built-in's, PACKAGE-TILES.md B2); empty:
	// the household's primary node.
	Node string `json:"node,omitempty"`
	// A device chart (docs/CHART-TILES.md step 3): its kind, range and the device fields it shows.
	Chart  string        `json:"chart,omitempty"`
	Range  string        `json:"range,omitempty"`
	Series []chartSeries `json:"series,omitempty"`
	// Priority "high" keeps an inbox tile to the items a high-priority push backed (Q24).
	Priority string `json:"priority,omitempty"`
}

// chartSeries is one line on a device chart: a device and one of its state fields.
type chartSeries struct {
	Device string `json:"device"`
	Field  string `json:"field"`
}

type boardRow struct {
	id, householdID, kind, name, visibility, updatedAt string
	ownerID                                            int64
	tiles                                              []boardTile
}

func (m *Module) registerBoards(mux *http.ServeMux) {
	const base = "/api/v0/mobile/household/{household_id}"
	mux.HandleFunc("GET "+base+"/boards", m.user(m.handleListBoards))
	mux.HandleFunc("POST "+base+"/boards", m.user(m.handleCreateBoard))
	mux.HandleFunc("POST "+base+"/boards/check", m.user(m.handleCheckBoard))
	mux.HandleFunc("POST "+base+"/boards/draft", m.user(m.handleDraftBoard))
	mux.HandleFunc("GET "+base+"/boards/{board_id}/document", m.user(m.handleBoardDocument))
	mux.HandleFunc("GET "+base+"/boards/{board_id}/tile-data", m.user(m.handleBoardTileData))
	mux.HandleFunc("PUT "+base+"/boards/{board_id}", m.user(m.handlePutBoard))
	mux.HandleFunc("DELETE "+base+"/boards/{board_id}", m.user(m.handleDeleteBoard))
	mux.HandleFunc("PUT "+base+"/board-selection", m.user(m.handlePutBoardSelection))
}

// boardCaller is the household and the caller's role in it; a non-member is refused.
func (m *Module) boardCaller(w http.ResponseWriter, r *http.Request, u authn.User) (string, authn.Role, bool) {
	hh := r.PathValue("household_id")
	role, member, err := m.Auth.HouseholdRole(r.Context(), u.ID, hh)
	if err != nil {
		m.internalError(w, err)
		return "", "", false
	}
	if !member {
		detail(w, http.StatusForbidden, "Not a member of this household")
		return "", "", false
	}
	return hh, role, true
}

func (b *boardRow) visibleTo(uid int64) bool {
	return b.ownerID == uid || (b.kind == "custom" && b.visibility == "household")
}

func (b *boardRow) editableBy(uid int64, role authn.Role) bool {
	return b.ownerID == uid || (b.kind == "custom" && b.visibility == "household" && roleRank(role) >= roleRank(authn.RoleAdmin))
}

func (b *boardRow) view(uid int64, role authn.Role) map[string]any {
	id := b.id
	if b.kind == "favorites" {
		id = favoritesID
	}
	tiles := b.tiles
	if tiles == nil {
		tiles = []boardTile{}
	}
	return map[string]any{"id": id, "kind": b.kind, "name": b.name, "visibility": b.visibility,
		"owner_user_id": b.ownerID, "can_edit": b.editableBy(uid, role), "tiles": tiles, "updated_at": b.updatedAt}
}

const boardCols = `id, household_id, owner_user_id, kind, name, visibility, tiles, updated_at`

func scanBoard(s interface{ Scan(...any) error }) (*boardRow, error) {
	var b boardRow
	var tiles string
	if err := s.Scan(&b.id, &b.householdID, &b.ownerID, &b.kind, &b.name, &b.visibility, &tiles, &b.updatedAt); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(tiles), &b.tiles); err != nil {
		return nil, err
	}
	return &b, nil
}

// visibleBoards is the caller's Favorites (a blank one when never saved) first, then every
// board they can see in hh, oldest first.
func (m *Module) visibleBoards(ctx context.Context, hh string, uid int64) ([]*boardRow, error) {
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT `+boardCols+` FROM cc_boards
		WHERE household_id = ? AND (owner_user_id = ? OR (kind = 'custom' AND visibility = 'household'))
		ORDER BY kind = 'custom', created_at, id`, hh, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*boardRow
	for rows.Next() {
		b, err := scanBoard(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 || out[0].kind != "favorites" {
		out = append([]*boardRow{{householdID: hh, ownerID: uid, kind: "favorites", name: "Favorites", visibility: "private"}}, out...)
	}
	return out, nil
}

// boardFor resolves a path board id the caller can see in hh: nil when there is none.
func (m *Module) boardFor(ctx context.Context, hh string, uid int64, id string) (*boardRow, error) {
	var row *sql.Row
	if id == favoritesID {
		row = m.deps.DB.Read.QueryRowContext(ctx, `SELECT `+boardCols+` FROM cc_boards
			WHERE household_id = ? AND owner_user_id = ? AND kind = 'favorites'`, hh, uid)
	} else {
		row = m.deps.DB.Read.QueryRowContext(ctx, `SELECT `+boardCols+` FROM cc_boards
			WHERE household_id = ? AND id = ? AND kind = 'custom'`, hh, id)
	}
	b, err := scanBoard(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil || !b.visibleTo(uid) {
		return nil, err
	}
	return b, nil
}

func (m *Module) handleListBoards(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, role, ok := m.boardCaller(w, r, u)
	if !ok {
		return
	}
	ctx := r.Context()
	boards, err := m.visibleBoards(ctx, hh, u.ID)
	if err != nil {
		m.internalError(w, err)
		return
	}
	var last string
	err = m.deps.DB.Read.QueryRowContext(ctx, `SELECT board_id FROM cc_board_selection
		WHERE household_id = ? AND user_id = ?`, hh, u.ID).Scan(&last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		m.internalError(w, err)
		return
	}
	views := make([]map[string]any, 0, len(boards))
	lastID := favoritesID // a board deleted or unshared since falls back to Favorites
	for _, b := range boards {
		v := b.view(u.ID, role)
		if v["id"] == last {
			lastID = last
		}
		views = append(views, v)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"boards": views, "last_board_id": lastID})
}

// boardInput is a create or replace body, validated. Favorites takes only its tiles.
type boardInput struct {
	name, visibility string
	tiles            []boardTile
}

func readBoardInput(w http.ResponseWriter, r *http.Request, favorites bool) (*boardInput, bool) {
	var in struct {
		Name       string      `json:"name"`
		Visibility string      `json:"visibility"`
		Tiles      []boardTile `json:"tiles"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, boardMaxBodySize)).Decode(&in); err != nil {
		validationError(w, "body: Input should be an object with name, visibility and tiles")
		return nil, false
	}
	out := &boardInput{name: strings.TrimSpace(in.Name), visibility: in.Visibility, tiles: in.Tiles}
	if out.tiles == nil {
		out.tiles = []boardTile{}
	}
	if favorites {
		out.name, out.visibility = "Favorites", "private"
	} else {
		if out.visibility == "" {
			out.visibility = "private"
		}
		if out.name == "" || utf8.RuneCountInString(out.name) > boardMaxNameLen {
			validationError(w, "body -> name: a board name is 1 to 60 characters")
			return nil, false
		}
		if out.visibility != "private" && out.visibility != "household" {
			validationError(w, "body -> visibility: private or household")
			return nil, false
		}
	}
	if len(out.tiles) > boardMaxTiles {
		validationError(w, "body -> tiles: at most 100 tiles")
		return nil, false
	}
	for i := range out.tiles {
		if msg := checkBoardTile(&out.tiles[i], favorites); msg != "" {
			validationError(w, "body -> tiles -> "+strconv.Itoa(i)+": "+msg)
			return nil, false
		}
	}
	return out, true
}

func checkBoardTile(t *boardTile, favorites bool) string {
	sizes, known := boardTileSizes[t.Type]
	switch {
	case !known:
		return "unknown tile type"
	case favorites && t.Type != "device" && t.Type != "routine" && t.Type != "scene":
		return "Favorites holds devices, routines and scenes"
	case favorites && t.Size != "small":
		return "Favorites tiles are small"
	case !slices.Contains(sizes, t.Size):
		return t.Type + " tiles are " + strings.Join(sizes, " or ")
	}
	if t.Type != packageTileType {
		t.Params, t.Node = nil, ""
	}
	if t.Type != "chart" {
		t.Chart, t.Range, t.Series = "", "", nil
	}
	if t.Type != "inbox" {
		t.Priority = ""
	}
	if t.Title = strings.TrimSpace(t.Title); utf8.RuneCountInString(t.Title) > boardMaxNameLen {
		return "a tile's title is up to 60 characters"
	}
	switch t.Type {
	case packageTileType:
		t.Text = ""
		if t.Ref == "" || len(t.Ref) > boardMaxRefLen || !strings.Contains(t.Ref, ".") {
			return `a package tile's ref is "<command>.<tile>"`
		}
		if b, _ := json.Marshal(t.Params); len(b) > tileParamsMaxBytes {
			return "a package tile's params are too long"
		}
		if len(t.Node) > boardMaxRefLen {
			return "a package tile's node is a node id"
		}
	case "heading":
		t.Ref, t.Text, t.Title = "", strings.TrimSpace(t.Text), ""
		if t.Text == "" || utf8.RuneCountInString(t.Text) > boardMaxNameLen {
			return "a heading has text of 1 to 60 characters"
		}
	case "now_playing":
		t.Ref, t.Text, t.Title = "", "", ""
	case "inbox":
		t.Ref, t.Text = "", ""
		if t.Priority != "" && t.Priority != "high" {
			return `an inbox tile's priority is "high" or none`
		}
	case "chart":
		t.Ref, t.Text = "", ""
		return checkChartTile(t)
	default:
		t.Text = ""
		if t.Ref == "" || len(t.Ref) > boardMaxRefLen {
			return "a " + t.Type + " tile needs its ref"
		}
	}
	return ""
}

// checkTileNodes: a tile's node is one of the household's active nodes; never another
// household's, whose data it would show.
func (m *Module) checkTileNodes(w http.ResponseWriter, ctx context.Context, hh string, tiles []boardTile) bool {
	var nodes []*nodeRow
	for i, t := range tiles {
		if t.Node == "" {
			continue
		}
		if nodes == nil {
			var err error
			if nodes, err = m.householdNodes(ctx, hh); err != nil {
				m.internalError(w, err)
				return false
			}
		}
		if !slices.ContainsFunc(nodes, func(n *nodeRow) bool { return n.nodeID == t.Node }) {
			validationError(w, "body -> tiles -> "+strconv.Itoa(i)+": no such node in this household")
			return false
		}
	}
	return true
}

func (m *Module) handleCreateBoard(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, role, ok := m.boardCaller(w, r, u)
	if !ok {
		return
	}
	in, ok := readBoardInput(w, r, false)
	if !ok {
		return
	}
	ctx := r.Context()
	if !m.checkTileNodes(w, ctx, hh, in.tiles) {
		return
	}
	var n int
	if err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT COUNT(*) FROM cc_boards
		WHERE household_id = ? AND owner_user_id = ? AND kind = 'custom'`, hh, u.ID).Scan(&n); err != nil {
		m.internalError(w, err)
		return
	}
	if n >= boardMaxPerUser {
		detail(w, http.StatusConflict, "You have the most boards allowed (50)")
		return
	}
	b := &boardRow{id: "brd_" + randHex(8), householdID: hh, ownerID: u.ID, kind: "custom",
		name: in.name, visibility: in.visibility, tiles: in.tiles, updatedAt: dbTime(m.now())}
	tiles, _ := json.Marshal(b.tiles)
	if _, err := m.deps.DB.Write.ExecContext(ctx, `INSERT INTO cc_boards
		(id, household_id, owner_user_id, kind, name, visibility, tiles, created_at, updated_at)
		VALUES (?, ?, ?, 'custom', ?, ?, ?, ?, ?)`, b.id, hh, u.ID, b.name, b.visibility, string(tiles), b.updatedAt, b.updatedAt); err != nil {
		m.internalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, b.view(u.ID, role))
}

func (m *Module) handlePutBoard(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, role, ok := m.boardCaller(w, r, u)
	if !ok {
		return
	}
	id, ctx := r.PathValue("board_id"), r.Context()
	b, err := m.boardFor(ctx, hh, u.ID, id)
	if err != nil {
		m.internalError(w, err)
		return
	}
	if b == nil && id != favoritesID {
		detail(w, http.StatusNotFound, "Board not found")
		return
	}
	if b != nil && !b.editableBy(u.ID, role) {
		detail(w, http.StatusForbidden, "Only the board's owner or a household admin can change it")
		return
	}
	in, ok := readBoardInput(w, r, id == favoritesID)
	if !ok || !m.checkTileNodes(w, ctx, hh, in.tiles) {
		return
	}
	now := dbTime(m.now())
	tiles, _ := json.Marshal(in.tiles)
	if b == nil { // the caller's first star creates their Favorites
		b = &boardRow{id: "fav_" + randHex(8), householdID: hh, ownerID: u.ID, kind: "favorites"}
		_, err = m.deps.DB.Write.ExecContext(ctx, `INSERT INTO cc_boards
			(id, household_id, owner_user_id, kind, name, visibility, tiles, created_at, updated_at)
			VALUES (?, ?, ?, 'favorites', ?, ?, ?, ?, ?)
			ON CONFLICT (household_id, owner_user_id) WHERE kind = 'favorites' DO UPDATE SET
			tiles = excluded.tiles, updated_at = excluded.updated_at`,
			b.id, hh, u.ID, in.name, in.visibility, string(tiles), now, now)
	} else {
		_, err = m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_boards SET name = ?, visibility = ?, tiles = ?, updated_at = ?
			WHERE id = ?`, in.name, in.visibility, string(tiles), now, b.id)
	}
	if err != nil {
		m.internalError(w, err)
		return
	}
	b.name, b.visibility, b.tiles, b.updatedAt = in.name, in.visibility, in.tiles, now
	httpx.WriteJSON(w, http.StatusOK, b.view(u.ID, role))
}

func (m *Module) handleDeleteBoard(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, role, ok := m.boardCaller(w, r, u)
	if !ok {
		return
	}
	id, ctx := r.PathValue("board_id"), r.Context()
	if id == favoritesID {
		detail(w, http.StatusBadRequest, "Favorites is built in and can't be deleted")
		return
	}
	b, err := m.boardFor(ctx, hh, u.ID, id)
	if err != nil {
		m.internalError(w, err)
		return
	}
	if b == nil {
		detail(w, http.StatusNotFound, "Board not found")
		return
	}
	if !b.editableBy(u.ID, role) {
		detail(w, http.StatusForbidden, "Only the board's owner or a household admin can delete it")
		return
	}
	if _, err := m.deps.DB.Write.ExecContext(ctx, `DELETE FROM cc_boards WHERE id = ?`, b.id); err != nil {
		m.internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (m *Module) handlePutBoardSelection(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, _, ok := m.boardCaller(w, r, u)
	if !ok {
		return
	}
	var in struct {
		BoardID string `json:"board_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil || in.BoardID == "" {
		validationError(w, "body -> board_id: Field required")
		return
	}
	ctx := r.Context()
	if in.BoardID != favoritesID {
		b, err := m.boardFor(ctx, hh, u.ID, in.BoardID)
		if err != nil {
			m.internalError(w, err)
			return
		}
		if b == nil {
			detail(w, http.StatusNotFound, "Board not found")
			return
		}
	}
	if _, err := m.deps.DB.Write.ExecContext(ctx, `INSERT INTO cc_board_selection (household_id, user_id, board_id)
		VALUES (?, ?, ?) ON CONFLICT (household_id, user_id) DO UPDATE SET board_id = excluded.board_id`,
		hh, u.ID, in.BoardID); err != nil {
		m.internalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"last_board_id": in.BoardID})
}
