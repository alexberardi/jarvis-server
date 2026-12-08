package faces

import (
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
)

// frame is a w×h frame coloured by px.
func frame(w, h int, px func(x, y int) [3]byte) porch.Frame {
	f := porch.Frame{W: w, H: h}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			p := px(x, y)
			f.RGB = append(f.RGB, p[0], p[1], p[2])
		}
	}
	return f
}

// Infrared frames are grey (R≈G≈B, give or take the codec's chroma noise); daylight faces have
// colour. Only the face's box counts.
func TestLight(t *testing.T) {
	all := porch.Box{X0: 0, Y0: 0, X1: 40, Y1: 40}
	ir := frame(40, 40, func(x, y int) [3]byte {
		v, noise := byte(60+(x*7+y*3)%120), byte((x+y)%3)
		return [3]byte{v, v + noise, v}
	})
	skin := frame(40, 40, func(x, y int) [3]byte { v := byte(80 + (x*5+y)%100); return [3]byte{v + 40, v + 10, v} })
	dusk := frame(40, 40, func(x, y int) [3]byte { v := byte(30 + (x+y)%40); return [3]byte{v + 6, v + 2, v} }) // dim, but in colour
	for _, c := range []struct {
		name string
		f    porch.Frame
		want string
	}{{"infrared", ir, Night}, {"daylight face", skin, Day}, {"dim colour", dusk, Day}} {
		if got := Light(c.f, all); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	// A red sign beside a grey face doesn't make the face's box day.
	mixed := frame(80, 40, func(x, _ int) [3]byte {
		if x >= 40 {
			return [3]byte{250, 20, 20}
		}
		return [3]byte{100, 100, 100}
	})
	if got := Light(mixed, all); got != Night {
		t.Errorf("grey face beside a red sign: %s", got)
	}
	if got := Light(mixed, porch.Box{X0: 40, Y0: 0, X1: 80, Y1: 40}); got != Day {
		t.Errorf("the red sign: %s", got)
	}
	if got := Light(ir, porch.Box{X0: 50, Y0: 50, X1: 60, Y1: 60}); got != Day {
		t.Errorf("a box outside the frame: %s, want day", got)
	}
}
