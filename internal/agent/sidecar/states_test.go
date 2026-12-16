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

// statesHost records the devices.changed a state watcher sends.
type statesHost struct{ changed chan string }

func (h *statesHost) Answer(_ context.Context, method string, raw json.RawMessage) (any, error) {
	if method != "devices.changed" {
		return nil, nil
	}
	var p struct {
		EntityID string `json:"entity_id"`
	}
	_ = json.Unmarshal(raw, &p)
	h.changed <- p.EntityID
	return nil, nil
}

func (h *statesHost) Backends() []string { return []string{"devices"} }

// python with an SDK that has watch_states (0.32.0); skip otherwise, as python does.
func statesPython(t *testing.T) string {
	t.Helper()
	py := python(t)
	if err := exec.Command(py, "-c", "from jarvis_command_sdk import watches_states").Run(); err != nil {
		t.Skipf("%s has no watch_states (SDK < 0.32.0): %v", py, err)
	}
	return py
}

// A manager's watch_states() runs in its own process and each id it yields reaches the node as
// devices.changed, in order; something that isn't an id is skipped (CHART-TILES.md C17).
func TestStateWatcherSendsChangedDevices(t *testing.T) {
	py := statesPython(t)
	root, _ := filepath.Abs("testdata/states")
	h := &statesHost{changed: make(chan string, 8)}
	d, err := StartStateWatcher(py, root, "hubpkg", "device_managers/hub/manager.py",
		slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Host: h})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Stop)
	var got []string
	for range 3 {
		select {
		case id := <-h.changed:
			got = append(got, id)
		case <-d.Done():
			t.Fatalf("watcher ended: %v", d.Err())
		case <-time.After(30 * time.Second):
			t.Fatalf("only %v arrived", got)
		}
	}
	if strings.Join(got, ",") != "sensor.bedroom,light.kitchen,sensor.outside" {
		t.Fatalf("changed = %v", got)
	}
	d.Stop()
	if err := d.Err(); err != nil {
		t.Fatalf("a watcher told to stop ended with %v", err)
	}
}

// A file without watch_states can't be watched: the process ends with an error.
func TestStateWatcherNeedsTheHook(t *testing.T) {
	py := statesPython(t)
	root, _ := filepath.Abs("testdata/cameras")
	d, err := StartStateWatcher(py, root, "doorpkg", "device_families/door/protocol.py",
		slog.New(slog.NewTextHandler(io.Discard, nil)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	<-d.Done()
	if d.Err() == nil {
		t.Fatal("ended without an error")
	}
}

// The commands sidecar marks a manager with watch_states, so the agent starts its watcher.
func TestTheCommandsSidecarDescribesAStateWatcher(t *testing.T) {
	py := statesPython(t)
	root, _ := filepath.Abs("testdata/states")
	b, _ := json.Marshal(map[string]any{"packages": []any{map[string]any{"name": "hubpkg", "root": root,
		"managers": []string{"device_managers/hub/manager.py"}}}})
	listing := filepath.Join(t.TempDir(), "commands.json")
	if err := os.WriteFile(listing, b, 0o600); err != nil {
		t.Fatal(err)
	}
	sc, err := Start(context.Background(), py, listing, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	if got := sc.StateWatchers(); len(got) != 1 || got[0] != (CameraWatcher{Package: "hubpkg", Path: "device_managers/hub/manager.py"}) {
		t.Fatalf("StateWatchers = %v (managers %v)", got, sc.Devices().Managers)
	}
	if got := sc.CameraWatchers(); len(got) != 0 {
		t.Fatalf("CameraWatchers = %v", got)
	}
}
