package faces

import (
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
)

// face puts the five landmarks of a face with eyes gap px apart, its nose turn×gap off the
// eyes' midline.
func face(gap, turn float32) Face {
	cx, cy := float32(200), float32(200)
	return Face{Marks: [5][2]float32{
		{cx - gap/2, cy}, {cx + gap/2, cy}, {cx + turn*gap, cy + gap/2}, {cx - gap/3, cy + gap}, {cx + gap/3, cy + gap},
	}}
}

// A face too small or turned away is refused before anything is measured (no models needed).
func TestQualityRefusesSmallAndTurnedFaces(t *testing.T) {
	f := porch.Frame{W: 400, H: 400, RGB: make([]byte, 400*400*3)}
	for _, c := range []struct {
		fc   Face
		want string
	}{
		{face(MinEyeGap-1, 0), TooSmall},
		{face(40, 0.5), Profile},
		{face(40, -0.5), Profile},
		{face(40, 0.1), TooBlurred}, // frontal and big enough, but the frame is flat grey
	} {
		if got := Quality(f, c.fc); got != c.want {
			t.Errorf("%+v: %q, want %q", c.fc.Marks, got, c.want)
		}
	}
}

func boxBlur(f porch.Frame, r int) porch.Frame {
	out := porch.Frame{W: f.W, H: f.H, RGB: make([]byte, len(f.RGB))}
	for y := 0; y < f.H; y++ {
		for x := 0; x < f.W; x++ {
			for c := 0; c < 3; c++ {
				s, n := 0, 0
				for dy := -r; dy <= r; dy++ {
					for dx := -r; dx <= r; dx++ {
						xx, yy := min(max(x+dx, 0), f.W-1), min(max(y+dy, 0), f.H-1)
						s += int(f.RGB[(yy*f.W+xx)*3+c])
						n++
					}
				}
				out.RGB[(y*f.W+x)*3+c] = byte(s / n)
			}
		}
	}
	return out
}

// The portraits pass; blurred hard (an 11 px box), each is refused. Measured on these
// fixtures: at the threshold, embeddings had drifted to 0.86-0.93 of the sharp face's.
func TestQualityRefusesABlurredFace(t *testing.T) {
	d, _ := models(t)
	for _, name := range []string{"biden-a.jpg", "biden-b.jpg", "harris.jpg"} {
		f := photo(t, name)
		for _, c := range []struct {
			r    int
			want string
		}{{0, ""}, {5, TooBlurred}} {
			g := f
			if c.r > 0 {
				g = boxBlur(f, c.r)
			}
			found, err := d.Detect(g)
			if err != nil || len(found) == 0 { // blurred, a second, weaker find can appear: the best is the face
				t.Fatalf("%s r=%d: %v %d faces", name, c.r, err, len(found))
			}
			if got := Quality(g, found[0]); got != c.want {
				t.Errorf("%s r=%d: %q (sharpness %.1f), want %q", name, c.r, got, Sharpness(g, found[0]), c.want)
			}
		}
	}
}
