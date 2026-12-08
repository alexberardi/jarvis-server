package faces

import "github.com/alexberardi/jarvis-server/internal/modules/cc/porch"

// The light a face was seen in (decision 2026-12-07-light-aware-faces): a doorbell at night
// sees in infrared, and two infrared faces look alike even when the people don't, so a face is
// only named from faces in the same light.
const (
	Day   = "day"
	Night = "night"
)

// NightColour is the mean |R−G|+|G−B| over a face below which it is infrared (grey). The
// codec's chroma noise keeps an infrared face at ~1-3; skin in daylight is well over 15, and
// dim colour at dusk still ~6.
const NightColour = 4

// Light is day or night for the face in box b of f: night when the box is grey. A box with no
// pixels in the frame is day, as enrolment photos are.
func Light(f porch.Frame, b porch.Box) string {
	x0, y0 := max(int(b.X0), 0), max(int(b.Y0), 0)
	x1, y1 := min(int(b.X1), f.W), min(int(b.Y1), f.H)
	var sum, n int
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			p := f.RGB[(y*f.W+x)*3:]
			sum += abs(int(p[0])-int(p[1])) + abs(int(p[1])-int(p[2]))
			n++
		}
	}
	if n == 0 || sum >= NightColour*n {
		return Day
	}
	return Night
}

func abs(v int) int { return max(v, -v) }
