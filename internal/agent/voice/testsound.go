package voice

import "context"

// TestSoundFloor is where the test sound (N5, a speaker's page) starts, as a share of the
// chime's loudness: it ramps up from here to full over the whole sound, so a speaker set loud
// doesn't startle the room. The node's volume scales it further.
const TestSoundFloor = 0.2

// testSound is four rising notes (C, E, G, high C), about 1.4 s, ramped from TestSoundFloor.
var testSound = func() []int16 {
	pcm := synth(tone{523, 300}, tone{659, 300}, tone{784, 300}, tone{1047, 500})
	for i, v := range pcm {
		g := TestSoundFloor + (1-TestSoundFloor)*float64(i)/float64(len(pcm)-1)
		pcm[i] = int16(float64(v) * g)
	}
	return pcm
}()

// TestSound plays the test sound between turns with the wake word paused, then listens again.
// It waits for a turn in progress to end; ErrMicUnavailable at once if no pipeline is running.
func (m *Mic) TestSound(ctx context.Context) error {
	_, err := m.Record(ctx, Take{sound: testSound})
	return err
}
