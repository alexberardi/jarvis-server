package cc

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mochi-mqtt/server/v2/packets"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera/cameratest"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// sceneDetector is the watch's detector in tests: it finds whatever the scene holds and reports
// each frame it looks at.
type sceneDetector struct {
	scene  *atomic.Pointer[[]porch.Box]
	frames chan porch.Frame
}

func (d sceneDetector) Detect(f porch.Frame) ([]porch.Box, error) {
	select {
	case d.frames <- f:
	default:
	}
	return *d.scene.Load(), nil
}

func (sceneDetector) Close() {}

// porchWatchEnv is a Reolink-like doorbell from a device package (main stream with the speaker, sub
// stream) on node n1, with porch feed on and the watch's detector faked.
type porchWatchEnv struct {
	*sigEnv
	admin         hdr
	n             testNode
	dev, entity   string
	main, host    string
	heard         <-chan []byte
	bell          *cameratest.Doorbell
	asks          atomic.Int32 // camera-stream requests the node answered
	scene         atomic.Pointer[[]porch.Box]
	watched       chan porch.Frame // frames the watch looked at
	sessionFrames chan porch.Frame
	ended         chan porchSummary
	stopRun       context.CancelFunc
	withSub       atomic.Bool // the node gives the sub stream
}

var (
	watchAreas    = []any{map[string]any{"id": "porch", "kind": "porch", "points": [][2]float64{{0, 0.5}, {1, 0.5}, {1, 1}, {0, 1}}}}
	personOnPorch = []porch.Box{{X0: 300, X1: 340, Y0: 400, Y1: 600, Class: "person", Score: 0.9}} // feet in the porch area
	carOnStreet   = []porch.Box{{X0: 100, X1: 300, Y0: 100, Y1: 200, Class: "car", Score: 0.9}}    // outside every area
)

func newPorchWatchEnv(t *testing.T, withSub bool) *porchWatchEnv {
	ffmpeg := porchFFmpeg(t)
	se := newSigEnv(t, func(m *Module) { m.TTS = &toneTTS{}; m.LLM = nil })
	we := &porchWatchEnv{sigEnv: se, watched: make(chan porch.Frame, 64), sessionFrames: make(chan porch.Frame, 64),
		ended: make(chan porchSummary, 8)}
	we.withSub.Store(withSub)
	empty := []porch.Box{}
	we.scene.Store(&empty)
	tok := se.auth.addUser(5, "hh1", authn.RoleAdmin)
	we.admin = bearer(tok)
	we.n = se.createNode("n1", "hh1")
	se.do("POST", "/api/v0/admin/nodes/heartbeat", map[string]any{"protocols": []string{"reolink"}}, we.n.h()).want(200)
	c := se.dialNode(we.n)
	c.subscribe("jarvis/nodes/n1/#")
	se.importDevices(tok, map[string]any{"entity_id": "camera.door", "name": "Front door", "domain": "camera",
		"source": "direct", "protocol": "reolink", "cloud_id": "10.0.0.64#0"})
	c.next() // invalidate
	we.dev, we.entity = se.deviceByEntity(tok, "camera.door")["id"].(string), "camera.door"
	we.bell = cameratest.ServeDoorbell(t)
	sub := we.bell.Sub
	we.main, we.heard = we.bell.Main, we.bell.Heard
	u, err := url.Parse(we.main)
	if err != nil {
		t.Fatal(err)
	}
	we.host = u.Host
	camera.ForgetConns(u.Host) // a port an earlier test's camera had

	// The node: every camera-stream request gets the doorbell's URLs (as Reolink's family does
	// with SDK 0.23), with the sub stream or without.
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case pk, ok := <-c.in:
				if !ok {
					return
				}
				if pk.FixedHeader.Type != packets.Publish || !strings.HasSuffix(pk.TopicName, "/camera-stream") {
					continue
				}
				var p map[string]any
				if json.Unmarshal(pk.Payload, &p) != nil {
					continue
				}
				stream := map[string]any{"url": we.main}
				if we.withSub.Load() {
					stream["sub_url"] = sub
				}
				we.asks.Add(1)
				se.do("POST", "/api/v0/camera-stream-results/"+p["request_id"].(string), map[string]any{"stream": stream}, we.n.h())
			}
		}
	}()

	run, stopRun := context.WithCancel(context.Background())
	we.stopRun = stopRun
	se.m.porch.mu.Lock()
	se.m.porch.ctx = run
	se.m.porch.frame = func(f porch.Frame) {
		select {
		case we.sessionFrames <- f:
		default:
		}
	}
	se.m.porch.ended = func(s porchSummary) { we.ended <- s }
	se.m.porch.detect = func() boxFinder { return sceneDetector{scene: &we.scene, frames: we.watched} }
	se.m.porch.mu.Unlock()
	se.m.FFmpeg = func() (string, bool) { return ffmpeg, true }
	// The session's own detector doesn't load (no YOLOX here): it decodes only, which is enough
	// to show which connection it runs on.
	se.m.DetectorModel = func(context.Context) (string, bool) { return "/nonexistent/yolox.onnx", true }
	// Runs before newSigEnv's tasks.Wait (cleanups run last first): the watch and sessions end.
	t.Cleanup(func() { stopRun(); se.m.tasks.settle(); close(stop); <-done })
	return we
}

