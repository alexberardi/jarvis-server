package cc

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
	"github.com/alexberardi/jarvis-server/internal/modules/notifications"
)

// Clips of the areas marked "Record clips" (docs/cc/porch-feed.md D6): while a session runs on
// a camera with such an area, its video is buffered (porch.Clip, stream copy). When a confirmed
// person steps into one, the clip starts porchClipPreRoll before (from the keyframe before
// that), runs until no person has been in one for porchClipPostRoll, and stops at porchClipMax.
// It is saved as a plain MP4 in the household's Recordings folder (recordings_dir.go; the blob
// store without one) next to the visit's porch event, deleted with its snapshot by the
// retention sweep, and the household gets a push with the still and the clip.

// Variables so tests can shorten them. Defaults, not yet confirmed by the user (item 233).
var (
	porchClipPreRoll  = 5 * time.Second
	porchClipPostRoll = 5 * time.Second
	porchClipMax      = 60 * time.Second
)

// porchClipCategory is the inbox category (and push type) of a clip.
const porchClipCategory = "porch_clip"

// porchClipRun is the clip being recorded: the track that started it, the area it stepped into,
// the frame it was first seen there and when a person was last seen in a Record area.
type porchClipRun struct {
	owner int
	area  porch.Area
	still porch.Frame
	last  time.Time
}

// porchClipFile is a finished clip waiting for (or given) its visit's event.
type porchClipFile struct {
	mp4   []byte
	len   time.Duration
	area  porch.Area
	still porch.Frame
}

// recordAreas is the areas marked "Record clips".
func recordAreas(areas []porch.Area) []porch.Area {
	var out []porch.Area
	for _, a := range areas {
		if a.Record {
			out = append(out, a)
		}
	}
	return out
}

// clipPersonIn is the first confirmed person in seen standing in one of areas, if any.
func clipPersonIn(seen []porch.Track, confirmed func(int) bool, areas []porch.Area, w, h int) (porch.Track, porch.Area, bool) {
	for _, k := range seen {
		if !confirmed(k.ID) || porch.Family(k.Class) != "person" {
			continue
		}
		if id := porch.AreaOf(areas, k.Box, w, h); id != "" {
			for _, a := range areas {
				if a.ID == id {
					return k, a, true
				}
			}
		}
	}
	return porch.Track{}, porch.Area{}, false
}

// savePorchClip keeps a clip next to porch event id and tells the household: an inbox card with
// the still and the clip (kept as long as the camera's window), pushed.
func (m *Module) savePorchClip(ctx context.Context, hh, dev string, id int64, c porchClipFile) {
	// A plain MP4 in the household's Recordings folder; the blob store when there is none, or
	// jarvisd can't write there now (the card still gets its copy).
	var key string
	if dir := m.recordingsDir(ctx, hh); dir != "" {
		path, err := writeClipFile(dir, hh, fmt.Sprintf("%s-%d.mp4", m.now().Format("2006-01-02-150405"), id), c.mp4)
		if err != nil {
			m.deps.Log.Warn("porch: clip not saved in the Recordings folder, keeping it in the blob store", "entry", id, "dir", dir, "err", err)
		}
		key = path
	}
	if key == "" {
		if m.deps.Blobs == nil {
			return
		}
		key = fmt.Sprintf("porch/%s/%d.mp4", hh, id)
		if _, err := m.deps.Blobs.Put(ctx, key, bytes.NewReader(c.mp4), "video/mp4"); err != nil {
			m.deps.Log.Warn("porch: clip not kept", "entry", id, "err", err)
			return
		}
	}
	if _, err := m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_porch_events SET clip = ? WHERE id = ?`, key, id); err != nil {
		m.deps.Log.Warn("porch: clip not recorded on its entry", "entry", id, "err", err)
		_ = m.deletePorchMedia(ctx, key)
		return
	}
	m.deps.Log.Info("porch: clip kept", "device", dev, "entry", id, "area", c.area.ID, "seconds", c.len.Round(time.Second).Seconds(),
		"bytes", len(c.mp4))

	var camName, entity string
	_ = m.deps.DB.Read.QueryRowContext(ctx, `SELECT name, entity_id FROM cc_devices WHERE id = ? AND household_id = ?`,
		dev, hh).Scan(&camName, &entity)
	where := c.area.Kind
	if c.area.ID != c.area.Kind { // a second bin area is "bin-2": say which
		where = c.area.ID
	}
	title := "Someone at the " + where
	summary := fmt.Sprintf("%s: %d s of video from when someone was at the %s.", cmp.Or(camName, "A camera"), int(c.len.Round(time.Second).Seconds()), where)
	in := notifications.NewInboxItem{HouseholdID: hh, Title: title, Summary: summary, Body: summary, Category: porchClipCategory,
		Metadata: map[string]any{"entity_id": entity, "device_id": dev, "porch_event_id": id, "area": c.area.ID}}
	keep := time.Duration(m.cameraRetention(ctx, hh)) * 24 * time.Hour
	if up, ok := m.Notify.(inboxAttacher); ok && c.still.W > 0 {
		if a, err := up.UploadInboxAttachment(ctx, cameraAttachmentOwner, hh, "image/jpeg", bytes.NewReader(frameJPEG(c.still))); err == nil {
			in.AttachmentIDs = append(in.AttachmentIDs, a.ID)
		} else {
			m.deps.Log.Warn("porch: clip still not stored", "entry", id, "err", err)
		}
	}
	if up, ok := m.Notify.(fileAttacher); ok {
		// The card's copy expires with the camera's window too, so the inbox keeps no clip longer.
		if a, err := up.UploadServerFile(ctx, cameraAttachmentOwner, hh, fmt.Sprintf("%s-%d.mp4", c.area.ID, id), bytes.NewReader(c.mp4), keep); err == nil {
			in.AttachmentIDs = append(in.AttachmentIDs, a.ID)
		} else {
			m.deps.Log.Warn("porch: clip not attached to its card", "entry", id, "err", err)
		}
	}
	if len(in.AttachmentIDs) > 0 {
		in.AttachmentOwner = cameraAttachmentOwner
	}
	if _, err := m.postInboxItemWith(ctx, in, true, "household"); err != nil {
		m.deps.Log.Warn("porch: clip card not posted", "entry", id, "err", err)
	}
}
