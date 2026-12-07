package porch

import (
	"bytes"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
)

// ffmpegForTest is JARVIS_FFMPEG (the cut-down build from scripts/ffmpeg-build.sh), else an
// ffmpeg on PATH; the test skips without one.
func ffmpegForTest(t *testing.T) string {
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

// fixtureAUs is testdata's 30 frames (320×240, a keyframe every 10) as access units, split on
// their access unit delimiters.
func fixtureAUs(t *testing.T) [][][]byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/testsrc-320x240-30f.h264")
	if err != nil {
		t.Fatal(err)
	}
	// Split on 00 00 01 start codes (a 4-byte one leaves a trailing 0 on the previous unit).
	var nalus [][]byte
	for _, part := range bytes.Split(raw, []byte{0, 0, 1})[1:] {
		nalus = append(nalus, bytes.TrimRight(part, "\x00"))
	}
	var aus [][][]byte
	for _, n := range nalus {
		if h264.NALUType(n[0]&0x1f) == h264.NALUTypeAccessUnitDelimiter {
			aus = append(aus, nil)
			continue
		}
		aus[len(aus)-1] = append(aus[len(aus)-1], n)
	}
	if len(aus) != 30 {
		t.Fatalf("fixture has %d access units, want 30", len(aus))
	}
	return aus
}

// decodeAll writes aus, then two more groups of pictures, and returns the first want frames:
// ffmpeg holds the newest frames back until the next one starts, as a live camera's next frames
// would push them out, so the filler pushes out every frame counted.
func decodeAll(t *testing.T, d *Decoder, aus [][][]byte, want int) []Frame {
	t.Helper()
	all := fixtureAUs(t)
	for _, au := range append(append(aus, all[10:20]...), all[20:]...) {
		d.Write(au)
	}
	var got []Frame
	deadline := time.After(20 * time.Second)
	for len(got) < want {
		select {
		case f, ok := <-d.Frames():
			if !ok {
				t.Fatalf("ffmpeg ended after %d frames", len(got))
			}
			got = append(got, f)
		case <-deadline:
			d.Close()
			t.Fatalf("decoded %d of %d frames before the deadline", len(got), want)
		}
	}
	d.Close()
	return got
}

// Every access unit becomes one frame, scaled to Width with the camera's aspect.
func TestDecoderDecodesEveryFrame(t *testing.T) {
	d := NewDecoder(ffmpegForTest(t), 0, slog.New(slog.NewTextHandler(io.Discard, nil)))
	aus := fixtureAUs(t)
	got := decodeAll(t, d, aus, 30)
	f := got[0]
	if f.W != 640 || f.H != 480 || len(f.RGB) != 640*480*3 || f.N != 0 || got[29].N != 29 {
		t.Fatalf("frame 0: %dx%d, %d bytes, N=%d; frame 29 N=%d", f.W, f.H, len(f.RGB), f.N, got[29].N)
	}
	if bytes.Equal(got[0].RGB, got[5].RGB) {
		t.Fatal("frames 0 and 5 are identical: the picture should move")
	}
}

// Native keeps the camera's own size (the fixture is 320×240), for faces.
func TestDecoderNativeSize(t *testing.T) {
	d := NewDecoder(ffmpegForTest(t), 0, slog.New(slog.NewTextHandler(io.Discard, nil)))
	d.Native = true
	f := decodeAll(t, d, fixtureAUs(t), 1)[0]
	if f.W != 320 || f.H != 240 || len(f.RGB) != 320*240*3 {
		t.Fatalf("%dx%d, %d bytes", f.W, f.H, len(f.RGB))
	}
}

// Nothing reaches ffmpeg before a keyframe that carries the picture size: a session that opens
// mid-group starts at the next keyframe.
func TestDecoderStartsAtAKeyframe(t *testing.T) {
	d := NewDecoder(ffmpegForTest(t), 0, slog.New(slog.NewTextHandler(io.Discard, nil)))
	aus := fixtureAUs(t)
	for _, au := range aus[1:10] {
		d.Write(au)
	}
	if d.cmd != nil {
		t.Fatal("ffmpeg started before a keyframe")
	}
	decodeAll(t, d, aus[10:], 20) // every frame from the keyframe on
}

// Close stops ffmpeg at once, even mid-stream, and later writes are ignored.
func TestDecoderClose(t *testing.T) {
	d := NewDecoder(ffmpegForTest(t), 0, slog.New(slog.NewTextHandler(io.Discard, nil)))
	aus := fixtureAUs(t)
	for _, au := range aus[:15] {
		d.Write(au)
	}
	done := make(chan struct{})
	go func() { d.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return")
	}
	d.Write(aus[20])
	for range d.Frames() { // closed after Close
	}
	if d.cmd == nil || d.cmd.ProcessState == nil {
		t.Fatal("ffmpeg was not waited for")
	}
}
