package porch

import (
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/voice/ort"
	"github.com/alexberardi/jarvis-server/internal/voice/sherpa"
)

// detectorForTest loads JARVIS_PORCH_MODEL (yolox_tiny.onnx, 416, or yolox_s.onnx, 640, from the
// YOLOX 0.1.1rc0 release); the test skips without it, as the voice model tests do.
func detectorForTest(t *testing.T) *Detector {
	t.Helper()
	path := os.Getenv("JARVIS_PORCH_MODEL")
	if path == "" {
		t.Skip("no YOLOX model (set JARVIS_PORCH_MODEL)")
	}
	// Not t.TempDir(): Windows keeps loaded DLLs locked (as in the ort tests).
	rt, err := ort.LoadEmbedded(filepath.Join(os.TempDir(), "jarvis-sherpa-test"))
	if errors.Is(err, sherpa.ErrUnsupported) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	d, err := NewDetector(rt, path, InputSize(path), 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

func jpegFrame(t *testing.T, path string) Frame {
	t.Helper()
	in, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	img, err := jpeg.Decode(in)
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	f := Frame{W: b.Dx(), H: b.Dy(), RGB: make([]byte, 0, b.Dx()*b.Dy()*3)}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			f.RGB = append(f.RGB, byte(r>>8), byte(g>>8), byte(bl>>8))
		}
	}
	return f
}

// YOLOX's own sample picture (testdata/dog.jpg, from the YOLOX repo's assets): a dog, a bicycle
// and a truck where the vendor's demo finds them.
func TestDetectorFindsTheSampleObjects(t *testing.T) {
	d := detectorForTest(t)
	d.min = 0.3 // the decoding is under test, not the threshold: tiny scores this dog 0.41
	boxes, err := d.Detect(jpegFrame(t, "testdata/dog.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range boxes {
		t.Logf("%s %.2f (%.0f,%.0f)-(%.0f,%.0f)", b.Class, b.Score, b.X0, b.Y0, b.X1, b.Y1)
	}
	want := []Box{ // the vendor demo's boxes, by hand within ~10 px
		{Class: "dog", X0: 130, Y0: 220, X1: 310, Y1: 540},
		{Class: "bicycle", X0: 125, Y0: 130, X1: 570, Y1: 420},
		{Class: "truck", X0: 465, Y0: 75, X1: 690, Y1: 170},
	}
	for _, w := range want {
		ok := false
		for _, b := range boxes {
			if b.Class == w.Class && IoU(b, w) > 0.7 {
				ok = true
			}
		}
		if !ok {
			t.Errorf("no %s near (%.0f,%.0f)-(%.0f,%.0f)", w.Class, w.X0, w.Y0, w.X1, w.Y1)
		}
	}
}

// A dev-only look at a clip of dumped frames (JARVIS_PORCH_DUMP): what is found in each, and how
// long a frame takes. JARVIS_PORCH_CLIP is a directory of the session's JPEGs; JARVIS_PORCH_AREAS,
// if set, the camera's areas as JSON.
func TestDetectorOnAClip(t *testing.T) {
	dir := os.Getenv("JARVIS_PORCH_CLIP")
	if dir == "" {
		t.Skip("set JARVIS_PORCH_CLIP to a directory of dumped frames")
	}
	d := detectorForTest(t)
	files, _ := filepath.Glob(filepath.Join(dir, "*.jpg"))
	sort.Strings(files)
	var spent time.Duration
	var tr Tracker
	if a := os.Getenv("JARVIS_PORCH_AREAS"); a != "" { // a JSON array of Area
		if err := json.Unmarshal([]byte(a), &tr.Areas); err != nil {
			t.Fatal(err)
		}
	}
	logTrack := func(what string, k Track) {
		t.Logf("  track %d %s %s: frames %d-%d, seen in %d, areas %v", k.ID, k.Class, what, k.First, k.Last, k.Hits, k.Areas)
	}
	for n, p := range files {
		f := jpegFrame(t, p)
		start := time.Now()
		boxes, err := d.Detect(f)
		spent += time.Since(start)
		if err != nil {
			t.Fatal(err)
		}
		var s []string
		for _, b := range boxes {
			s = append(s, fmt.Sprintf("%s %.2f @%.0f,%.0f-%.0f,%.0f", b.Class, b.Score, b.X0, b.Y0, b.X1, b.Y1))
		}
		t.Logf("%s: %s", filepath.Base(p)[len(filepath.Base(p))-9:], strings.Join(s, "; "))
		tr.W, tr.H = f.W, f.H
		c, e := tr.Update(n, boxes)
		for _, k := range c {
			logTrack("confirmed", k)
		}
		for _, k := range e {
			logTrack(fmt.Sprintf("ended (into %d)", k.Into), k)
		}
	}
	for _, k := range tr.Flush() {
		logTrack("still there at the end", k)
	}
	if len(files) > 0 {
		t.Logf("%d frames, %v a frame", len(files), spent/time.Duration(len(files)))
	}
}
