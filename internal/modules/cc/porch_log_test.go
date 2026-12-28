package cc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
	"github.com/alexberardi/jarvis-server/internal/platform/blob"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// porchTrack follows boxes (one per frame) through a tracker and returns the visit it makes.
func porchTrack(t *testing.T, areas []porch.Area, boxes ...porch.Box) porch.Track {
	t.Helper()
	tr := porch.Tracker{Areas: areas, W: 640, H: 480}
	for n, b := range boxes {
		tr.Update(n, []porch.Box{b})
	}
	f := tr.Flush()
	if len(f) != 1 {
		t.Fatalf("tracks %+v", f)
	}
	return f[0]
}

type porchRow struct {
	ID                   int64
	Kind, Class, Areas   string
	Started, Ended, Snap string
	Still                bool
	Detail               *string
}

func porchRows(t *testing.T, e *env) []porchRow {
	t.Helper()
	rows, err := e.d.Read.Query(`SELECT id, kind, class, areas, started_at, ended_at, snapshot, still, detail
		FROM cc_porch_events ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []porchRow
	for rows.Next() {
		var r porchRow
		if err := rows.Scan(&r.ID, &r.Kind, &r.Class, &r.Areas, &r.Started, &r.Ended, &r.Snap, &r.Still, &r.Detail); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func porchCamera(t *testing.T, e *env, hh string) string {
	t.Helper()
	dev, err := addCamera(context.Background(), e.d, e.m.smart.cipher, hh, "Front door", "rtsp://127.0.0.1:1/x")
	if err != nil {
		t.Fatal(err)
	}
	return dev
}

// Someone walks up the path to the porch: one entry, a person, with the areas in order, the
// times of its first and last frames, and the best frame kept as a JPEG in the blob store.
func TestPorchLogWritesAVisitWithItsSnapshot(t *testing.T) {
	se := newSigEnv(t)
	dev := porchCamera(t, se.env, "hh1")
	areas := []porch.Area{
		{ID: "path", Kind: "path", Points: [][2]float64{{0, 0.5}, {1, 0.5}, {1, 0.8}, {0, 0.8}}},
		{ID: "porch", Kind: "porch", Points: [][2]float64{{0, 0.8}, {1, 0.8}, {1, 1}, {0, 1}}},
	}
	walker := func(bottom float32) porch.Box {
		return porch.Box{X0: 300, X1: 340, Y0: bottom - 120, Y1: bottom, Class: "person", Score: 0.9}
	}
	k := porchTrack(t, areas, walker(300), walker(340), walker(400), walker(440))
	start := se.clock()
	snap := porch.Frame{W: 2, H: 2, RGB: make([]byte, 12)}
	id, err := se.m.logPorchVisit(context.Background(), "hh1", dev, porchVisit{
		Track: k, W: 640, H: 480, Started: start, Ended: start.Add(3 * time.Second), Snapshot: &snap, Score: 0.9,
	})
	if err != nil {
		t.Fatal(err)
	}
	rows := porchRows(t, se.env)
	if len(rows) != 1 || rows[0].ID != id || rows[0].Kind != "person" || rows[0].Areas != `["path","porch"]` ||
		rows[0].Started != dbTime(start) || rows[0].Ended != dbTime(start.Add(3*time.Second)) || rows[0].Detail == nil {
		t.Fatalf("rows %+v", rows)
	}
	rc, info, err := se.m.deps.Blobs.Get(context.Background(), rows[0].Snap)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if info.ContentType != "image/jpeg" || len(b) < 2 || b[0] != 0xFF || b[1] != 0xD8 {
		t.Fatalf("snapshot %+v, % x", info, b[:min(4, len(b))])
	}
}

// A car parked in the driveway is one entry however many sessions see it (success criterion 2):
// a still vehicle where an earlier still entry's vehicle stood extends that entry; once it
// drives off (gone, not still) the entry ends there. A car elsewhere, or a person standing in
// the same place, is an entry of its own.
func TestPorchLogKeepsAParkedCarAsOneEntry(t *testing.T) {
	se := newSigEnv(t)
	dev := porchCamera(t, se.env, "hh1")
	ctx := context.Background()
	car := porch.Box{X0: 500, X1: 620, Y0: 240, Y1: 310, Class: "car", Score: 0.9}
	parked := porchTrack(t, nil, car, car, car)
	t0 := se.clock()
	log := func(k porch.Track, still bool, at time.Time) int64 {
		t.Helper()
		id, err := se.m.logPorchVisit(ctx, "hh1", dev, porchVisit{Track: k, W: 640, H: 480, Started: at, Ended: at.Add(20 * time.Second), Still: still})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := log(parked, true, t0)
	nudged := car
	nudged.X0, nudged.Class = 505, "truck" // the detector flips car/truck and the box moves a little
	if again := log(porchTrack(t, nil, nudged, nudged, nudged), true, t0.Add(time.Hour)); again != first {
		t.Fatalf("a second session made entry %d, want %d extended", again, first)
	}
	if off := log(parked, false, t0.Add(2*time.Hour)); off != first {
		t.Fatalf("driving off made entry %d", off)
	}
	rows := porchRows(t, se.env)
	if len(rows) != 1 || rows[0].Still || rows[0].Ended != dbTime(t0.Add(2*time.Hour+20*time.Second)) {
		t.Fatalf("rows %+v", rows)
	}
	// Gone now: the next car there is a new visit.
	if next := log(parked, true, t0.Add(3*time.Hour)); next == first {
		t.Fatal("a car after the first left joined its entry")
	}
	other := porch.Box{X0: 20, X1: 140, Y0: 240, Y1: 310, Class: "car", Score: 0.9}
	log(porchTrack(t, nil, other, other, other), true, t0.Add(3*time.Hour))
	person := porch.Box{X0: 540, X1: 580, Y0: 200, Y1: 310, Class: "person", Score: 0.9}
	log(porchTrack(t, nil, person, person, person), true, t0.Add(3*time.Hour))
	if n := len(porchRows(t, se.env)); n != 4 {
		t.Fatalf("%d entries, want 4", n)
	}
}

// After the household's window the sweep deletes an entry's snapshot and detail and keeps the
// one-line row (D4); a household with a longer window keeps its entries whole.
func TestPorchSweepKeepsOnlyTheRowAfterTheWindow(t *testing.T) {
	se := newSigEnv(t)
	ctx := context.Background()
	short, long := porchCamera(t, se.env, "hh1"), porchCamera(t, se.env, "hh2")
	if err := se.m.settings.Set(ctx, settingCameraRetention, int64(60), settings.Scope{HouseholdID: "hh2"}); err != nil {
		t.Fatal(err)
	}
	person := porch.Box{X0: 300, X1: 340, Y0: 200, Y1: 320, Class: "person", Score: 0.9}
	k := porchTrack(t, nil, person, person)
	snap := porch.Frame{W: 2, H: 2, RGB: make([]byte, 12)}
	at := se.clock()
	for _, c := range []struct{ hh, dev string }{{"hh1", short}, {"hh2", long}} {
		if _, err := se.m.logPorchVisit(ctx, c.hh, c.dev, porchVisit{Track: k, W: 640, H: 480, Started: at, Ended: at, Snapshot: &snap}); err != nil {
			t.Fatal(err)
		}
	}
	before := porchRows(t, se.env)
	clip := fmt.Sprintf("porch/hh1/%d.mp4", before[0].ID) // a Record clips area's clip (D6) goes with the snapshot
	if _, err := se.m.deps.Blobs.Put(ctx, clip, strings.NewReader("mp4"), "video/mp4"); err != nil {
		t.Fatal(err)
	}
	if _, err := se.d.Write.Exec(`UPDATE cc_porch_events SET clip = ? WHERE id = ?`, clip, before[0].ID); err != nil {
		t.Fatal(err)
	}

	se.advance(29 * 24 * time.Hour)
	if err := se.m.sweepPorch(ctx); err != nil {
		t.Fatal(err)
	}
	if rows := porchRows(t, se.env); rows[0].Detail == nil || rows[0].Snap == "" {
		t.Fatalf("stripped inside the window: %+v", rows[0])
	}

	se.advance(2 * 24 * time.Hour) // 31 days: past hh1's 30, inside hh2's 60
	if err := se.m.sweepPorch(ctx); err != nil {
		t.Fatal(err)
	}
	rows := porchRows(t, se.env)
	if len(rows) != 2 || rows[0].Detail != nil || rows[0].Snap != "" || rows[0].Kind != "person" || rows[0].Started != before[0].Started {
		t.Fatalf("hh1 after its window: %+v", rows[0])
	}
	if _, _, err := se.m.deps.Blobs.Get(ctx, before[0].Snap); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("hh1's snapshot is still stored: %v", err)
	}
	var left string
	if err := se.d.Read.QueryRow(`SELECT clip FROM cc_porch_events WHERE id = ?`, before[0].ID).Scan(&left); err != nil || left != "" {
		t.Fatalf("hh1's clip key after its window: %q %v", left, err)
	}
	if _, _, err := se.m.deps.Blobs.Get(ctx, clip); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("hh1's clip is still stored: %v", err)
	}
	if rows[1].Detail == nil || rows[1].Snap == "" {
		t.Fatalf("hh2 stripped inside its 60 days: %+v", rows[1])
	}
	var d porchDetail
	if err := json.Unmarshal([]byte(*rows[1].Detail), &d); err != nil || d.Hits != 2 {
		t.Fatalf("detail %v %+v", err, d)
	}
}
