package nodesettings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
)

// Board tiles (docs/PACKAGE-TILES.md): jarvisd asks a node for one package tile's data on
// jarvis/nodes/{id}/tiles/data ({correlation_id, command_name, tile_id, params, user_id}) and
// waits on …/response/{correlation_id}. The command's get_tile_data runs in the sidecar as the
// viewer, read-only, like a context query. The tiles themselves are declared in each command's
// schema (board_tiles), which report_tools already carries.

// TopicTiles is the subscription for tile data requests.
const TopicTiles = "tiles/data"

// The codes of a failed answer, for the board's error (P8).
const (
	TileNotInstalled = "not_installed" // no such command here, or the household switched it off
	TileUnsupported  = "unsupported"   // the node's SDK predates board tiles
	TileFailed       = "failed"        // an unknown tile, bad params, data that doesn't fit, or tile_data raising
)

// TileError is a tile request the command answered with a failure.
type TileError struct{ Code, Message string }

func (e *TileError) Error() string { return e.Message }

// TileSource runs a command's get_tile_data (the sidecar's).
type TileSource interface {
	TileData(ctx context.Context, command, tileID string, params json.RawMessage, userID *int64) (json.RawMessage, error)
}

// Tiles answers tile data requests for one node.
type Tiles struct {
	Store  *Store     // the household's on/off switches; nil: every command is on
	Source TileSource // nil: no packages
	Log    *slog.Logger
}

func tileFail(code, msg string) map[string]any {
	return map[string]any{"ok": false, "code": code, "error": msg}
}

// Handle answers one request: the response topic and body, or "" for a payload with nothing to
// answer to. Every other failure is an answer, so the board shows an error instead of waiting.
func (t *Tiles) Handle(ctx context.Context, topic string, payload []byte) (string, []byte) {
	var p struct {
		CorrelationID string          `json:"correlation_id"`
		Command       string          `json:"command_name"`
		TileID        string          `json:"tile_id"`
		Params        json.RawMessage `json:"params"`
		UserID        any             `json:"user_id"`
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	if dec.Decode(&p) != nil || p.CorrelationID == "" || strings.ContainsAny(p.CorrelationID, "/+#") {
		t.Log.Warn("tiles: no correlation id; ignored")
		return "", nil
	}
	resp := t.answer(ctx, p.Command, p.TileID, p.Params, userID(p.UserID))
	body, err := json.Marshal(resp)
	switch {
	case err != nil:
		body, _ = json.Marshal(tileFail(TileFailed, "tile data was not serialisable"))
	case len(body) > MaxContextResponse:
		t.Log.Warn("tiles: answer too large", "command", p.Command, "tile", p.TileID, "size", len(body))
		body, _ = json.Marshal(tileFail(TileFailed, "tile data too large"))
	}
	return topic + "/response/" + p.CorrelationID, body
}

func (t *Tiles) answer(ctx context.Context, command, tileID string, params json.RawMessage, uid *int64) (resp map[string]any) {
	defer func() {
		if r := recover(); r != nil {
			t.Log.Error("tiles: handler crashed", "command", command, "err", r)
			resp = tileFail(TileFailed, fmt.Sprintf("tile handler failed: %v", r))
		}
	}()
	if command == "" || tileID == "" {
		return tileFail(TileFailed, "command_name and tile_id are required")
	}
	if t.Source == nil || (t.Store != nil && !t.Store.Enabled(command)) {
		return tileFail(TileNotInstalled, fmt.Sprintf("command '%s' not installed", command))
	}
	if len(params) == 0 || string(params) == "null" {
		params = json.RawMessage("{}")
	} else if params[0] != '{' {
		return tileFail(TileFailed, "params must be an object")
	}
	data, err := t.Source.TileData(ctx, command, tileID, params, uid)
	var te *TileError
	switch {
	case errors.As(err, &te):
		t.Log.Info("tiles: tile failed", "command", command, "tile", tileID, "code", te.Code, "err", te.Message)
		return tileFail(te.Code, te.Message)
	case err != nil:
		t.Log.Warn("tiles: no data", "command", command, "tile", tileID, "err", err)
		return tileFail(TileFailed, err.Error())
	}
	return map[string]any{"ok": true, "command_name": command, "tile_id": tileID, "data": data}
}
