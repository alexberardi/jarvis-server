package device

import (
	"math"
	"math/rand"
	"testing"
)

func rms(x []int16) float64 {
	var s float64
	for _, v := range x {
		s += float64(v) * float64(v)
	}
	return math.Sqrt(s / float64(len(x)))
}

func TestTwoMicNullRemovesWhatBothMicsHearAndKeepsAVoiceOnOne(t *testing.T) {
	// The speaker reaches mic 0 as a short echo of what mic 1 hears; the voice is on mic 0 only.
	const rate, n = 16000, 5 * 16000
	rng := rand.New(rand.NewSource(1))
	stereo, speakerOnly := make([]int16, 2*n), make([]int16, 2*n)
	voice := make([]int16, n)
	var s1, s2 float64
	for i := 0; i < n; i++ {
		s := rng.NormFloat64() * 3000
		echo := 0.8*s + 0.3*s1 - 0.2*s2
		s2, s1 = s1, s
		if i >= 4*rate { // the last second
			voice[i] = int16(2000 * math.Sin(2*math.Pi*440*float64(i)/rate))
		}
		speakerOnly[2*i], speakerOnly[2*i+1] = int16(echo), int16(s)
		stereo[2*i], stereo[2*i+1] = int16(echo)+voice[i], int16(s)
	}
	mic0 := make([]int16, n)
	for i := range mic0 {
		mic0[i] = speakerOnly[2*i]
	}

	var f twoMicNull
	out := make([]int16, n)
	f.process(speakerOnly, out)
	if before, after := rms(mic0[3*rate:]), rms(out[3*rate:]); after > before/10 {
		t.Fatalf("the speaker is down only %.1f dB after 3 s, want 20", 20*math.Log10(before/after))
	}

	f = twoMicNull{}
	f.process(stereo, out)
	if got, want := rms(out[4*rate+rate/2:]), rms(voice[4*rate+rate/2:]); got < want/2 {
		t.Fatalf("the voice came out at %.0f, went in at %.0f", got, want)
	}
}
