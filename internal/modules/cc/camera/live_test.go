package camera

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera/cameratest"
)

// get serves one HLS file from l; a request that is still blocked after 20 s fails the test.
func get(t *testing.T, l *Live, file string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v0/cameras/stream/x/"+file, nil)
	done := make(chan struct{})
	go func() { l.Handle(w, r, file); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatalf("%s: no answer", file)
	}
	return w
}

func TestLiveServesHLSFromAnSDPOnlyH264Camera(t *testing.T) {
	url := cameratest.Serve(t)
	ended := make(chan struct{})
	l, err := StartLive(url, time.Hour, slog.New(slog.DiscardHandler), func() { close(ended) })
	if err != nil {
		t.Fatal(err)
	}

	if w := get(t, l, PlaylistName); w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte("main_stream.m3u8")) {
		t.Fatalf("playlist: %d %s", w.Code, w.Body)
	}
	w := get(t, l, "main_stream.m3u8")
	seg := regexp.MustCompile(`(?m)^\S+\.ts$`).Find(w.Body.Bytes())
	if w.Code != 200 || seg == nil {
		t.Fatalf("media playlist: %d %s", w.Code, w.Body)
	}
	if w := get(t, l, string(seg)); w.Code != 200 || w.Body.Len() < 188 || w.Body.Bytes()[0] != 0x47 {
		t.Fatalf("segment %s: %d, %d bytes", seg, w.Code, w.Body.Len())
	}

	l.Close()
	<-ended
	l.Close() // idempotent
	if w := get(t, l, "main_stream.m3u8"); w.Code != 404 {
		t.Fatalf("after close: %d", w.Code)
	}
}

func TestStartLiveFailsWithoutACamera(t *testing.T) {
	if _, err := StartLive("rtsp://"+cameratest.FreeAddr(t)+"/cam", time.Hour, slog.New(slog.DiscardHandler), nil); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("closed port: got %v, want ErrUnreachable", err)
	}
	if _, err := StartLive("http://example.invalid/", time.Hour, slog.New(slog.DiscardHandler), nil); err == nil {
		t.Fatal("started with a non-RTSP URL")
	}
}

func TestWithParamsPrependsMissingSPSAndPPSOnKeyframes(t *testing.T) {
	sps, pps, idr, slice := []byte{0x67, 1}, []byte{0x68, 2}, []byte{0x65, 3}, []byte{0x41, 4}
	p := paramSets{sps: sps, pps: pps}
	if got := p.withParams([][]byte{idr}); len(got) != 3 || got[0][0] != 0x67 || got[1][0] != 0x68 || got[2][0] != 0x65 {
		t.Fatalf("keyframe: %x", got)
	}
	if got := p.withParams([][]byte{slice}); len(got) != 1 {
		t.Fatalf("non-keyframe changed: %x", got)
	}
	newSPS := []byte{0x67, 9}
	if got := p.withParams([][]byte{newSPS, pps, idr}); len(got) != 3 || p.sps[1] != 9 {
		t.Fatalf("in-band params: %x, kept %x", got, p.sps)
	}
	if got := (&paramSets{}).withParams([][]byte{idr}); len(got) != 1 {
		t.Fatalf("no known params: %x", got)
	}
}

// A sink added with AddVideoSinkFromKeyframe gets the video since the latest keyframe at once
// (so a decoder needn't wait for the next one), then the live video in order.
func TestAddVideoSinkFromKeyframeReplaysTheLatestGOP(t *testing.T) {
	l, err := StartLive(cameratest.Serve(t), time.Hour, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, _, clip := cameratest.AccessUnits(t)
	seen := make(chan struct{})
	var n int
	remove := l.AddVideoSink(func([][]byte, int64) { // runs under the Live's lock
		if n++; n == len(clip)+1 { // the whole clip once: a keyframe has gone by
			close(seen)
		}
	})
	select {
	case <-seen:
	case <-time.After(20 * time.Second):
		t.Fatal("no video from the camera")
	}
	remove()

	var got [][][]byte
	var pts []int64
	stop := l.AddVideoSinkFromKeyframe(func(au [][]byte, p int64) { got = append(got, au); pts = append(pts, p) })
	l.mu.Lock() // the live video may follow the replay at any time
	replayed := len(got)
	l.mu.Unlock()
	stop()
	if replayed == 0 || !hasIDR(got[0]) {
		t.Fatalf("replayed %d access units, want the latest keyframe first", replayed)
	}
	first := got[0]
	if first[0][0]&0x1f != nalSPS || first[1][0]&0x1f != nalPPS {
		t.Fatalf("the replayed keyframe lacks its SPS/PPS: %x", first[0][:1])
	}
	for i := 1; i < len(got); i++ {
		if pts[i] <= pts[i-1] {
			t.Fatalf("pts out of order at %d: %d after %d", i, pts[i], pts[i-1])
		}
	}
}

// The kept GOP restarts at each keyframe, waits for one, and is dropped (until the next
// keyframe) when it grows past its cap.
func TestKeptGOPStartsAtAKeyframeAndIsCapped(t *testing.T) {
	l := &Live{muxClosed: true}
	log := slog.New(slog.DiscardHandler)
	idr, p := [][]byte{{0x65, 1}}, [][]byte{{0x41, 2}}
	replay := func() (n int) {
		l.AddVideoSinkFromKeyframe(func([][]byte, int64) { n++ })()
		return n
	}
	l.deliver(p, 0, time.Time{}, log)
	if n := replay(); n != 0 {
		t.Fatalf("no keyframe yet: replayed %d", n)
	}
	l.deliver(idr, 1, time.Time{}, log)
	l.deliver(p, 2, time.Time{}, log)
	l.deliver(idr, 3, time.Time{}, log)
	l.deliver(p, 4, time.Time{}, log)
	if n := replay(); n != 2 {
		t.Fatalf("replayed %d, want the latest keyframe and one frame", n)
	}
	for i := range MaxGOP {
		l.deliver(p, int64(5+i), time.Time{}, log)
	}
	if n := replay(); n != 0 {
		t.Fatalf("over the cap: replayed %d, want none until the next keyframe", n)
	}
	l.deliver(idr, 1000, time.Time{}, log)
	if n := replay(); n != 1 {
		t.Fatalf("after the next keyframe: replayed %d", n)
	}
}
