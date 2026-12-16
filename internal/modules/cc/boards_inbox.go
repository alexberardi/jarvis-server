package cc

import (
	"context"

	"github.com/alexberardi/jarvis-server/internal/modules/notifications"
)

// The inbox tile (docs/BOARDS.md Q23, Q24): the viewer's own unread inbox items, newest first,
// as their inbox shows them, so a Household board shows each member their own. Its data is
// read per request in tile-data, like a device chart's; nothing is cached or fetched from a node.

// InboxReader is the notifications module's read for it.
type InboxReader interface {
	UnreadInbox(ctx context.Context, householdID string, userID int64, highOnly bool, limit int) ([]notifications.UnreadItem, int, error)
	// LatestDoorbell is a camera's newest doorbell card the user sees (the doorbell tile, Q25).
	LatestDoorbell(ctx context.Context, householdID string, userID int64, deviceID string) (*notifications.DoorbellItem, error)
}

// inboxTileRows is how many items a tile lists by size; the rest are "and N more".
var inboxTileRows = map[string]int{"wide": 3, "large": 6}

// inboxTileData is the board's inbox tiles' entries for viewer uid.
func (m *Module) inboxTileData(ctx context.Context, hh string, uid int64, tiles []boardTile) []map[string]any {
	var out []map[string]any
	for i, t := range tiles {
		if t.Type != "inbox" {
			continue
		}
		e := map[string]any{"index": i, "ref": "inbox"}
		out = append(out, e)
		if m.Inbox == nil {
			e["state"], e["error"] = tileError, "The inbox isn't available"
			continue
		}
		items, total, err := m.Inbox.UnreadInbox(ctx, hh, uid, t.Priority == "high", inboxTileRows[t.Size])
		if err != nil {
			m.deps.Log.Warn("cc: inbox tile read failed", "household", hh, "err", err)
			e["state"], e["error"] = tileError, "The inbox couldn't be read"
			continue
		}
		e["state"] = tileReady
		e["data"] = map[string]any{"shape": "inbox", "items": items, "total": total}
	}
	return out
}
