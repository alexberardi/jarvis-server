package cc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"time"

	"golang.org/x/image/draw"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
	"github.com/alexberardi/jarvis-server/internal/platform/queue"
	"github.com/alexberardi/jarvis-server/internal/platform/scheduler"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// Porch-feed's event log (docs/cc/porch-feed.md step 4): each visit a session followed becomes a
// row of cc_porch_events with its best frame in the blob store. Features (faces, the door
// screener, "who's been by today?") read the log; nothing here has a route of its own yet. A
// parked vehicle is one entry across sessions (success criterion 2): a still vehicle that was
// in the same place at the end of an earlier session extends that entry. After the household's
// retention window (D4, door D9's one setting for everything the cameras keep) the daily sweep
// deletes an entry's snapshot and detail and keeps the one-line row.

const (
	settingCameraRetention = "cameras.retention_days"
	defaultCameraRetention = 30

	porchSweepJob  = "cc.porch_sweep"
	porchSweepCron = "23 4 * * *" // daily, UTC
)

func porchDefinitions() []settings.Definition {
	return []settings.Definition{
		{Key: settingCameraRetention, Category: "cameras", Screen: settings.ScreenCameras, Type: settings.Int, Default: int64(defaultCameraRetention),
			Description: "Days what the cameras saw is kept in full (snapshots and details); after that only a one-line record of each visit stays.",
			Validate: func(v any) error {
				if n, ok := v.(int64); ok && (n < 1 || n > 3650) {
					return errors.New("must be 1 to 3650 days")
				}
				return nil
			}},
	}
}

// porchVisit is a finished track and what the session saw of it.
type porchVisit struct {
	Track          porch.Track
	W, H           int // the frames' size
	Started, Ended time.Time
	Still          bool         // still there, unmoved, when the session closed
	Snapshot       *porch.Frame // its best frame; nil without one
	Score          float32      // the detector's score in that frame
}

// porchDetail is the detail column.
type porchDetail struct {
	Box   [4]float32 `json:"box"` // where it was first seen, 0..1 of the picture
	Hits  int        `json:"hits"`
	Score float32    `json:"score"`
}

func normBox(b porch.Box, w, h int) [4]float32 {
	fw, fh := float32(max(w, 1)), float32(max(h, 1))
	return [4]float32{b.X0 / fw, b.Y0 / fh, b.X1 / fw, b.Y1 / fh}
}

func boxOf(n [4]float32) porch.Box { return porch.Box{X0: n[0], Y0: n[1], X1: n[2], Y1: n[3]} }

// porchStillMatch: a still vehicle in an earlier entry is the same parked vehicle when the
// smaller of the two boxes lies this much inside the other.
const porchStillMatch = 0.8

// logPorchVisit writes a visit to the log, or extends the entry of the parked vehicle it is.
// It returns the entry's id.
func (m *Module) logPorchVisit(ctx context.Context, hh, dev string, v porchVisit) (int64, error) {
	kind := porch.Family(v.Track.Class)
	first := normBox(v.Track.FirstBox(), v.W, v.H)
	if kind == "vehicle" {
		id, ok, err := m.extendParked(ctx, dev, first, v)
		if err != nil || ok {
			return id, err
		}
	}
	areas, _ := json.Marshal(nonNil(v.Track.Areas))
	detail, _ := json.Marshal(porchDetail{Box: first, Hits: v.Track.Hits, Score: v.Score})
	res, err := m.deps.DB.Write.ExecContext(ctx, `INSERT INTO cc_porch_events
		(household_id, device_id, kind, class, areas, started_at, ended_at, still, detail, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		hh, dev, kind, v.Track.Class, string(areas), dbTime(v.Started), dbTime(v.Ended), v.Still, string(detail), dbTime(m.now()))
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil || v.Snapshot == nil || m.deps.Blobs == nil {
		return id, err
	}
	key := fmt.Sprintf("porch/%s/%d.jpg", hh, id)
	if _, err := m.deps.Blobs.Put(ctx, key, bytes.NewReader(frameJPEG(*v.Snapshot)), "image/jpeg"); err != nil {
		m.deps.Log.Warn("porch: snapshot not kept", "entry", id, "err", err)
		return id, nil
	}
	_, err = m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_porch_events SET snapshot = ? WHERE id = ?`, key, id)
	return id, err
}

