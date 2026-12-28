package porch

import (
	"bytes"
	"testing"
	"time"

	"github.com/bluenviron/mediacommon/v2/pkg/formats/pmp4"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera/cameratest"
)

// feed writes the test clip's access units (10 fps, SPS/PPS in front of keyframes, as the camera
// hands them over) from frame from to frame to, looping the clip.
func feed(t *testing.T, c *Clip, from, to int) {
	t.Helper()
	sps, pps, aus := cameratest.AccessUnits(t)
	for i := from; i < to; i++ {
		au := aus[i%len(aus)]
		if isKeyframe(au) {
			au = append([][]byte{sps, pps}, au...)
		}
		c.Write(au, int64(i)*9000)
	}
}

func parse(t *testing.T, b []byte) *pmp4.Track {
	t.Helper()
	var p pmp4.Presentation
	if err := p.Unmarshal(bytes.NewReader(b)); err != nil {
		t.Fatal(err)
	}
	if len(p.Tracks) != 1 || len(p.Tracks[0].Samples) == 0 || p.Tracks[0].Samples[0].IsNonSyncSample {
		t.Fatalf("tracks %+v", p.Tracks)
	}
	return p.Tracks[0]
}

// A clip starts at the keyframe at or before its pre-roll, takes everything until it is
// finished, and is a playable MP4 (stream copy: the samples are the camera's own frames).
func TestClipPreRollAndFinish(t *testing.T) {
	_, _, aus := cameratest.AccessUnits(t)
	gop := 0
	for i := 1; i < len(aus); i++ {
		if isKeyframe(aus[i]) {
			gop = i
			break
		}
	}
	if gop == 0 {
		gop = len(aus) // one keyframe per loop of the clip
	}
	c := &Clip{PreRoll: 2 * time.Second, Max: time.Minute, ClockRate: 90000}
	feed(t, c, 0, 100) // 10 s
	c.Start()
	feed(t, c, 100, 130) // 3 s more
	b, d, err := c.Finish()
	if err != nil {
		t.Fatal(err)
	}
	tr := parse(t, b)
	// From the keyframe at or before frame 80 (2 s before the start): at most a GOP more.
	if n := len(tr.Samples); n < 50 || n > 50+gop {
		t.Fatalf("%d samples (GOP %d), want 50 to %d", n, gop, 50+gop)
	}
	if d < 5*time.Second || d > 5*time.Second+time.Duration(gop)*100*time.Millisecond {
		t.Fatalf("length %v", d)
	}
	if on, _ := c.Recording(); on {
		t.Fatal("still recording after Finish")
	}
}

// A clip that runs on stops at Max: it, and the memory it holds, are bounded.
func TestClipStopsAtMax(t *testing.T) {
	c := &Clip{PreRoll: time.Second, Max: 4 * time.Second, ClockRate: 90000}
	feed(t, c, 0, 20)
	c.Start()
	feed(t, c, 20, 200)
	if _, full := c.Recording(); !full {
		t.Fatal("not full after 18 s of a 4 s clip")
	}
	b, d, err := c.Finish()
	if err != nil {
		t.Fatal(err)
	}
	parse(t, b)
	if d > 4*time.Second+200*time.Millisecond {
		t.Fatalf("length %v, cap 4 s", d)
	}
}

// Nothing to finish (no keyframe yet) is an error, not an empty file.
func TestClipEmpty(t *testing.T) {
	c := &Clip{PreRoll: time.Second, Max: time.Second, ClockRate: 90000}
	if _, _, err := c.Finish(); err == nil {
		t.Fatal("an empty clip finished")
	}
}
