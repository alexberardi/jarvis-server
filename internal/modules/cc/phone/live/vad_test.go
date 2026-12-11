package live

import "testing"

// frameAt is a 20 ms frame whose RMS is a.
func frameAt(a int16) []int16 {
	f := make([]int16, 160)
	for i := range f {
		f[i] = a * int16(1-2*(i&1))
	}
	return f
}

// street is n frames of an outdoor background: RMS alternating 200 and 350, above the
// fixed threshold half the time (measured at the doorbell, 2026-12-08).
func street(n int) [][]int16 {
	out := make([][]int16, n)
	for i := range out {
		out[i] = frameAt([]int16{200, 350}[i%2])
	}
	return out
}

// Outdoors, a fixed threshold never hears the end of a turn; one set by the background ends it
// after the usual hangover.
func TestVADNoiseRatioEndsTurnsOnAStreet(t *testing.T) {
	feed := func(cfg VADConfig) (endedAfter int) {
		v := NewVAD(cfg)
		for _, f := range street(100) { // 2 s of street before the visitor speaks
			if v.Feed(f, false) != nil {
				t.Fatalf("the street alone made an utterance (threshold %v)", v.Threshold())
			}
		}
		for range 50 { // 1 s of speech
			if v.Feed(frameAt(3000), false) != nil {
				t.Fatal("ended mid-speech")
			}
		}
		for i, f := range street(1000) {
			if v.Feed(f, false) != nil {
				return i
			}
		}
		return -1
	}
	door := DefaultVADConfig()
	door.NoiseRatio = 3
	if n := feed(door); n < 0 || n > 45 {
		t.Fatalf("door: the turn ended %d frames after the speech (want the 40-frame hangover)", n)
	}
	if n := feed(DefaultVADConfig()); n >= 0 && n < 600 {
		// The fixed threshold: only the 15 s cap ends it. If this changes, the fixed tuning changed.
		t.Fatalf("fixed threshold ended the turn after %d frames of street", n)
	}
}

// A muted mic (zeros while Jarvis talks) is not the background: the fixed threshold applies until
// one is heard.
func TestVADNoiseRatioIgnoresMutedFrames(t *testing.T) {
	cfg := DefaultVADConfig()
	cfg.NoiseRatio = 3
	v := NewVAD(cfg)
	for range 200 {
		v.Feed(make([]int16, 160), false)
	}
	if v.Background() != 0 || v.Threshold() != cfg.ThresholdRMS {
		t.Fatalf("background %v, threshold %v from a muted mic", v.Background(), v.Threshold())
	}
}
