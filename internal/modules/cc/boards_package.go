package cc

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Package board tiles (docs/PACKAGE-TILES.md): a command offers tiles in its schema
// (board_tiles), which every report_tools answer carries. jarvisd keeps each node's last report
// (cc_node_board_tiles, P4), so a board can name a tile, and the check and the builder know it,
// while the node is offline. A board stores {type: "package", ref: "<command>.<tile id>",
// params} (P7); its document writes {"tile": "weather.forecast", "params": {...}}. A tile no
// node reports any more is kept as it is (P8): the board shows an error, nothing removes it.

const (
	packageTileType = "package"
	// tileReportStale: a live node whose last report is older is asked again, in the background,
	// when a board's catalog is loaded.
	tileReportStale    = 10 * time.Minute
	tileReportWait     = 10 * time.Second
	tilesPerNode       = 200
	tileParamsMaxBytes = 2 << 10
)

// packageTileShapes are the shapes and their sizes, the first the default (P3). The SDK's
// TILE_SHAPE_SIZES; a report naming another shape or size is not kept.
var packageTileShapes = map[string][]string{
	"value":  {"small", "wide"},
	"list":   {"wide", "large"},
	"status": {"small", "wide"},
	"chart":  {"wide", "large"}, // docs/CHART-TILES.md C8
}

var packageTileID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

// packageTileParam is a tile's declared param: the SDK's JarvisParameter.to_dict().
type packageTileParam struct {
	Name        string  `json:"name"`
	Type        string  `json:"type"`
	Description *string `json:"description"`
	Required    bool    `json:"required"`
	Default     any     `json:"default_value"`
	Enum        []any   `json:"enum_values"`
}

// packageTile is one tile a command offers (the SDK's BoardTile.to_dict(), with its command).
type packageTile struct {
	Command     string             `json:"command_name"`
	ID          string             `json:"id"`
	Title       string             `json:"title"`
	Description string             `json:"description"`
	Shape       string             `json:"shape"`
	Sizes       []string           `json:"sizes"`
	Scope       string             `json:"scope"`
	Params      []packageTileParam `json:"params"`
	Refresh     int                `json:"refresh_seconds"`
	// PerNode: the data is the node's own (a built-in's list, timers), so the tile reads one
	// chosen node, never whichever is up (B2).
	PerNode bool `json:"per_node,omitempty"`
	// IsRisky is the command's is_risky: the apps ask before running its tile's buttons (P1).
	IsRisky bool `json:"is_risky,omitempty"`
}

func (p packageTile) ref() string { return p.Command + "." + p.ID }

// valid reports whether a reported tile is one jarvisd can show; the SDK checks the same, so
// only a node with a changed SDK sends one that isn't.
func (p *packageTile) valid() bool {
	allowed, ok := packageTileShapes[p.Shape]
	if !ok || !packageTileID.MatchString(p.ID) || p.Command == "" || strings.TrimSpace(p.Title) == "" ||
		len(p.Sizes) == 0 || (p.Scope != "household" && p.Scope != "personal") || p.Refresh < 60 {
		return false
	}
	for _, s := range p.Sizes {
		if !slices.Contains(allowed, s) {
			return false
		}
	}
	return true
}

// tileReportTiles are the tiles a report_tools answer advertises.
func tileReportTiles(raw json.RawMessage) ([]packageTile, bool) {
	var rep struct {
		Commands []struct {
			Name    string        `json:"command_name"`
			IsRisky bool          `json:"is_risky"`
			Tiles   []packageTile `json:"board_tiles"`
		} `json:"available_commands"`
	}
	if json.Unmarshal(raw, &rep) != nil {
		return nil, false
	}
	out := []packageTile{}
	for _, c := range rep.Commands {
		for _, t := range c.Tiles {
			t.Command, t.IsRisky = c.Name, c.IsRisky
			if t.valid() && len(out) < tilesPerNode {
				out = append(out, t)
			}
		}
	}
	return out, true
}

// recordTileReport keeps a node's board tiles from its report_tools answer (P4). Best effort:
// the report's own callers never wait on it failing.
func (m *Module) recordTileReport(ctx context.Context, nodeID string, raw json.RawMessage) {
	if m.deps.DB == nil {
		return
	}
	tiles, ok := tileReportTiles(raw)
	if !ok {
		return
	}
	b, _ := json.Marshal(tiles)
	if _, err := m.deps.DB.Write.ExecContext(ctx, `INSERT INTO cc_node_board_tiles (node_id, tiles, reported_at)
		VALUES (?, ?, ?) ON CONFLICT (node_id) DO UPDATE SET tiles = excluded.tiles, reported_at = excluded.reported_at`,
		nodeID, string(b), dbTime(m.now())); err != nil {
		m.deps.Log.Warn("cc: board tiles not recorded", "node", nodeID, "err", err)
	}
}

