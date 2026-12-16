package cc

import (
	"context"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/faces"
)

// The doorbell tile (docs/BOARDS.md Q25): one camera's latest ring or door visit, as the doorbell
// card it posted to the viewer's inbox (its title, time and picture; tapping opens the card), and
// the visitor's name when a member's or guest's face was recognised at that camera then. Read per
// request in tile-data, like the inbox tile.

// doorbellNameWindow is how far from a card's time a recognised face on the same camera still
// names its visitor: a press comes during the visit, a door visit's card after the talk.
const doorbellNameWindow = 5 * time.Minute

// doorbellTileData is the board's doorbell tiles' entries for viewer uid.
func (m *Module) doorbellTileData(ctx context.Context, hh string, uid int64, tiles []boardTile) []map[string]any {
	var out []map[string]any
	for i, t := range tiles {
		if t.Type != "doorbell" {
			continue
		}
		e := map[string]any{"index": i, "ref": t.Ref}
		out = append(out, e)
		if m.Inbox == nil {
			e["state"], e["error"] = tileError, "The inbox isn't available"
			continue
		}
		card, err := m.Inbox.LatestDoorbell(ctx, hh, uid, t.Ref)
		if err != nil {
			m.deps.Log.Warn("cc: doorbell tile read failed", "household", hh, "err", err)
			e["state"], e["error"] = tileError, "The doorbell couldn't be read"
			continue
		}
		data := map[string]any{"shape": "doorbell", "event": nil}
		if card != nil {
			ev := map[string]any{"id": card.ID, "title": card.Title, "summary": card.Summary,
				"created_at": card.CreatedAt, "snapshot_id": card.SnapshotID}
			if name := m.doorbellVisitor(ctx, hh, t.Ref, card.CreatedAt); name != "" {
				ev["name"] = name
			}
			data["event"] = ev
		}
		e["state"], e["data"] = tileReady, data
	}
	return out
}

// doorbellVisitor is the member or guest recognised at camera dev around a card's time, or "".
// Two different people then is no name: a wrong name is worse than none (faces.md).
func (m *Module) doorbellVisitor(ctx context.Context, hh, dev, at string) string {
	when, ok := parseQueryTime(at)
	if !ok {
		return ""
	}
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT s.kind, s.person_id, e.started_at, e.ended_at
		FROM cc_face_sightings s JOIN cc_porch_events e ON e.id = s.event_id
		WHERE s.household_id = ? AND e.device_id = ? AND s.kind IN ('member', 'guest')
		ORDER BY e.ended_at DESC LIMIT 20`, hh, dev)
	if err != nil {
		m.deps.Log.Warn("cc: doorbell visitor read failed", "household", hh, "err", err)
		return ""
	}
	defer rows.Close()
	var who *faceWho
	for rows.Next() {
		var w faceWho
		var started, ended string
		if rows.Scan(&w.kind, &w.id, &started, &ended) != nil {
			return ""
		}
		s, ok1 := parseQueryTime(started)
		en, ok2 := parseQueryTime(ended)
		if !ok1 || !ok2 || when.Before(s.Add(-doorbellNameWindow)) || when.After(en.Add(doorbellNameWindow)) {
			continue
		}
		if who != nil && *who != w {
			return "" // two people at the door then
		}
		who = &w
	}
	if who == nil || rows.Err() != nil {
		return ""
	}
	return m.faceName(ctx, hh, faces.Enrolled{Kind: who.kind, PersonID: who.id})
}

type faceWho struct{ kind, id string }