func (we *porchWatchEnv) put(cfg map[string]any) map[string]any {
	return we.do("PUT", "/api/v0/households/hh1/cameras/"+we.dev+"/porch", cfg, we.admin).want(200).json()
}

func (we *porchWatchEnv) setScene(b []porch.Box) { we.scene.Store(&b) }

// watching waits until the watch has looked at n frames from now on.
func (we *porchWatchEnv) watching(n int) {
	we.t.Helper()
	for len(we.watched) > 0 {
		<-we.watched
	}
	for range n {
		select {
		case <-we.watched:
		case <-time.After(30 * time.Second):
			we.t.Fatal("the watch isn't looking at the sub stream")
		}
	}
}

// sessionStarted waits for a porch session's first frame.
func (we *porchWatchEnv) sessionStarted() {
	we.t.Helper()
	select {
	case <-we.sessionFrames: // the session's first frame: endSession drained the last session's
	case s := <-we.ended:
		we.t.Fatalf("the session ended before a frame: %+v", s)
	case <-time.After(30 * time.Second):
		we.t.Fatal("no porch session")
	}
}

// stream is the camera's running stream (a session's or a viewer's).
func (we *porchWatchEnv) stream() *camera.Live {
	we.t.Helper()
	we.m.cams.mu.Lock()
	e := we.m.cams.byName[we.m.cams.byDevice[we.dev]]
	we.m.cams.mu.Unlock()
	if e == nil {
		we.t.Fatal("the camera has no stream")
	}
	return e.live
}

// endSession stops the session's stream and waits for the session to end.
func (we *porchWatchEnv) endSession() {
	we.t.Helper()
	we.stream().Close()
	select {
	case <-we.ended:
	case <-time.After(10 * time.Second):
		we.t.Fatal("the session did not end with its stream")
	}
	for len(we.sessionFrames) > 0 {
		<-we.sessionFrames
	}
}

func (we *porchWatchEnv) conns() (open, peak int) { return camera.Conns(we.host) }

