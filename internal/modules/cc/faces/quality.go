package faces

import (
	"math"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
)

// Why a face is not good enough to recognise or remember (docs/cc/faces.md's quality gate);
// "" is good enough.
const (
	TooSmall   = "too small"
	Profile    = "turned away"
	TooBlurred = "too blurred"
)

const (
	// MinEyeGap is the least distance between the eyes, in frame pixels, a face is described
	// from: SFace's template puts them 35 px apart, so much less is guessing.
	MinEyeGap = 18
	// MaxTurn is how far the nose may sit off the eyes' midline, as a share of the eye gap,
	// before the face counts as turned away (a frontal face is near 0, a half profile ~0.5).
	MaxTurn = 0.35
	// MaxEnrolTurn is MaxTurn for enrolment photos: the guided shots turn the head a little to
	// each side, and angled faces enrolled help recognise people who approach the door at an
	// angle. Matching at the door keeps MaxTurn.
	MaxEnrolTurn = 0.55
	// MinSharpness is the variance of the Laplacian of the aligned grey crop below which it
	// is too blurred to tell people apart.
	MinSharpness = 40
)

// Quality says why fc in f is not good enough to describe, or "": maxTurn is MaxTurn, or
// MaxEnrolTurn for a photo being enrolled.
func Quality(f porch.Frame, fc Face, maxTurn float32) string {
	m := fc.Marks
	ex, ey := m[1][0]-m[0][0], m[1][1]-m[0][1]
	gap := float32(math.Hypot(float64(ex), float64(ey)))
	if gap < MinEyeGap {
		return TooSmall
	}
	// The nose's offset from the eyes' midpoint, across the line between the eyes.
	mx, my := (m[0][0]+m[1][0])/2, (m[0][1]+m[1][1])/2
	along := ((m[2][0]-mx)*ex + (m[2][1]-my)*ey) / gap
	if math.Abs(float64(along/gap)) > float64(maxTurn) {
		return Profile
	}
	if Sharpness(f, fc) < MinSharpness {
		return TooBlurred
	}
	return ""
}

// Sharpness is the variance of the Laplacian over the face aligned to the template, in grey.
func Sharpness(f porch.Frame, fc Face) float64 {
	buf := make([]float32, 3*sfaceSize*sfaceSize)
	align(f, fc.Marks, buf)
	plane := sfaceSize * sfaceSize
	grey := func(u, v int) float32 {
		i := v*sfaceSize + u
		return 0.299*buf[i] + 0.587*buf[plane+i] + 0.114*buf[2*plane+i]
	}
	var sum, sq float64
	n := 0
	// The face's middle only: the template's corners are background.
	for v := 24; v < sfaceSize-8; v++ {
		for u := 24; u < sfaceSize-24; u++ {
			l := float64(4*grey(u, v) - grey(u-1, v) - grey(u+1, v) - grey(u, v-1) - grey(u, v+1))
			sum += l
			sq += l * l
			n++
		}
	}
	mean := sum / float64(n)
	return sq/float64(n) - mean*mean
}
