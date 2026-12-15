package voice

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// An alarm rings between turns like a take (docs/ALARMS.md D1, D5): bursts of a synthesised
// tone with a listening gap after each, starting quiet and ramping up, until it is stopped,
// snoozed or the limit runs out. With Listen, the gaps hear D6's voice controls: speech louder
// than the room is recorded (no bursts meanwhile), transcribed by the server and matched
// against the fixed words (RingWords); anything else, or no server, and it rings on.

// RingAction ends a ring.
type RingAction int

const (
	RingStop    RingAction = iota + 1 // stopped (button, app, voice)
	RingSnooze                        // snoozed: the alarm rings again later
	RingTimeout                       // the limit ran out with nobody stopping it
)

func (a RingAction) String() string {
	switch a {
	case RingStop:
		return "stop"
	case RingSnooze:
		return "snooze"
	case RingTimeout:
		return "timeout"
	}
	return fmt.Sprintf("RingAction(%d)", int(a))
}

// Ring is one alarm ringing.
type Ring struct {
	Limit   time.Duration     // how long it rings unanswered (D1: 4 minutes); 0 is DefaultRingLimit
	Ramp    time.Duration     // from RingFloor to full over this long (D2); 0 is DefaultRingRamp
	Control <-chan RingAction // stop or snooze from outside (button, app); read between bursts
	Listen  bool              // D6: hear "stop", "snooze", "ten more minutes" in the gaps
	// SnoozeFor, if set, gets a snooze length said aloud ("five more minutes"); untouched
	// for a plain snooze, which is the alarm's own length.
	SnoozeFor *time.Duration

	cancel <-chan struct{} // Mic.Ring's ctx: the caller gave up
}

const (
	DefaultRingLimit = 4 * time.Minute
	DefaultRingRamp  = time.Minute
	// RingFloor is the first burst's share of full loudness.
	RingFloor = 0.15
	// ringGapChunks is the listening gap after each burst: 12 chunks, 0.96 s.
	ringGapChunks = 12
	// ringAmp is a burst's peak at full loudness, of full scale: louder than the chimes
	// (0.25), with headroom. The node's volume scales it further.
	ringAmp = 0.6
)

// ringBurst is one burst at full loudness: four 880 Hz beeps, the classic alarm-clock pattern.
var ringBurst = func() []int16 {
	var ts []tone
	for range 4 {
		ts = append(ts, tone{880, 110}, tone{0, 70})
	}
	pcm := synth(ts...)
	for i, v := range pcm {
		pcm[i] = int16(float64(v) * ringAmp / 0.25) // synth's peak is 0.25
	}
	return pcm
}()

// ringCycle is one burst and its gap.
var ringCycle = time.Duration(len(ringBurst))*time.Second/chimeRate + ringGapChunks*ChunkSamples*time.Second/CaptureRate

// ringGain is the share of full loudness for burst i (from 0) of a ring that ramps over ramp.
func ringGain(i int, ramp time.Duration) float64 {
	n := int(ramp / ringCycle)
	if n <= 0 || i >= n {
		return 1
	}
	return RingFloor + (1-RingFloor)*float64(i)/float64(n)
}

func scaled(pcm []int16, g float64) []int16 {
	out := make([]int16, len(pcm))
	for i, v := range pcm {
		out[i] = int16(math.Round(float64(v) * g))
	}
	return out
}

// Ring rings r between turns with the wake word paused and returns how it ended. It waits for
// a turn in progress to end; ErrMicUnavailable at once if no pipeline is running. Cancelling
// ctx stops the ring (the error is ctx's).
func (m *Mic) Ring(ctx context.Context, r Ring) (RingAction, error) {
	r.cancel = ctx.Done()
	res := make(chan RingAction, 1)
	if _, err := m.Record(ctx, Take{ring: &r, rang: res}); err != nil {
		return 0, err
	}
	return <-res, nil
}