// The approved walk-up (docs/cc/porch-watch.md test plan): the watch looks at the sub stream; a
// car outside the areas hands nothing over; a confirmed person in an area closes the sub
// connection before the main one opens (never two at once), the session runs on the main stream
// with the speaker, where the greeting is heard, and the watch comes back when it ends. A camera
// event and live view take the camera the same way. Off, the watch's URLs are forgotten.
func TestPorchWatchHandsOverToALoneMainConnection(t *testing.T) {
	var log safeBuffer
	withEnvExtra(t, envExtra{log: &log})
	we := newPorchWatchEnv(t, true)
	got := we.put(map[string]any{"enabled": true, "areas": watchAreas, "watch": true})
	if got["watch"] != true {
		t.Fatalf("PUT %v", got)
	}
	we.watching(2)
	if open, _ := we.conns(); open != 1 || we.m.cams.streaming(we.dev) {
		t.Fatalf("watching: %d connections, streaming %v; want the sub connection alone", open, we.m.cams.streaming(we.dev))
	}

	// A car passing outside the areas: no handover.
	we.setScene(carOnStreet)
	we.watching(6)
	if we.m.cams.streaming(we.dev) {
		t.Fatal("a car outside the areas opened a session")
	}

	// A person in the porch area: handover.
	we.setScene(personOnPorch)
	we.sessionStarted()
	we.setScene(nil)
	lv := we.stream()
	if !lv.HasSpeaker() {
		t.Fatal("the session isn't on the main stream (no speaker)")
	}
	if open, peak := we.conns(); open != 1 || peak != 1 {
		t.Fatalf("after the handover: %d open, at most %d at once; want 1 and 1", open, peak)
	}
	handover := regexp.MustCompile(`msg="porch: handover" device=\S+ ms=(\d+)`).FindStringSubmatch(log.String())
	if handover == nil {
		t.Fatal("the handover time isn't logged")
	}
	t.Logf("handover: %s ms from the watch's confirmation to the session's first frame", handover[1])
	if n := we.asks.Load(); n != 1 {
		t.Fatalf("the node was asked %d times; the handover uses the URL the watch holds", n)
	}
	if !we.m.speakAtDoor(context.Background(), lv, "Hello, Sam.") {
		t.Fatal("the greeting wasn't sent")
	}
	var heard []byte
	for len(bytes.Trim(heard, "\xff\x7f\xfe\x7e")) == 0 { // past the lead-in's near-silence
		select {
		case p := <-we.heard:
			heard = append(heard, p...)
		case <-time.After(10 * time.Second):
			t.Fatalf("the doorbell's speaker heard %d bytes of silence on the main connection", len(heard))
		}
	}

	// The session ends: the watch comes back, alone. The greeting had a talk connection beside
	// the session's (camera/speaker.go), so from here the peak is 2.
	we.endSession()
	we.watching(2)
	if open, peak := we.conns(); open != 1 || peak != 2 {
		t.Fatalf("back to watching: %d open, at most %d at once", open, peak)
	}

	// While watching, the camera's motion/vehicle/person events open nothing (the watch looks for
	// people itself; passing cars set the doorbell's vehicle events off every few minutes); a ring
	// hands over the same way as a confirmed person.
	event := func(kind string) {
		b := signal(kind, "camera:camera.door:"+kind, nil)
		delete(b["signal"].(map[string]any), "summary")
		b["data"] = map[string]any{"entity_id": we.entity, "protocol": "reolink", "at": "2026-12-07T18:00:00+00:00", "detail": map[string]any{}}
		we.do("POST", "/api/v0/signals", b, we.n.h()).want(200)
	}
	event("camera.vehicle")
	event("camera.motion")
	we.m.porch.mu.Lock()
	sessions := len(we.m.porch.byDev)
	we.m.porch.mu.Unlock()
	if open, _ := we.conns(); sessions != 0 || open != 1 {
		t.Fatalf("a vehicle/motion event while watching: %d sessions, %d connections", sessions, open)
	}
	event("camera.ring")
	we.sessionStarted()
	if open, peak := we.conns(); open != 1 || peak != 2 {
		t.Fatalf("event handover: %d open, at most %d at once", open, peak)
	}
	we.endSession()
	we.watching(2)

	// Live view: the viewer's stream is the only connection; the watch resumes after.
	start := "/api/v0/households/hh1/cameras/" + we.dev + "/stream"
	we.do("POST", start, map[string]any{}, we.admin).want(200)
	if open, peak := we.conns(); open != 1 || peak != 2 || !we.stream().HasSpeaker() {
		t.Fatalf("live view: %d open, at most %d at once", open, peak)
	}
	we.do("DELETE", start, nil, we.admin).want(200)
	we.watching(2)
	if open, peak := we.conns(); open != 1 || peak != 2 {
		t.Fatalf("after live view: %d open, at most %d at once", open, peak)
	}

	// Off: the watch stops, closes its connection and forgets the URLs.
	w := we.m.porch.watcher(we.dev)
	we.put(map[string]any{"enabled": true, "areas": watchAreas, "watch": false})
	if we.m.porch.watcher(we.dev) != nil || w.held() {
		t.Fatal("the watch still runs or holds the camera's URLs")
	}
	if open, _ := we.conns(); open != 0 {
		t.Fatalf("%d connections left open", open)
	}
	if got := we.do("GET", "/api/v0/households/hh1/cameras/"+we.dev+"/porch", nil, we.admin).want(200).json(); got["watch"] != false {
		t.Fatalf("GET %v", got)
	}
}

