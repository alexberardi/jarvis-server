package sidecar

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// cameraHost records the Signals a camera watcher emits.
type cameraHost struct{ signals chan map[string]any }

func (h *cameraHost) Answer(_ context.Context, method string, raw json.RawMessage) (any, error) {
	if method != "signals.emit" {
		return nil, nil
	}
	var p struct {
		Payload map[string]any `json:"payload"`
	}
	_ = json.Unmarshal(raw, &p)
	h.signals <- p.Payload
	return "ok", nil
}

// python with an SDK that has IJarvisCamera (0.22.0); skip otherwise, as python does.
func cameraPython(t *testing.T) string {
	t.Helper()
	py := python(t)
	if err := exec.Command(py, "-c", "from jarvis_command_sdk import IJarvisCamera").Run(); err != nil {
		t.Skipf("%s has no IJarvisCamera (SDK < 0.22.0): %v", py, err)
	}
	return py
}

// A camera package's watch_events() runs in its own process and every event that passes the
// coalescer reaches jarvisd as a camera.* Signal, in order: both presses, the first motion
// (the immediate repeat is dropped), the person with its detail (camera-link D7, D8).
func TestCameraWatcherSendsEventsAsSignals(t *testing.T) {
	py := cameraPython(t)
	root, _ := filepath.Abs("testdata/cameras")
	h := &cameraHost{signals: make(chan map[string]any, 8)}
	d, err := StartCameraWatcher(py, root, "doorpkg", "device_families/door/protocol.py",
		slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Host: h})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Stop)

	var kinds []string
	for range 4 {
		select {
		case p := <-h.signals:
			sig := p["signal"].(map[string]any)
			kinds = append(kinds, sig["kind"].(string))
			data, _ := p["data"].(map[string]any)
			if data["entity_id"] != "camera.door_test_0" || data["protocol"] != "door" {
				t.Errorf("data = %v", data)
			}
			if sig["source_key"] != "camera:camera.door_test_0:"+strings.TrimPrefix(sig["kind"].(string), "camera.") {
				t.Errorf("source_key = %v", sig["source_key"])
			}
			if _, has := sig["summary"]; has {
				t.Errorf("a camera event has a summary (it would reach the voice prompt): %v", sig)
			}
			if sig["kind"] == "camera.person" && data["detail"].(map[string]any)["zone"] != "porch" {
				t.Errorf("person detail = %v", data["detail"])
			}
		case <-d.Done():
			t.Fatalf("watcher ended: %v", d.Err())
		case <-time.After(30 * time.Second):
			t.Fatalf("only %v arrived", kinds)
		}
	}
	want := []string{"camera.ring", "camera.motion", "camera.person", "camera.ring"}
	if strings.Join(kinds, ",") != strings.Join(want, ",") {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	select {
	case p := <-h.signals:
		t.Fatalf("an extra signal: %v", p)
	default:
	}
	d.Stop()
	if err := d.Err(); err != nil {
		t.Fatalf("a watcher told to stop ended with %v", err)
	}
}

// A family without a camera (or without watch_events) can't be watched: the process ends
// with an error, which the supervisor reports.
func TestCameraWatcherNeedsACamera(t *testing.T) {
	py := cameraPython(t)
	root, _ := filepath.Abs("testdata/cameras")
	d, err := StartCameraWatcher(py, root, "doorpkg", "device_families/missing/protocol.py",
		slog.New(slog.NewTextHandler(io.Discard, nil)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	<-d.Done()
	if d.Err() == nil {
		t.Fatal("ended without an error")
	}
}

// The commands sidecar marks a camera family with events, so the agent starts its watcher,
// and a scanned camera carries its capabilities to jarvisd.
func TestTheCommandsSidecarDescribesACameraFamily(t *testing.T) {
	py := cameraPython(t)
	root, _ := filepath.Abs("testdata/cameras")
	b, _ := json.Marshal(map[string]any{"packages": []any{map[string]any{"name": "doorpkg", "root": root,
		"families": []string{"device_families/door/protocol.py"}}}})
	listing := filepath.Join(t.TempDir(), "commands.json")
	if err := os.WriteFile(listing, b, 0o600); err != nil {
		t.Fatal(err)
	}
	sc, err := Start(context.Background(), py, listing, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	fams := sc.Devices().Families
	if len(fams) != 1 || fams[0].Entry["camera_watcher"] == nil {
		t.Fatalf("families = %v", fams)
	}
	if got := sc.CameraWatchers(); len(got) != 1 || got[0] != (CameraWatcher{Package: "doorpkg", Path: "device_families/door/protocol.py"}) {
		t.Fatalf("CameraWatchers = %v", got)
	}
	res, err := sc.DeviceCall("device_scan", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	devs := res["devices"].([]any)
	caps := devs[0].(map[string]any)["camera_capabilities"].(map[string]any)
	if caps["doorbell"] != true || caps["talk"] != false {
		t.Fatalf("capabilities = %v", caps)
	}
	if ev := caps["events"].([]any); len(ev) != 2 || ev[0] != "motion" || ev[1] != "ring" {
		t.Fatalf("capabilities events = %v", ev)
	}

	// A doorbell press's picture: the family's get_snapshot, base64 for the JSON result.
	snap, err := sc.DeviceCall("device_snapshot", map[string]any{"details": map[string]any{
		"protocol": "door", "entity_id": "camera.door_test_0", "cloud_id": "c1"}})
	if err != nil || snap["snapshot"] != "/9hjMQ==" { // \xff\xd8 "c1"
		t.Fatalf("snapshot = %v, %v", snap, err)
	}
	if snap, _ := sc.DeviceCall("device_snapshot", map[string]any{"details": map[string]any{"protocol": "nope"}}); snap["error"] == nil {
		t.Fatalf("unknown family: %v", snap)
	}
}
