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
// stream; the module's end closes it. Another camera's event, porch feed off, a kind that isn't
// a trigger and no detector installed open nothing (D2, D5).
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
	// A model that doesn't load (and no home for the native libraries): the session falls back to
	// decoding only, so this test needs no YOLOX (the detector has its own tests).
	se.m.DetectorModel = func(context.Context) (string, bool) { return "/nonexistent/yolox.onnx", true }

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

	// No detector installed: nothing is decoded (D5).
	model := se.m.DetectorModel
	se.m.DetectorModel = func(context.Context) (string, bool) { return "", false }
	var entity string
	if err := se.d.Read.QueryRow(`SELECT entity_id FROM cc_devices WHERE id = ?`, on).Scan(&entity); err != nil {
		t.Fatal(err)
	}
	se.m.porchWake("hh1", entity, false) // what an event runs in the background, here to its end
	select {
	case f := <-frames:
		t.Fatalf("decoded without a detector: %dx%d", f.W, f.H)
	case s := <-ended:
		t.Fatalf("a session ran without a detector: %+v", s)
	default:
	}
	se.m.DetectorModel = model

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

// A camera's porch feed: off with no areas until a household admin sets it; members read it but
// can't change it; another household's camera, an unknown camera and bad areas are refused.
func TestPorchRoutes(t *testing.T) {
	se := newSigEnv(t)
	admin := bearer(se.auth.addUser(5, "hh1", authn.RoleAdmin))
	member := bearer(se.auth.addUser(6, "hh1", authn.RoleMember))
	outsider := bearer(se.auth.addUser(7, "hh2", authn.RoleAdmin))
	dev, err := addCamera(context.Background(), se.d, se.m.smart.cipher, "hh1", "Porch", "rtsp://127.0.0.1:1/x")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v0/households/hh1/cameras/" + dev + "/porch"

	got := se.do("GET", path, nil, member).want(200).json()
	if got["enabled"] != false || len(got["areas"].([]any)) != 0 || got["watch"] != false {
		t.Fatalf("default %v", got)
	}
	cfg := map[string]any{"enabled": true, "areas": []any{
		map[string]any{"id": "porch", "kind": "porch", "points": [][2]float64{{0, 0.6}, {1, 0.6}, {1, 1}, {0, 1}}},
	}}
	se.do("PUT", path, cfg, member).want(403)
	se.do("PUT", "/api/v0/households/hh2/cameras/"+dev+"/porch", cfg, outsider).want(404)
	se.do("GET", path, nil, outsider).want(403)
	se.do("GET", "/api/v0/households/hh1/cameras/nope/porch", nil, admin).want(404)
	se.do("PUT", path, map[string]any{"enabled": true, "areas": []any{map[string]any{"id": "x", "kind": "garden",
		"points": [][2]float64{{0, 0}, {1, 0}, {1, 1}}}}}, admin).want(400)
	se.do("PUT", path, map[string]any{"enabled": true, "extra": 1}, admin).want(400)

	se.do("PUT", path, cfg, admin).want(200)
	got = se.do("GET", path, nil, member).want(200).json()
	if got["enabled"] != true || len(got["areas"].([]any)) != 1 {
		t.Fatalf("after PUT %v", got)
	}
	var areas string
	if err := se.d.Read.QueryRow(`SELECT areas FROM cc_porch_cameras WHERE device_id = ? AND enabled = 1`, dev).Scan(&areas); err != nil || areas == "[]" {
		t.Fatalf("stored %q, %v", areas, err)
	}
	// "Watch continuously" (docs/cc/porch-watch.md): set, then kept by a PUT that omits it.
	se.do("PUT", path, map[string]any{"enabled": true, "areas": cfg["areas"], "watch": true}, admin).want(200)
	se.do("PUT", path, cfg, admin).want(200)
	if got = se.do("GET", path, nil, member).want(200).json(); got["watch"] != true {
		t.Fatalf("a PUT without watch changed it: %v", got)
	}
	se.do("PUT", path, map[string]any{"enabled": false, "watch": false}, admin).want(200)
	got = se.do("GET", path, nil, member).want(200).json()
	if got["enabled"] != false || len(got["areas"].([]any)) != 0 || got["watch"] != false {
		t.Fatalf("after turning off %v", got)
	}
}

// The tally counts person detections, and those outside every area with where the first stood.
func TestPersonTally(t *testing.T) {
	porchArea := porch.Area{ID: "p", Kind: "porch", Points: [][2]float64{{0.3, 0.5}, {1, 0.5}, {1, 1}, {0.3, 1}}}
	var p personTally
	p.add([]porch.Box{
		{X0: 700, X1: 900, Y0: 300, Y1: 900, Class: "person", Score: 0.9}, // feet at (0.8, 0.94): on the porch
		{X0: 100, X1: 300, Y0: 100, Y1: 400, Class: "person", Score: 0.9}, // feet at (0.2, 0.42): outside
		{X0: 100, X1: 300, Y0: 100, Y1: 400, Class: "car", Score: 0.9},    // not a person
	}, []porch.Area{porchArea}, 1000, 960)
	if p.frames != 1 || p.detections != 2 || p.outside != 1 || p.firstOutside != "x=0.20 y=0.42 height=0.31" {
		t.Fatalf("%+v", p)
	}
	p.add(nil, nil, 1000, 960)
	if p.frames != 2 || p.detections != 2 {
		t.Fatalf("%+v", p)
	}
}
