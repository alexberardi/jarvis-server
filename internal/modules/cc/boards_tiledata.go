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
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// Package tile data (docs/PACKAGE-TILES.md P5, P6). An app showing a board asks for its package
// tiles' data; jarvisd answers at once from cc_tile_data and fetches, in the background, what is
// older than the tile's refresh_seconds, one fetch per entry however many people look. Nothing
// is fetched for a board nobody is looking at. The params are the stored board's, never the
// caller's, so a viewer gets only the tiles a board they can see names. A personal tile is
// cached and fetched per viewer (P2).

const (
	tileDataWait = 10 * time.Second
	// tileRetryAfter: a fetch that got no answer is not tried again sooner.
	tileRetryAfter = time.Minute
	// tileDataKeep: an entry nobody has refreshed for this long is deleted.
	tileDataKeep    = 30 * 24 * time.Hour
	tileErrorMaxLen = 200
	// tileLooking: an entry asked for this recently is on a board someone is looking at, so a
	// node's "tiles changed" fetches it at once (P9).
	tileLooking = 2 * time.Minute
	// tilesChangedMax bounds the commands one "tiles changed" names.
	tilesChangedMax = 50
)

// Tile states the apps render (P5, P8).
const (
	tileReady        = "ready"         // data; as_of says when it was fetched
	tileLoading      = "loading"       // no data yet, a fetch is on its way
	tileOffline      = "offline"       // no node with the tile online: the last data, if any
	tileNotInstalled = "not_installed" // no node has the tile's command
	tileError        = "error"         // the tile is gone, its params no longer fit, or tile_data failed
)

type tileDataRow struct {
	data               sql.NullString
	code, errMsg, node sql.NullString
	fetchedAt          time.Time
}

func (m *Module) handleBoardTileData(w http.ResponseWriter, r *http.Request, u authn.User) {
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
	out, ok := m.chartTileData(w, r, hh, b)
	if !ok {
		return
	}
	if !r.URL.Query().Has("index") {
		out = append(out, m.inboxTileData(ctx, hh, u.ID, b.tiles)...)
		out = append(out, m.doorbellTileData(ctx, hh, u.ID, b.tiles)...)
	}
	if r.URL.Query().Has("index") || !slices.ContainsFunc(b.tiles, func(t boardTile) bool { return t.Type == packageTileType }) {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"tiles": out})
		return
	}
	tiles, reporting, err := m.loadPackageTiles(ctx, hh)
	if err != nil {
		m.internalError(w, err)
		return
	}
	nodes, err := m.householdNodes(ctx, hh)
	if err != nil {
		m.internalError(w, err)
		return
	}
	c := &boardCatalog{tiles: tiles}
	primary := m.settings.String(ctx, settingPrimaryNode, settings.Scope{HouseholdID: hh}) // once per board
	for i, t := range b.tiles {
		if t.Type != packageTileType {
			continue
		}
		v, err := m.tileData(ctx, hh, u.ID, t, c, reporting[t.Ref], nodes, primary)
		if err != nil {
			m.internalError(w, err)
			return
		}
		v["index"], v["ref"] = i, t.Ref
		out = append(out, v)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"tiles": out})
}

