package porch

import (
	"math"
	"slices"
	"strings"
	"testing"
)

func rect(id, kind string, x0, y0, x1, y1 float64) Area {
	return Area{ID: id, Kind: kind, Points: [][2]float64{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}}}
}

func TestValidateAreas(t *testing.T) {
	ok := []Area{rect("a", "porch", 0, 0.5, 1, 1), rect("b", "street", 0, 0, 1, 0.5), rect("c", "bin", 0.4, 0.4, 0.5, 0.5)}
	if err := ValidateAreas(ok); err != nil {
		t.Fatal(err)
	}
	if err := ValidateAreas(nil); err != nil {
		t.Fatal("no areas:", err)
	}
	many := make([]Area, MaxAreas+1)
	for i := range many {
		many[i] = rect(strings.Repeat("x", i+1), "path", 0, 0, 1, 1)
	}
	for name, areas := range map[string][]Area{
		"too many":    many,
		"bad id":      {rect("a b", "porch", 0, 0, 1, 1)},
		"same id":     {rect("a", "porch", 0, 0, 1, 1), rect("a", "path", 0, 0, 1, 1)},
		"bad kind":    {rect("a", "garden", 0, 0, 1, 1)},
		"two points":  {{ID: "a", Kind: "porch", Points: [][2]float64{{0, 0}, {1, 1}}}},
		"out of 0..1": {rect("a", "porch", 0, 0, 1.2, 1)},
		"NaN":         {rect("a", "porch", 0, 0, math.NaN(), 1)},
	} {
		if ValidateAreas(areas) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// A box is in the area under its bottom middle; a non-convex outline (an L) has its notch outside;
// someone cut off at the bottom of the picture is in an area drawn to the edge.
func TestAreaOf(t *testing.T) {
	ell := Area{ID: "l", Kind: "path", Points: [][2]float64{{0, 0}, {0.5, 0}, {0.5, 0.5}, {1, 0.5}, {1, 1}, {0, 1}}}
	areas := []Area{ell}
	at := func(cx, bottom float32) Box { return Box{X0: cx - 10, X1: cx + 10, Y0: bottom - 50, Y1: bottom} }
	for _, c := range []struct {
		box  Box
		want string
	}{
		{at(50, 50), "l"},   // the L's upright
		{at(150, 50), ""},   // the notch
		{at(150, 150), "l"}, // the L's foot
		{at(150, 200), "l"}, // cut off at the bottom edge
	} {
		if got := AreaOf(areas, c.box, 200, 200); got != c.want {
			t.Errorf("box %+v: %q, want %q", c.box, got, c.want)
		}
	}
}

// Close to a doorbell, a person's box runs off the bottom of the picture (their feet are below
// it), so an area that stops short of the edge never held their bottom middle: they are in the
// area their lower half stands in (the lowest), never one only their upper half reaches.
func TestAreaOfCutOffAtTheBottom(t *testing.T) {
	porchArea := Area{ID: "porch", Kind: "porch", Points: [][2]float64{{0.3, 0.5}, {1, 0.5}, {1, 0.9}, {0.3, 0.9}}}
	street := Area{ID: "street", Kind: "street", Points: [][2]float64{{0, 0}, {1, 0}, {1, 0.2}, {0, 0.2}}}
	areas := []Area{street, porchArea}
	for _, c := range []struct {
		name string
		box  Box
		want string
	}{
		// The 10:17 walk-up: x=0.73, bottom 0.99, 78% of the height.
		{"at the door", Box{X0: 1600, X1: 2140, Y0: 404, Y1: 1900}, "porch"},
		{"bottom-middle in the area", Box{X0: 1600, X1: 2140, Y0: 800, Y1: 1700}, "porch"},
		{"a head in the street", Box{X0: 1600, X1: 2140, Y0: 100, Y1: 1920}, "porch"}, // its lower half is on the porch
		{"cut off below the area", Box{X0: 1600, X1: 2140, Y0: 1760, Y1: 1920}, ""},
		{"beside every area", Box{X0: 100, X1: 400, Y0: 900, Y1: 1920}, ""},
	} {
		if got := AreaOf(areas, c.box, 2560, 1920); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// With areas, a car passing on the street outside every area never reaches the log, and someone
// walking up from the street is reported once in the path, with the areas in the order visited.
func TestTrackerReportsOnlyTracksInAnArea(t *testing.T) {
	tr := Tracker{W: 100, H: 100, Areas: []Area{rect("path", "path", 0, 0.5, 1, 0.8), rect("porch", "porch", 0, 0.8, 1, 1)}}
	walker := func(bottom float32) Box { return Box{X0: 40, X1: 60, Y0: bottom - 30, Y1: bottom, Class: "person"} }
	car := func(x float32) Box { return Box{X0: x, X1: x + 30, Y0: 20, Y1: 40, Class: "car"} }
	var confirmed []Track
	for n, bottom := range []float32{40, 45, 55, 65, 75, 85, 95, 98} {
		c, _ := tr.Update(n, []Box{walker(bottom), car(float32(5 * n))})
		confirmed = append(confirmed, c...)
	}
	if len(confirmed) != 1 || confirmed[0].Class != "person" || confirmed[0].Last != 2 {
		t.Fatalf("confirmed %+v", confirmed)
	}
	f := tr.Flush()
	if len(f) != 1 || !slices.Equal(f[0].Areas, []string{"path", "porch"}) {
		t.Fatalf("flushed %+v", f)
	}
}
