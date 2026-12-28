package cc

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bluenviron/mediacommon/v2/pkg/formats/pmp4"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera/cameratest"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
)

// countedPerson finds a person standing low in the picture (the bin area below) in its first
// `for` detections, then nothing.
type countedPerson struct {
	n    *atomic.Int32
	upTo int32
}

func (d countedPerson) Detect(f porch.Frame) ([]porch.Box, error) {
	if d.n.Add(1) > d.upTo {
		return nil, nil
	}
	w, h := float32(f.W), float32(f.H)
	return []porch.Box{{X0: 0.45 * w, X1: 0.55 * w, Y0: 0.6 * h, Y1: 0.95 * h, Class: "person", Score: 0.9}}, nil
}

func (countedPerson) Close() {}

// A person in an area marked "Record clips" leaves a clip of the camera's own video (stream
// copy, a playable MP4 from a keyframe) next to their visit's porch event, and a push with the
// still and the clip; the same visit in an area without the mark keeps no clip and sends nothing.
// Both ways a clip waits for its visit: finished before the visit is logged (no post-roll), and
// finished after (a post-roll outlasting the track, cut when the session ends).
func TestPorchClipOfARecordArea(t *testing.T) {
	ffmpeg := porchFFmpeg(t)
	se := newSigEnv(t)
	ctx := context.Background()
	dev, err := addCamera(ctx, se.d, se.m.smart.cipher, "hh1", "Curb", cameratest.Serve(t))
	if err != nil {
		t.Fatal(err)
	}
	var entity string
	if err := se.d.Read.QueryRow(`SELECT entity_id FROM cc_devices WHERE id = ?`, dev).Scan(&entity); err != nil {
		t.Fatal(err)
	}
	pre, post, maxLen, quiet := porchClipPreRoll, porchClipPostRoll, porchClipMax, porchQuiet
	t.Cleanup(func() { porchClipPreRoll, porchClipPostRoll, porchClipMax, porchQuiet = pre, post, maxLen, quiet })
	// The test camera's RTP clock runs 20 times faster than the wall clock: no cap here (the cap
	// has its own test, TestClipStopsAtMax).
	porchClipPreRoll, porchClipMax, porchQuiet = 2*time.Second, time.Hour, 3*time.Second
	se.m.FFmpeg = func() (string, bool) { return ffmpeg, true }
	se.m.DetectorModel = func(context.Context) (string, bool) { return "/fake/yolox.onnx", true }
	se.m.porch.mu.Lock()
	se.m.porch.sessionDetect = func() boxFinder { return countedPerson{n: new(atomic.Int32), upTo: 8} }
	se.m.porch.mu.Unlock()

	visit := func(record bool, postRoll time.Duration) (clip string) {
		t.Helper()
		porchClipPostRoll = postRoll
		areas := `[{"id":"bin","kind":"bin","points":[[0,0.5],[1,0.5],[1,1],[0,1]]}]`
		if record {
			areas = strings.Replace(areas, `}]`, `,"record":true}]`, 1)
		}
		if _, err := se.d.Write.Exec(`INSERT INTO cc_porch_cameras (device_id, household_id, enabled, areas, updated_at)
			VALUES (?, 'hh1', 1, ?, 'now') ON CONFLICT (device_id) DO UPDATE SET areas = excluded.areas`, dev, areas); err != nil {
			t.Fatal(err)
		}
		se.m.porchWake("hh1", entity, false) // the session, to its end
		var n int
		if err := se.d.Read.QueryRow(`SELECT COUNT(*), COALESCE(MAX(clip), '') FROM cc_porch_events
			WHERE id = (SELECT MAX(id) FROM cc_porch_events)`).Scan(&n, &clip); err != nil || n != 1 {
			t.Fatalf("no visit logged: %v", err)
		}
		return clip
	}

	if clip := visit(false, 0); clip != "" || len(se.items()) != 0 {
		t.Fatalf("an area without Record clips: clip %q, %d cards", clip, len(se.items()))
	}
	for i, postRoll := range []time.Duration{0, time.Hour} {
		clip := visit(true, postRoll)
		if clip == "" {
			t.Fatalf("post-roll %v: no clip on the visit", postRoll)
		}
		rc, info, err := se.m.deps.Blobs.Get(ctx, clip)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		var p pmp4.Presentation
		if err := p.Unmarshal(bytes.NewReader(b)); err != nil || info.ContentType != "video/mp4" {
			t.Fatalf("clip %s (%s) doesn't parse: %v", clip, info.ContentType, err)
		}
		if len(p.Tracks) != 1 || len(p.Tracks[0].Samples) < 2 || p.Tracks[0].Samples[0].IsNonSyncSample {
			t.Fatalf("clip tracks %+v", p.Tracks)
		}
		items := se.items()
		if len(items) != i+1 {
			t.Fatalf("%d cards after %d clips", len(items), i+1)
		}
		in := items[i]
		if in.Title != "Someone at the bin" || in.Category != porchClipCategory || len(in.AttachmentIDs) != 2 || in.AttachmentOwner != cameraAttachmentOwner {
			t.Fatalf("card %+v", in)
		}
	}
	se.notify.mu.Lock()
	ups := se.notify.uploads
	se.notify.mu.Unlock()
	if len(ups) != 4 || ups[0].contentType != "image/jpeg" || !strings.HasSuffix(ups[1].contentType, ".mp4") || !strings.HasPrefix(ups[1].body[4:], "ftyp") {
		t.Fatalf("uploads: %d, first two %q %q", len(ups), ups[0].contentType, ups[1].contentType)
	}
}
