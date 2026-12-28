package porch

import (
	"fmt"
	"regexp"
)

// Areas (docs/cc/porch-feed.md assumption 3): polygons the household draws on a camera's picture,
// each with a kind. A track is in an area when the bottom middle of its box (where a person
// stands, a car's wheels) is inside it.

// Area is one area, in 0..1 coordinates of the camera's picture (x right, y down).
type Area struct {
	ID     string       `json:"id"`
	Kind   string       `json:"kind"`
	Points [][2]float64 `json:"points"`
	Record bool         `json:"record,omitempty"` // "Record clips": a person in it is filmed (porch-feed D6)
}

// Kinds are the area kinds the app offers.
var Kinds = []string{"porch", "path", "driveway", "curb", "street", "bin"}

const (
	MaxAreas  = 16
	maxPoints = 32
)

var areaID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)

// ValidateAreas checks a camera's areas as a client sent them.
func ValidateAreas(areas []Area) error {
	if len(areas) > MaxAreas {
		return fmt.Errorf("at most %d areas", MaxAreas)
	}
	seen := map[string]bool{}
	for i, a := range areas {
		if !areaID.MatchString(a.ID) {
			return fmt.Errorf("area %d: id must be 1-40 letters, digits, - or _", i)
		}
		if seen[a.ID] {
			return fmt.Errorf("area %d: id %q is used twice", i, a.ID)
		}
		seen[a.ID] = true
		known := false
		for _, k := range Kinds {
			known = known || a.Kind == k
		}
		if !known {
			return fmt.Errorf("area %d: kind must be one of %v", i, Kinds)
		}
		if len(a.Points) < 3 || len(a.Points) > maxPoints {
			return fmt.Errorf("area %d: 3 to %d points", i, maxPoints)
		}
		for _, p := range a.Points {
			if !(p[0] >= 0 && p[0] <= 1 && p[1] >= 0 && p[1] <= 1) { // also rejects NaN
				return fmt.Errorf("area %d: points must be within 0..1", i)
			}
		}
	}
	return nil
}

// Contains reports whether the point (x, y), in 0..1 coordinates, is inside the area (even-odd
// rule, so a self-crossing outline still has an inside).
func (a Area) Contains(x, y float64) bool {
	in := false
	for i, j := 0, len(a.Points)-1; i < len(a.Points); j, i = i, i+1 {
		pi, pj := a.Points[i], a.Points[j]
		if (pi[1] > y) != (pj[1] > y) && x < (pj[0]-pi[0])*(y-pi[1])/(pj[1]-pi[1])+pi[0] {
			in = !in
		}
	}
	return in
}

// AreaOf is the first of areas holding box b's bottom middle in a w×h frame, or "". A box cut
// off at the bottom (someone close to a doorbell: their feet are below the picture) is in the
// lowest area along its middle line within its lower half, so an area that stops short of the
// picture's edge still holds them.
func AreaOf(areas []Area, b Box, w, h int) string {
	x, y := float64(b.X0+b.X1)/2/float64(w), float64(b.Y1)/float64(h)
	y = min(y, 0.999) // an area drawn to the picture's edge holds it
	mid := y
	if y >= cutOffAtBottom {
		mid = float64(b.Y0+b.Y1) / 2 / float64(h)
	}
	for ; y >= mid; y -= 0.01 {
		for _, a := range areas {
			if a.Contains(x, y) {
				return a.ID
			}
		}
	}
	return ""
}

// cutOffAtBottom is where a box's bottom counts as the picture's edge (detectors stop a little short).
const cutOffAtBottom = 0.98