// A node that gives no sub stream (an SDK before 0.23, a camera without one, or a node still
// starting): no URLs held, no connection, events open sessions as before, and the watch asks
// again (porchWatchNoSubRetry) until the node gives one.
func TestPorchWatchWithoutASubStreamAsksAgain(t *testing.T) {
	we := newPorchWatchEnv(t, false)
	we.m.porch.mu.Lock()
	we.m.porch.noSubRetry = 20 * time.Millisecond
	we.m.porch.mu.Unlock()
	we.put(map[string]any{"enabled": true, "areas": watchAreas, "watch": true})
	waitFor(t, func() bool { return we.asks.Load() >= 3 })
	if w := we.m.porch.watcher(we.dev); w == nil || w.held() {
		t.Fatal("the watch stopped, or holds URLs without a sub stream")
	}
	if open, peak := we.conns(); open != 0 || peak != 0 {
		t.Fatalf("%d open, %d at most; want none", open, peak)
	}
	b := signal("camera.motion", "camera:camera.door:motion", nil)
	delete(b["signal"].(map[string]any), "summary")
	b["data"] = map[string]any{"entity_id": we.entity, "protocol": "reolink", "at": "2026-12-07T18:00:00+00:00", "detail": map[string]any{}}
	we.do("POST", "/api/v0/signals", b, we.n.h()).want(200)
	we.sessionStarted()
	if open, peak := we.conns(); open != 1 || peak != 1 {
		t.Fatalf("event session: %d open, %d at most", open, peak)
	}
	we.endSession()

	// The node's package now gives the sub stream: the watch connects to it.
	we.withSub.Store(true)
	waitFor(t, func() bool { open, _ := we.conns(); return open == 1 && we.m.porch.watcher(we.dev).held() })
	if _, peak := we.conns(); peak != 1 {
		t.Fatalf("%d connections at once", peak)
	}
}

// The watch stays aside until every stream that held the camera has ended, even when it is
// turned off and on again meanwhile (the gate outlives a watch).
func TestCamGateWaitsForEveryStream(t *testing.T) {
	var g camGate
	g.kick = make(chan struct{}, 1)
	r1, r2 := g.stepAside(), g.stepAside()
	r1()
	r1() // once only
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	free := make(chan bool, 1)
	wg.Add(1)
	go func() { defer wg.Done(); free <- g.waitFree(ctx) }()
	if !g.isAside() {
		t.Fatal("free while a stream still holds the camera")
	}
	r2()
	if !<-free {
		t.Fatal("not free once both ended")
	}
	cancel()
	wg.Wait()
	if !g.waitFree(ctx) {
		t.Fatal("free: waitFree returns at once")
	}
}

// Loop #7 (prod 2026-12-21 22:41): a person (or a static false find) who stays in view through a
// session is one visit: the watch doesn't hand over again for them when it comes back. Someone
// new, elsewhere in the areas, still hands over.
func TestPorchWatchDoesNotHandOverAgainForThePersonStillThere(t *testing.T) {
	var log safeBuffer
	withEnvExtra(t, envExtra{log: &log})
	handovers := func() int { return strings.Count(log.String(), "watch saw a person; handing over") }
	we := newPorchWatchEnv(t, true)
	we.put(map[string]any{"enabled": true, "areas": watchAreas, "watch": true})
	we.watching(2)
	we.setScene(personOnPorch)
	we.sessionStarted()
	we.endSession() // they are still there
	we.watching(12)
	if n := handovers(); n != 1 || we.m.cams.streaming(we.dev) {
		t.Fatalf("%d handovers for one person still in view, want 1", n)
	}

	other := porch.Box{X0: 500, X1: 540, Y0: 400, Y1: 600, Class: "person", Score: 0.9}
	we.setScene(append(slices.Clone(personOnPorch), other))
	we.sessionStarted()
	if n := handovers(); n != 2 {
		t.Fatalf("%d handovers after someone new came, want 2", n)
	}
}