// tileData is one stored package tile's state and data, starting a fetch when it is due.
func (m *Module) tileData(ctx context.Context, hh string, uid int64, t boardTile, c *boardCatalog, reporting []string, nodes []*nodeRow, primary string) (map[string]any, error) {
	p, found := c.packageTile(t.Ref)
	if !found {
		cmd := t.Ref[:max(strings.LastIndex(t.Ref, "."), 0)]
		if slices.ContainsFunc(c.tiles, func(x packageTile) bool { return x.Command == cmd }) {
			return map[string]any{"state": tileError, "command": cmd, "error": "This package no longer offers this tile"}, nil
		}
		return map[string]any{"state": tileNotInstalled, "command": cmd}, nil
	}
	base := map[string]any{"command": p.Command, "title": p.Title, "shape": p.Shape, "sizes": p.Sizes}
	if p.IsRisky {
		base["risky"] = true // the apps ask before running its buttons (P1)
	}
	var problem string
	if !p.checkParams(t.Params, func(msg string, _ ...any) {
		if problem == "" {
			problem = msg
		}
	}) {
		base["state"], base["error"] = tileError, problem
		return base, nil
	}

	var forUser *int64
	key := t.Ref + " " + tileParamsKey(t.Params) // encoding/json sorts map keys: one key per params
	if p.Scope == "personal" {
		forUser = &uid
		key += " u" + strconv.FormatInt(uid, 10)
	}
	var candidates []*nodeRow
	for _, n := range nodes {
		if slices.Contains(reporting, n.nodeID) {
			candidates = append(candidates, n)
		}
	}
	if p.PerNode {
		// One node's own data (B2): never another node's when that one is down.
		target := tileNode(t, primary, candidates)
		offering := make([]string, len(candidates)) // the picker's choices
		for i, n := range candidates {
			offering[i] = n.nodeID
		}
		base["per_node"], base["node"], base["nodes"] = true, target, offering
		key += " n" + target
		candidates = slices.DeleteFunc(candidates, func(n *nodeRow) bool { return n.nodeID != target })
		if len(candidates) == 0 {
			// It doesn't report the tile (yet): offline under its name, its last data if any.
			reporting = []string{target}
		}
	}
	row, err := m.tileDataRow(ctx, hh, key)
	if err != nil {
		return nil, err
	}
	node := m.pickOnline(ctx, hh, candidates)

	if row != nil {
		base["as_of"] = dbTime(row.fetchedAt)
		if row.data.Valid {
			base["data"] = json.RawMessage(row.data.String)
		}
	}
	if row != nil && row.node.Valid {
		base["node_id"] = row.node.String // where its buttons' callbacks run (P1)
	}
	if node == nil {
		// The node it last came from, else one that reports it (P5, P6).
		last := ""
		if row != nil && row.node.Valid {
			last = row.node.String
		} else if len(reporting) > 0 {
			last = reporting[0]
		}
		base["state"], base["node_name"] = tileOffline, m.tileNodeName(ctx, last)
		return base, nil
	}
	m.tileViews.Store(hh+"\x00"+key, tileView{at: m.now(), hh: hh, key: key, p: p, params: t.Params, forUser: forUser, node: node.nodeID})
	if row == nil || m.tileDue(hh, row, p) {
		m.fetchTileData(hh, key, node.nodeID, p, t.Params, forUser)
	}
	switch {
	case row == nil:
		base["state"] = tileLoading
	case row.code.String == "not_installed":
		base["state"] = tileNotInstalled
	case row.code.Valid:
		base["state"], base["error"] = tileError, row.errMsg.String
	case row.data.Valid:
		base["state"] = tileReady
	default:
		base["state"] = tileLoading
	}
	return base, nil
}

// tileNode is the node a per-node tile reads: its own, else the household's primary node when it
// offers the tile, else the first (oldest) node that does.
func tileNode(t boardTile, primary string, reporting []*nodeRow) string {
	if t.Node != "" {
		return t.Node
	}
	if slices.ContainsFunc(reporting, func(n *nodeRow) bool { return n.nodeID == primary }) {
		return primary
	}
	if len(reporting) > 0 {
		return reporting[0].nodeID
	}
	return ""
}