// extendParked finds the camera's latest still vehicle entries; when one is where this vehicle
// was first seen, it is the same parked vehicle: its entry now ends with this visit (and stays
// still or not, as the vehicle is now). Entries already swept (no detail) are left alone.
func (m *Module) extendParked(ctx context.Context, dev string, first [4]float32, v porchVisit) (int64, bool, error) {
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT id, detail FROM cc_porch_events
		WHERE device_id = ? AND kind = 'vehicle' AND still = 1 AND detail IS NOT NULL
		ORDER BY ended_at DESC LIMIT 8`, dev)
	if err != nil {
		return 0, false, err
	}
	var match int64
	for rows.Next() {
		var id int64
		var raw string
		if err := rows.Scan(&id, &raw); err != nil {
			rows.Close()
			return 0, false, err
		}
		var d porchDetail
		if json.Unmarshal([]byte(raw), &d) == nil && porch.Cover(boxOf(d.Box), boxOf(first)) > porchStillMatch {
			match = id
			break
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil || match == 0 {
		return 0, false, err
	}
	_, err = m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_porch_events SET ended_at = ?, still = ? WHERE id = ?`,
		dbTime(v.Ended), v.Still, match)
	return match, err == nil, err
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// frameJPEG encodes a decoded frame, at most porch.Width wide (a camera decoded at its own
// size for faces still keeps a small snapshot).
func frameJPEG(f porch.Frame) []byte {
	var img image.Image = frameImage(f)
	if f.W > porch.Width {
		small := image.NewRGBA(image.Rect(0, 0, porch.Width, f.H*porch.Width/f.W))
		draw.ApproxBiLinear.Scale(small, small.Bounds(), img, img.Bounds(), draw.Src, nil)
		img = small
	}
	var b bytes.Buffer
	_ = jpeg.Encode(&b, img, &jpeg.Options{Quality: 85})
	return b.Bytes()
}

func frameImage(f porch.Frame) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, f.W, f.H))
	for i, j := 0, 0; i+2 < len(f.RGB) && j+3 < len(img.Pix); i, j = i+3, j+4 {
		img.Pix[j], img.Pix[j+1], img.Pix[j+2], img.Pix[j+3] = f.RGB[i], f.RGB[i+1], f.RGB[i+2], 255
	}
	return img
}

// cameraRetention is the household's window in days (the default when unset or invalid).
func (m *Module) cameraRetention(ctx context.Context, hh string) int {
	if m.settings == nil {
		return defaultCameraRetention
	}
	n := m.settings.Int(ctx, settingCameraRetention, settings.Scope{HouseholdID: hh})
	if n < 1 {
		return defaultCameraRetention
	}
	return int(n)
}

// sweepPorch strips every entry older than its household's window to its one-line row: the
// snapshot is deleted from the blob store, the detail cleared (D4).
func (m *Module) sweepPorch(ctx context.Context) error {
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT DISTINCT household_id FROM cc_porch_events WHERE detail IS NOT NULL`)
	if err != nil {
		return err
	}
	var hhs []string
	for rows.Next() {
		var hh string
		if err := rows.Scan(&hh); err != nil {
			rows.Close()
			return err
		}
		hhs = append(hhs, hh)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	stripped := 0
	for _, hh := range hhs {
		cutoff := m.now().AddDate(0, 0, -m.cameraRetention(ctx, hh))
		n, err := m.stripPorchBefore(ctx, hh, cutoff)
		if err != nil {
			return err
		}
		stripped += n
	}
	if stripped > 0 {
		m.deps.Log.Info("cc: porch log entries past their window stripped", "count", stripped)
	}
	return nil
}

func (m *Module) stripPorchBefore(ctx context.Context, hh string, cutoff time.Time) (int, error) {
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT id, snapshot, clip FROM cc_porch_events
		WHERE household_id = ? AND detail IS NOT NULL AND ended_at < ?`, hh, dbTime(cutoff))
	if err != nil {
		return 0, err
	}
	type old struct {
		id        int64
		key, clip string
	}
	var olds []old
	for rows.Next() {
		var o old
		if err := rows.Scan(&o.id, &o.key, &o.clip); err != nil {
			rows.Close()
			return 0, err
		}
		olds = append(olds, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, o := range olds {
		// The picture and clip go first: a failed delete leaves the row to try again tomorrow.
		for _, key := range []string{o.key, o.clip} {
			if key != "" && m.deps.Blobs != nil {
				if err := m.deps.Blobs.Delete(ctx, key); err != nil { // a missing file is no error
					return 0, fmt.Errorf("porch snapshot %s: %w", key, err)
				}
			}
		}
		if _, err := m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_porch_events SET snapshot = '', clip = '', detail = NULL
			WHERE id = ?`, o.id); err != nil {
			return 0, err
		}
	}
	return len(olds), nil
}

func (m *Module) registerPorchLog(_ *http.ServeMux) {
	if m.deps.Queue != nil {
		m.deps.Queue.Register(porchSweepJob, queue.Handler{Run: func(ctx context.Context, _ queue.Job) ([]byte, error) {
			return nil, errors.Join(m.sweepPorch(ctx), m.sweepStrangers(ctx))
		}, Concurrency: 1})
	}
}

// startPorchLog schedules the daily sweep (a trigger, not a loop, like recordings').
func (m *Module) startPorchLog(ctx context.Context) error {
	m.background("face light backfill", func() {
		if err := m.backfillFaceLight(ctx); err != nil && ctx.Err() == nil {
			m.deps.Log.Warn("porch: faces not tagged with their light", "err", err)
		}
	})
	if m.deps.Scheduler == nil {
		return nil
	}
	return m.deps.Scheduler.Ensure(ctx, scheduler.Trigger{
		Name: porchSweepJob, Kind: scheduler.KindCron, JobType: porchSweepJob,
		Spec: scheduler.Spec{Cron: porchSweepCron},
	})
}