// loadPackageTiles is every tile the household's active nodes last reported, the most recent
// report first winning a ref. Live nodes with no report, or a stale one, are asked again in the
// background (P4): the board never waits on a node. nodes are the nodes reporting each ref, the
// most recent report first.
func (m *Module) loadPackageTiles(ctx context.Context, hh string) (tiles []packageTile, nodes map[string][]string, err error) {
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT n.node_id, t.tiles, t.reported_at FROM cc_nodes n
		LEFT JOIN cc_node_board_tiles t ON t.node_id = n.node_id
		WHERE n.household_id = ? AND n.is_active = 1 ORDER BY t.reported_at DESC`, hh)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	nodes = map[string][]string{}
	var ask []string
	for rows.Next() {
		var node string
		var raw, at *string
		if err := rows.Scan(&node, &raw, &at); err != nil {
			return nil, nil, err
		}
		if at == nil || m.now().Sub(parseTS(*at)) > tileReportStale {
			ask = append(ask, node)
		}
		if raw == nil {
			continue
		}
		var ts []packageTile
		if json.Unmarshal([]byte(*raw), &ts) != nil {
			continue
		}
		for _, t := range ts {
			if nodes[t.ref()] == nil {
				tiles = append(tiles, t)
			}
			nodes[t.ref()] = append(nodes[t.ref()], node)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	for _, node := range ask {
		m.refreshTileReport(node)
	}
	return tiles, nodes, nil
}

// refreshTileReport asks a live node for report_tools, which records its tiles.
func (m *Module) refreshTileReport(node string) {
	if m.bus == nil || !m.bus.Available() {
		return
	}
	if up, _ := m.bus.NodeSession(node); !up {
		return
	}
	// Many boards opening at once ask each node once.
	if _, busy := m.tileRefreshes.LoadOrStore(node, true); busy {
		return
	}
	if !m.background("board tiles report", func() {
		defer m.tileRefreshes.Delete(node)
		if _, err := m.reportTools(context.Background(), node, tileReportWait); err != nil {
			m.deps.Log.Debug("cc: board tiles not refreshed", "node", node, "err", err)
		}
	}) {
		m.tileRefreshes.Delete(node)
	}
}

func (c *boardCatalog) packageTile(ref string) (packageTile, bool) {
	i := slices.IndexFunc(c.tiles, func(p packageTile) bool { return p.ref() == ref })
	if i < 0 {
		return packageTile{}, false
	}
	return c.tiles[i], true
}

// checkPackageTile is checkTile for {"tile": "<command>.<id>", "params": {...}, "size": ...}.
func (c *boardCatalog) checkPackageTile(t map[string]any, i int, bad func(string, ...any), resolved *[]BoardResolved) (boardTile, bool) {
	ok := true
	for k := range t {
		switch {
		case k == "tile" || k == "params" || k == "size" || k == "removed" || k == "node":
		case slices.Contains(boardDocTypes, k):
			bad(fmt.Sprintf("a tile is one thing: tile or %s, not both", k), "tiles", i)
			return boardTile{}, false
		default:
			bad(fmt.Sprintf("unknown key %q", k), "tiles", i, k)
			ok = false
		}
	}
	ref, _ := t["tile"].(string)
	if ref = strings.TrimSpace(ref); ref == "" || len(ref) > boardMaxRefLen {
		bad(`name the tile, like {"tile": "weather.forecast"}`, "tiles", i, "tile")
		return boardTile{}, false
	}
	tile := boardTile{Type: packageTileType, Ref: ref}
	var params map[string]any
	if v, present := t["params"]; present {
		var isObj bool
		if params, isObj = v.(map[string]any); !isObj {
			bad("params is an object", "tiles", i, "params")
			return tile, false
		}
		if b, _ := json.Marshal(params); len(b) > tileParamsMaxBytes {
			bad("params are too long", "tiles", i, "params")
			return tile, false
		}
	}
	if len(params) > 0 {
		tile.Params = params
	}
	if v, present := t["node"]; present {
		node, isStr := v.(string)
		if !isStr || node == "" || len(node) > boardMaxRefLen {
			bad("node is a node id", "tiles", i, "node")
			return tile, false
		}
		tile.Node = node // checked against the household when the board is saved
	}
	size, sizeGiven := t["size"].(string)
	if _, present := t["size"]; present && !sizeGiven {
		bad("size is text", "tiles", i, "size")
		return tile, false
	}

	if removed, present := t["removed"]; present {
		if removed != true {
			bad(`"removed" is only ever true; delete the key otherwise`, "tiles", i, "removed")
			return tile, false
		}
		// No node offers it now (P8): kept as stored, for when the package is back.
		tile.Size = size
		if !slices.Contains(boardTileSizes[packageTileType], size) {
			tile.Size = "wide"
		}
		return tile, ok
	}
	p, found := c.packageTile(ref)
	if !found {
		msg := fmt.Sprintf("no tile %q", ref)
		refs := make([]boardItem, len(c.tiles))
		for j, x := range c.tiles {
			refs[j] = boardItem{name: x.ref()}
		}
		if s := closestName(refs, ref); s != "" {
			msg += fmt.Sprintf(" (did you mean %s?)", s)
		} else if len(c.tiles) == 0 {
			msg += ": no installed package offers tiles"
		}
		bad(msg, "tiles", i, "tile")
		return tile, false
	}
	tile.Size = p.Sizes[0]
	if sizeGiven {
		if !slices.Contains(p.Sizes, size) {
			bad(fmt.Sprintf("%s tiles are %s", p.Title, strings.Join(p.Sizes, " or ")), "tiles", i, "size")
			ok = false
		}
		tile.Size = size
	}
	if !p.checkParams(params, func(msg string, path ...any) { bad(msg, append([]any{"tiles", i, "params"}, path...)...) }) {
		ok = false
	}
	*resolved = append(*resolved, BoardResolved{Path: []any{"tiles", i, "tile"}, Type: packageTileType, ID: ref,
		Name: p.Title, Command: p.Command})
	return tile, ok
}

// checkParams checks a board's params against the tile's declared ones (P7): no unknown names,
// the required ones there, each of its type and one of its choices.
func (p packageTile) checkParams(params map[string]any, bad func(string, ...any)) bool {
	ok := true
	names := make([]boardItem, len(p.Params))
	for j, d := range p.Params {
		names[j] = boardItem{name: d.Name}
	}
	for k := range params {
		if !slices.ContainsFunc(p.Params, func(d packageTileParam) bool { return d.Name == k }) {
			msg := fmt.Sprintf("%s has no param %q", p.Title, k)
			if s := closestName(names, k); s != "" {
				msg += fmt.Sprintf(" (did you mean %s?)", s)
			}
			bad(msg, k)
			ok = false
		}
	}
	for _, d := range p.Params {
		v, present := params[d.Name]
		if !present || v == nil {
			if d.Required && d.Default == nil {
				bad(fmt.Sprintf("%s needs %q", p.Title, d.Name))
				ok = false
			}
			continue
		}
		if msg := d.check(v); msg != "" {
			bad(msg, d.Name)
			ok = false
		}
	}
	return ok
}

// check is a param value against its type and choices ("" when it fits).
func (d packageTileParam) check(v any) string {
	switch strings.ToLower(d.Type) {
	case "str", "string":
		if _, ok := v.(string); !ok {
			return d.Name + " is text"
		}
	case "int", "integer":
		if f, ok := v.(float64); !ok || f != math.Trunc(f) {
			return d.Name + " is a whole number"
		}
	case "float", "number":
		if _, ok := v.(float64); !ok {
			return d.Name + " is a number"
		}
	case "bool", "boolean":
		if _, ok := v.(bool); !ok {
			return d.Name + " is true or false"
		}
	}
	if len(d.Enum) == 0 || slices.ContainsFunc(d.Enum, func(e any) bool { return fmt.Sprint(e) == fmt.Sprint(v) }) {
		return ""
	}
	choices := make([]string, len(d.Enum))
	items := make([]boardItem, len(d.Enum))
	for j, e := range d.Enum {
		choices[j], items[j] = fmt.Sprint(e), boardItem{name: fmt.Sprint(e)}
	}
	msg := fmt.Sprintf("%s is one of %s", d.Name, strings.Join(choices, ", "))
	if s := closestName(items, fmt.Sprint(v)); s != "" {
		msg += fmt.Sprintf(" (did you mean %s?)", s)
	}
	return msg
}

// packageDocument is a stored package tile as text: a tile no node offers now reads removed, and
// a size its shape no longer allows is left out (it renders at the default, P8).
func (c *boardCatalog) packageDocument(t boardTile) map[string]any {
	out := map[string]any{"tile": t.Ref}
	if len(t.Params) > 0 {
		out["params"] = t.Params
	}
	if t.Node != "" {
		out["node"] = t.Node
	}
	p, found := c.packageTile(t.Ref)
	switch {
	case !found:
		out["removed"] = true
		out["size"] = t.Size
	case t.Size != p.Sizes[0] && slices.Contains(p.Sizes, t.Size):
		out["size"] = t.Size
	}
	return out
}

// packagePrompt lists the package tiles for the builder.
func (c *boardCatalog) packagePrompt() []string {
	var lines []string
	for _, p := range c.tiles {
		s := fmt.Sprintf("%s: %s (%s; sizes %s", p.ref(), p.Title, p.Shape, strings.Join(p.Sizes, ", "))
		var ps []string
		for _, d := range p.Params {
			x := d.Name
			if len(d.Enum) > 0 {
				var cs []string
				for _, e := range d.Enum {
					cs = append(cs, fmt.Sprint(e))
				}
				x += " = " + strings.Join(cs, " | ")
			}
			if d.Required && d.Default == nil {
				x += " (required)"
			}
			ps = append(ps, x)
		}
		if len(ps) > 0 {
			s += "; params: " + strings.Join(ps, ", ")
		}
		s += ")"
		if p.Description != "" {
			s += ". " + p.Description
		}
		lines = append(lines, s)
	}
	return lines
}