// ring runs r on the pipeline goroutine: a burst, then the gap (what the microphone heard of
// the burst flushed first), until a control, the limit or ctx ends it.
func (p *Pipeline) ring(ctx context.Context, chunks <-chan []int16, r Ring) (RingAction, error) {
	limit, ramp := r.Limit, r.Ramp
	if limit <= 0 {
		limit = DefaultRingLimit
	}
	if ramp <= 0 {
		ramp = DefaultRingRamp
	}
	cycles := int((limit + ringCycle - 1) / ringCycle)
	p.Log.Info("voice: ringing", "limit", limit, "bursts", cycles)
	p.cue(CueSpeaking, 0)
	var room []float64 // the gaps' quiet levels: the room, for the speech threshold
	for i := range cycles {
		if err := p.play(chimeRate, 1, scaled(ringBurst, ringGain(i, ramp))); err != nil {
			return 0, fmt.Errorf("ring: %w", err)
		}
		flush(chunks) // the burst, as heard by the microphone
		if p.listening != nil {
			p.listening("ring")
		}
		for g := range ringGapChunks {
			select {
			case a := <-r.Control:
				return a, nil
			case <-r.cancel:
				return 0, context.Canceled
			default:
			}
			c, err := recv(ctx, chunks, time.Second)
			if err != nil {
				if errors.Is(err, errChunkTimeout) {
					return 0, errors.New("ring: no audio from the microphone for 1 s")
				}
				return 0, err
			}
			if !r.Listen || p.Server == nil {
				continue
			}
			level := RMS(c)
			// The first chunks may still hold the burst's echo: they only count as the room.
			if g < ringEchoChunks || level < p.Cfg.Endpointing.Threshold(room) {
				room = append(room[max(0, len(room)-ringRoomChunks+1):], level)
				continue
			}
			if a, ok, err := p.ringHear(ctx, chunks, c, p.Cfg.Endpointing.Threshold(room), r); err != nil {
				return 0, err
			} else if ok {
				return a, nil
			}
			break // rang on: the next burst
		}
	}
	return RingTimeout, nil
}

const (
	ringEchoChunks = 2  // 160 ms after a burst: its echo, never speech
	ringRoomChunks = 60 // the room's level: the quiet gap chunks of the last few cycles
)

// ringHear records what was said in a gap, from its first loud chunk c until a pause (no
// bursts meanwhile), and matches the transcript against the fixed words.
func (p *Pipeline) ringHear(ctx context.Context, chunks <-chan []int16, c []int16, threshold float64, r Ring) (RingAction, bool, error) {
	rec := Endpointing{SilenceSecs: 0.8, MinSecs: 0.8, MaxSecs: 5}.newRecorder(threshold)
	for !rec.add(c) {
		var err error
		if c, err = recv(ctx, chunks, time.Second); err != nil {
			return 0, false, err
		}
	}
	// No conversation and no speaker audio: nobody is identified, no wake check runs.
	hint := WithTranscribeHint(ctx, "Stop. Snooze. Turn it off. Ten more minutes.")
	tr, err := p.Server.Transcribe(hint, wavBytes(Normalize(rec.pcm)), nil, "")
	flush(chunks) // what was said while the server listened
	if err != nil {
		p.Log.Warn("voice: ring: not transcribed, ringing on", "err", err)
		return 0, false, nil
	}
	a, snooze, ok := RingWords(tr.Text)
	p.Log.Info("voice: ring: heard", "action", a, "matched", ok, "snooze_for", snooze)
	if ok && snooze > 0 && r.SnoozeFor != nil {
		*r.SnoozeFor = snooze
	}
	return a, ok, nil
}

var (
	ringMinutes = regexp.MustCompile(`\b(\d+|one|two|three|four|five|six|seven|eight|nine|ten|fifteen|twenty|thirty) more minutes?\b`)
	ringNumbers = map[string]int{"one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7, "eight": 8,
		"nine": 9, "ten": 10, "fifteen": 15, "twenty": 20, "thirty": 30}
	ringStop = regexp.MustCompile(`\b(stop|turn (it )?off|shut up)\b`)
)

// RingWords matches a transcript heard while ringing against D6's fixed words: "stop", "turn
// it off", "shut up" stop it; "snooze" snoozes for the alarm's own length, and "five more
// minutes" (1-60) for that long. Snooze wins over stop when both are said: the alarm comes back.
func RingWords(text string) (a RingAction, snoozeFor time.Duration, ok bool) {
	t := strings.ToLower(StripNonSpeech(text))
	if m := ringMinutes.FindStringSubmatch(t); m != nil {
		n, err := strconv.Atoi(m[1])
		if err != nil {
			n = ringNumbers[m[1]]
		}
		if n >= 1 && n <= 60 {
			return RingSnooze, time.Duration(n) * time.Minute, true
		}
	}
	if strings.Contains(t, "snooze") {
		return RingSnooze, 0, true
	}
	if ringStop.MatchString(t) {
		return RingStop, 0, true
	}
	return 0, 0, false
}
