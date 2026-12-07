package cc

import (
	"context"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera/cameratest"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// readyRun gives the module a run context that ends with the test, before the task group
// drains (a keeper runs until it ends), and replaces the reconnect timer: each wait is reported
// on waits and ends when the test sends on next.
func readyRun(t *testing.T, se *sigEnv) (stop context.CancelFunc, waits <-chan time.Duration, next chan<- time.Time) {
	t.Helper()
	run, stop := context.WithCancel(context.Background())
	t.Cleanup(stop) // runs before newSigEnv's tasks.Wait
	w, n := make(chan time.Duration, 16), make(chan time.Time)
	se.m.porch.mu.Lock()
	se.m.porch.ctx = run
	se.m.porch.mu.Unlock()
	se.m.readyAfter = func(d time.Duration) <-chan time.Time { w <- d; return n }
	return stop, w, n
}

func readyEntry(se *sigEnv, dev string) *liveEntry {
	se.m.cams.mu.Lock()
	defer se.m.cams.mu.Unlock()
	return se.m.cams.byName[se.m.cams.byDevice[dev]]
}

func keepers(se *sigEnv) int {
	se.m.ready.mu.Lock()
	defer se.m.ready.mu.Unlock()
	return len(se.m.ready.byDev)
}

// "Keep the stream ready" is off by default, set by an admin with the porch config (omitted:
// unchanged), and keeps the camera's stream connected while on: a session or viewer joins it at
// once, a viewer's stop doesn't close it, and turning it off lets it go.
func TestReadyStreamIsKeptWhileOn(t *testing.T) {
	se := newSigEnv(t)
	readyRun(t, se)
	admin := bearer(se.auth.addUser(5, "hh1", authn.RoleAdmin))
	dev, err := addCamera(context.Background(), se.d, se.m.smart.cipher, "hh1", "Porch", cameratest.Serve(t))
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v0/households/hh1/cameras/" + dev + "/porch"
	if cfg := se.do("GET", path, nil, admin).want(200).json(); cfg["ready"] != false {
		t.Fatalf("default %v", cfg)
	}
	if se.m.cams.streaming(dev) {
		t.Fatal("streaming before the setting is on")
	}

	if cfg := se.do("PUT", path, map[string]any{"enabled": false, "areas": []any{}, "ready": true}, admin).want(200).json(); cfg["ready"] != true {
		t.Fatalf("on %v", cfg)
	}
	waitFor(t, func() bool { e := readyEntry(se, dev); return e != nil && e.isReady() })
	se.m.cams.mu.Lock()
	name := se.m.cams.byDevice[dev]
	se.m.cams.mu.Unlock()
	if got, err := se.m.startLive(context.Background(), "hh1", dev); err != nil || got != name {
		t.Fatalf("a session got %q, %v; want the ready stream %q", got, err, name)
	}
	if cfg := se.do("PUT", path, map[string]any{"enabled": true, "areas": []any{}}, admin).want(200).json(); cfg["ready"] != true {
		t.Fatalf("omitted %v", cfg)
	}
	se.do("DELETE", "/api/v0/households/hh1/cameras/"+dev+"/stream", nil, admin).want(200)
	if e := readyEntry(se, dev); e == nil || !e.isReady() {
		t.Fatal("a viewer's stop closed the ready stream")
	}

	se.do("PUT", path, map[string]any{"enabled": true, "areas": []any{}, "ready": false}, admin).want(200)
	waitFor(t, func() bool { e := readyEntry(se, dev); return keepers(se) == 0 && (e == nil || !e.isReady()) })
}

// A ready stream that drops reconnects after the shortest wait; one that can't connect waits
// longer each time, up to the cap. The module's end stops the keepers.
func TestReadyStreamReconnectsWithBackoff(t *testing.T) {
	se := newSigEnv(t)
	stop, waits, next := readyRun(t, se)
	ctx := context.Background()
	dev, err := addCamera(ctx, se.d, se.m.smart.cipher, "hh1", "Porch", cameratest.Serve(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := se.d.Write.Exec(`INSERT INTO cc_porch_cameras (device_id, household_id, ready, updated_at) VALUES (?, 'hh1', 1, 'now')`, dev); err != nil {
		t.Fatal(err)
	}
	se.m.startReadyStreams(ctx) // as at module start
	waitFor(t, func() bool { e := readyEntry(se, dev); return e != nil && e.isReady() })
	first := readyEntry(se, dev)
	first.live.Close() // the camera dropped us
	if d := <-waits; d != readyBackoffMin {
		t.Fatalf("after a drop: waited %v, want %v", d, readyBackoffMin)
	}
	next <- time.Time{}
	waitFor(t, func() bool { e := readyEntry(se, dev); return e != nil && e != first && e.isReady() })

	// An unreachable camera: 1 s, 2 s, 4 s, ... up to the cap.
	defer func(lo, hi time.Duration) { readyBackoffMin, readyBackoffMax = lo, hi }(readyBackoffMin, readyBackoffMax)
	readyBackoffMax = 4 * readyBackoffMin
	gone, err := addCamera(ctx, se.d, se.m.smart.cipher, "hh1", "Gone", "rtsp://"+cameratest.FreeAddr(t)+"/cam")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := se.d.Write.Exec(`INSERT INTO cc_porch_cameras (device_id, household_id, ready, updated_at) VALUES (?, 'hh1', 1, 'now')`, gone); err != nil {
		t.Fatal(err)
	}
	se.m.setReady("hh1", gone, true)
	for _, want := range []time.Duration{1, 2, 4, 4} {
		if d := <-waits; d != want*readyBackoffMin {
			t.Fatalf("waited %v, want %v", d, want*readyBackoffMin)
		}
		next <- time.Time{}
	}
	<-waits // waiting again
	if readyEntry(se, gone) != nil {
		t.Fatal("an unreachable camera has a stream")
	}

	stop()
	waitFor(t, func() bool { e := readyEntry(se, dev); return keepers(se) == 0 && (e == nil || !e.isReady()) })
}