func tileParamsKey(v map[string]any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// callbackRan makes a command's tiles in hh due: a callback on a node may have changed what they
// show (P1), on a tile or a notification alike. In memory: after a restart the refresh time rules.
func (m *Module) callbackRan(hh, command string) {
	m.tileTapped.Store(hh+"\x00"+command, m.now())
}

// tileView is a tile data entry someone asked for: enough to fetch it again without the board.
type tileView struct {
	at      time.Time
	hh, key string
	p       packageTile
	params  map[string]any
	forUser *int64
	node    string // the node it was fetched from then
}

// tilesChanged is a node saying its commands' tile data changed (P9): a fast path, a package's
// background job, a timer or alarm ringing. Their tiles in the node's household are due, and the
// entries someone is looking at are fetched at once. A per-node tile (B2) is fetched at once only
// from the node that changed; another node's copy of the command is a different list.
func (m *Module) tilesChanged(hh, nodeID string, commands []string) {
	for _, c := range commands {
		m.callbackRan(hh, c)
	}
	now := m.now()
	m.tileViews.Range(func(k, v any) bool {
		tv := v.(tileView)
		if now.Sub(tv.at) > tileLooking {
			if now.Sub(tv.at) > tileDataKeep {
				m.tileViews.Delete(k)
			}
			return true
		}
		if tv.hh != hh || !slices.Contains(commands, tv.p.Command) || (tv.p.PerNode && tv.node != nodeID) {
			return true
		}
		m.fetchTileData(tv.hh, tv.key, tv.node, tv.p, tv.params, tv.forUser)
		return true
	})
}

// handleNodeTilesChanged is POST /node/tiles-changed {commands}: 204. Only the node's own
// household is touched; a command with no tiles there changes nothing.
func (m *Module) handleNodeTilesChanged(w http.ResponseWriter, r *http.Request, n *nodeCtx) {
	b, _, ok := readBody(w, r, false)
	if !ok {
		return
	}
	commands, _ := b.strList("commands")
	if len(commands) > tilesChangedMax {
		b.fail("commands", "List should have at most 50 items")
	}
	if !b.done(w) {
		return
	}
	if n.HouseholdID != "" && len(commands) > 0 {
		m.tilesChanged(n.HouseholdID, n.ID, commands)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (m *Module) tileDataRow(ctx context.Context, hh, key string) (*tileDataRow, error) {
	var r tileDataRow
	var at string
	err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT data, code, error, node_id, fetched_at FROM cc_tile_data
		WHERE household_id = ? AND cache_key = ?`, hh, key).Scan(&r.data, &r.code, &r.errMsg, &r.node, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.fetchedAt = parseTS(at)
	return &r, nil
}

// tileDue: older than the tile's refresh time, a callback of its command has run since the
// fetch (a button tap, P1), or a countdown has reached zero since ("Dryer done" without push, P5).
func (m *Module) tileDue(hh string, r *tileDataRow, p packageTile) bool {
	now := m.now()
	if now.Sub(r.fetchedAt) >= time.Duration(p.Refresh)*time.Second {
		return true
	}
	if at, ok := m.tileTapped.Load(hh + "\x00" + p.Command); ok && at.(time.Time).After(r.fetchedAt) {
		return true
	}
	var d struct {
		EndsAt string `json:"ends_at"`
	}
	if !r.data.Valid || json.Unmarshal([]byte(r.data.String), &d) != nil || d.EndsAt == "" {
		return false
	}
	end, err := time.Parse(time.RFC3339Nano, d.EndsAt)
	return err == nil && end.After(r.fetchedAt) && !end.After(now)
}

func (m *Module) tileNodeName(ctx context.Context, id string) any {
	if id == "" {
		return nil
	}
	n, err := m.nodeByID(ctx, id)
	if err != nil {
		return nil
	}
	if name, ok := nodeName(id, m.nodeNames(ctx, n)[id]).(string); ok {
		return name
	}
	return n.room
}

// fetchTileData asks node for a tile's data in the background and stores the answer. One fetch
// per entry at a time; one with no answer waits tileRetryAfter before the next.
func (m *Module) fetchTileData(hh, key, node string, p packageTile, params map[string]any, forUser *int64) {
	if m.bus == nil || !m.bus.Available() {
		return
	}
	flight := hh + "\x00" + key
	if last, ok := m.tileNoAnswer.Load(flight); ok && m.now().Sub(last.(time.Time)) < tileRetryAfter {
		return
	}
	if _, busy := m.tileFetches.LoadOrStore(flight, true); busy {
		return
	}
	if params == nil {
		params = map[string]any{}
	}
	if !m.background("board tile data", func() {
		defer m.tileFetches.Delete(flight)
		ctx, cancel := context.WithTimeout(context.Background(), tileDataWait)
		defer cancel()
		raw, err := m.bus.Request(ctx, node, "tiles/data", map[string]any{"command_name": p.Command,
			"tile_id": p.ID, "params": params, "user_id": userParam(forUser)})
		var a struct {
			OK    bool            `json:"ok"`
			Code  string          `json:"code"`
			Error string          `json:"error"`
			Data  json.RawMessage `json:"data"`
		}
		if err == nil {
			err = json.Unmarshal(raw, &a)
		}
		if err != nil {
			m.tileNoAnswer.Store(flight, m.now())
			m.deps.Log.Debug("cc: no tile data", "node", node, "tile", p.ref(), "err", err)
			return
		}
		m.tileNoAnswer.Delete(flight)
		m.storeTileData(hh, key, node, a.OK, a.Data, a.Code, a.Error)
		if a.Code == "not_installed" {
			m.refreshTileReport(node) // its report is out of date
		}
	}) {
		m.tileFetches.Delete(flight)
	}
}

// storeTileData keeps an answer. A failure keeps the last good data beside the error.
func (m *Module) storeTileData(hh, key, node string, ok bool, data json.RawMessage, code, msg string) {
	ctx := context.Background()
	now := m.now()
	var err error
	if ok {
		_, err = m.deps.DB.Write.ExecContext(ctx, `INSERT INTO cc_tile_data (household_id, cache_key, data, node_id, fetched_at)
			VALUES (?, ?, ?, ?, ?) ON CONFLICT (household_id, cache_key) DO UPDATE SET data = excluded.data,
			code = NULL, error = NULL, node_id = excluded.node_id, fetched_at = excluded.fetched_at`,
			hh, key, string(data), node, dbTime(now))
	} else {
		if code == "" {
			code = "failed"
		}
		if r := []rune(msg); len(r) > tileErrorMaxLen {
			msg = string(r[:tileErrorMaxLen])
		}
		_, err = m.deps.DB.Write.ExecContext(ctx, `INSERT INTO cc_tile_data (household_id, cache_key, code, error, node_id, fetched_at)
			VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (household_id, cache_key) DO UPDATE SET code = excluded.code,
			error = excluded.error, node_id = excluded.node_id, fetched_at = excluded.fetched_at`,
			hh, key, code, msg, node, dbTime(now))
	}
	if err == nil {
		_, err = m.deps.DB.Write.ExecContext(ctx, `DELETE FROM cc_tile_data WHERE fetched_at < ?`, dbTime(now.Add(-tileDataKeep)))
	}
	if err != nil {
		m.deps.Log.Warn("cc: tile data not stored", "err", err)
	}
}
