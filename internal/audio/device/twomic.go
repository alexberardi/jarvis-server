package device

import "fmt"

// TwoMicPrefix selects the two-microphone speaker null over a stereo device:
// "twomic:dsnoopmic". Both of the Pi HAT's microphones hear the node's own speaker almost
// identically (a fixed, near path), so one predicts the other: a slowly adapting filter
// subtracts that prediction and the music drops ~15-20 dB, distortion included, with no
// playback reference. A voice reaches the two microphones differently and a wake word is over
// before the filter can follow it, so it stays. Measured on a Pi 4 with the ReSpeaker 2-Mics HAT
// at 70% volume: 10 of 12 wake words against 2 on one microphone.
const TwoMicPrefix = "twomic:"

const (
	twoMicTaps  = 128 // 8 ms at 16 kHz: the speaker-to-microphone paths differ by far less
	twoMicDelay = 32  // on the first microphone, so the filter may look both ways
	twoMicStep  = 0.01
)

// twoMicNull is the adaptive filter (normalised LMS): mic 0, delayed, minus its prediction
// from mic 1.
type twoMicNull struct {
	w      [twoMicTaps]float32
	x      [2 * twoMicTaps]float32 // mic 1's history, written twice so a window is contiguous
	d      [twoMicDelay]float32    // mic 0's delay line
	xi, di int
	energy float32 // of the twoMicTaps samples in x
}

// process turns interleaved stereo into mono, len(mono) == len(stereo)/2.
func (f *twoMicNull) process(stereo, mono []int16) {
	for n := range mono {
		a, b := f.d[f.di], float32(stereo[2*n+1])
		f.d[f.di] = float32(stereo[2*n])
		f.di = (f.di + 1) % twoMicDelay

		old := f.x[f.xi]
		f.x[f.xi], f.x[f.xi+twoMicTaps] = b, b
		f.xi = (f.xi + 1) % twoMicTaps
		f.energy += b*b - old*old
		u := f.x[f.xi : f.xi+twoMicTaps] // oldest first
		var y float32
		for i, v := range u {
			y += f.w[i] * v
		}
		e := a - y
		if f.energy < 0 { // rounding drift
			f.energy = 0
		}
		g := twoMicStep * e / (f.energy + 1e4)
		for i, v := range u {
			f.w[i] += g * v
		}
		switch {
		case e > 32767:
			e = 32767
		case e < -32768:
			e = -32768
		}
		mono[n] = int16(e)
	}
}

type twoMicCapture struct {
	Capture
	null   twoMicNull
	stereo []int16
}

func openTwoMic(name string, rate, channels int) (Capture, error) {
	if channels != 1 {
		return nil, fmt.Errorf("audio: %s%s is mono, not %d channels", TwoMicPrefix, name, channels)
	}
	c, err := OpenCapture(name, rate, 2)
	if err != nil {
		return nil, err
	}
	return &twoMicCapture{Capture: c}, nil
}

func (c *twoMicCapture) Read(buf []int16) error {
	if cap(c.stereo) < 2*len(buf) {
		c.stereo = make([]int16, 2*len(buf))
	}
	st := c.stereo[:2*len(buf)]
	if err := c.Capture.Read(st); err != nil {
		return err
	}
	c.null.process(st, buf)
	return nil
}
