package cc

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera/cameratest"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// porchFFmpeg is JARVIS_FFMPEG, else an ffmpeg on PATH; the test skips without one.
func porchFFmpeg(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("JARVIS_FFMPEG"); p != "" {
		return p
	}
	p, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg (set JARVIS_FFMPEG)")
	}
	return p
}

// A camera event from a camera with porch feed on opens a session that decodes the camera's
// stream; the module's end closes it. Another camera's event, porch feed off, and a kind that
// isn't a trigger open nothing (D2).
func TestPorchSessionDecodesTheCameraAfterAnEvent(t *testing.T) {
	ffmpeg := porchFFmpeg(t)
	se := newSigEnv(t)
	se.auth.addUser(5, "hh1", authn.RoleMember)
	n := se.createNode("n1", "hh1")
	ctx := context.Background()
	on, err := addCamera(ctx, se.d, se.m.smart.cipher, "hh1", "Porch", cameratest.Serve(t))
	if err != nil {
		t.Fatal(err)
	}
	off, err := addCamera(ctx, se.d, se.m.smart.cipher, "hh1", "Garage", cameratest.Serve(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := se.d.Write.Exec(`INSERT INTO cc_porch_cameras (device_id, household_id, enabled, updated_at)
		VALUES (?, 'hh1', 1, 'now'), (?, 'hh1', 0, 'now')`, on, off); err != nil {
		t.Fatal(err)
	}

	run, stop := context.WithCancel(ctx)
	defer stop()
	frames := make(chan porch.Frame, 64)
	ended := make(chan porchSummary, 4)
	se.m.porch.mu.Lock()
	se.m.porch.ctx, se.m.porch.frame = run, func(f porch.Frame) {
		select {
		case frames <- f:
		default:
		}
	}
	se.m.porch.ended = func(s porchSummary) { ended <- s }
	se.m.porch.mu.Unlock()
	se.m.FFmpeg = func() (string, bool) { return ffmpeg, true }

	event := func(kind, dev string) {
		var entity string
		if err := se.d.Read.QueryRow(`SELECT entity_id FROM cc_devices WHERE id = ?`, dev).Scan(&entity); err != nil {
			t.Fatal(err)
		}
		b := signal(kind, "camera:"+entity+":"+kind, nil)
		delete(b["signal"].(map[string]any), "summary")
		b["data"] = map[string]any{"entity_id": entity, "protocol": "rtsp", "at": "2026-12-06T18:00:00+00:00", "detail": map[string]any{}}
		se.do("POST", "/api/v0/signals", b, n.h()).want(200)
	}

	event("camera.online", on)  // not a trigger
	event("camera.motion", off) // porch feed off
	event("camera.motion", on)
	select {
	case f := <-frames:
		if f.W != porch.Width || f.H != porch.Width || len(f.RGB) != f.W*f.H*3 { // the test clip is square
			t.Fatalf("frame %dx%d, %d bytes", f.W, f.H, len(f.RGB))
		}
	case s := <-ended:
		t.Fatalf("the session ended before a frame: %+v", s)
	case <-time.After(30 * time.Second):
		t.Fatal("no frame from the camera with porch feed on")
	}
	event("camera.person", on) // extends the running session: no second one

	stop()
	select {
	case s := <-ended:
		if s.Device != on || s.Frames == 0 || s.Err != nil {
			t.Fatalf("summary %+v", s)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the session did not end with the module")
	}
	se.m.tasks.Wait()
	select {
	case s := <-ended:
		t.Fatalf("a second session ran: %+v", s)
	default:
	}
	se.m.porch.mu.Lock()
	left := len(se.m.porch.byDev)
	se.m.porch.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d sessions still listed", left)
	}
}
