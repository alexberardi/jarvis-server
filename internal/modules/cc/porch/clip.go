package porch

import (
	"bytes"
	"errors"
	"sync"
	"time"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/mp4/codecs"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/pmp4"
)

// Clips of the areas marked "Record clips" (docs/cc/porch-feed.md D6): a session's camera video,
// kept as the camera sent it (H.264 access units, no re-encoding) in memory. Until a clip starts,
// only the last PreRoll (from the keyframe before it) is kept; once started, every access unit
// until Max, so a clip and its memory are both bounded.

// Clip is one session's video buffer. Set PreRoll, Max and ClockRate before the first Write.
type Clip struct {
	PreRoll, Max time.Duration
	ClockRate    int // the video's RTP clock (90 kHz for H.264)

	mu   sync.Mutex
	aus  []clipAU
	rec  bool // recording: nothing is dropped from the front
	full bool // recording reached Max: what follows is dropped
}

type clipAU struct {
	au  [][]byte
	pts int64
}

func (c *Clip) ticks(d time.Duration) int64 { return int64(d.Seconds() * float64(c.ClockRate)) }

// Write is the camera's video sink: one access unit (SPS/PPS in front of keyframes) and its
// presentation time.
func (c *Clip) Write(au [][]byte, pts int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.aus) == 0 && !isKeyframe(au) {
		return // nothing plays before a keyframe
	}
	if c.rec {
		if !c.full && pts-c.aus[0].pts > c.ticks(c.Max) {
			c.full = true
		}
		if !c.full {
			c.aus = append(c.aus, clipAU{au, pts})
		}
		return
	}
	c.aus = append(c.aus, clipAU{au, pts})
	// Keep from the latest keyframe at or before the pre-roll's start.
	from, k := pts-c.ticks(c.PreRoll), 0
	for i := 1; i < len(c.aus) && c.aus[i].pts <= from; i++ {
		if isKeyframe(c.aus[i].au) {
			k = i
		}
	}
	c.aus = c.aus[k:]
	if pts-c.aus[0].pts > c.ticks(c.PreRoll+c.Max) { // a keyframe this rare: wait for the next one
		c.aus = nil
	}
}

// Start begins a clip with the pre-roll kept so far; a clip already started goes on.
func (c *Clip) Start() {
	c.mu.Lock()
	c.rec = true
	c.mu.Unlock()
}

// Recording reports whether a clip has started; full, whether it reached Max.
func (c *Clip) Recording() (on, full bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rec, c.full
}

// Finish ends the clip and returns it as an MP4 with its length; the buffer goes on from the
// latest keyframe for the next clip.
func (c *Clip) Finish() ([]byte, time.Duration, error) {
	c.mu.Lock()
	aus := c.aus
	last := 0
	for i := range aus {
		if isKeyframe(aus[i].au) {
			last = i
		}
	}
	c.aus = append([]clipAU(nil), aus[last:]...)
	c.rec, c.full = false, false
	rate := c.ClockRate
	c.mu.Unlock()
	return clipMP4(aus, rate)
}

// clipMP4 muxes access units starting with a keyframe into a progressive MP4 (moov first, so a
// browser plays it as it loads).
func clipMP4(aus []clipAU, rate int) ([]byte, time.Duration, error) {
	if len(aus) == 0 || rate <= 0 {
		return nil, 0, errors.New("porch: no video for the clip")
	}
	var sps, pps []byte
	for _, n := range aus[0].au {
		switch {
		case len(n) == 0:
		case h264.NALUType(n[0]&0x1f) == h264.NALUTypeSPS:
			sps = n
		case h264.NALUType(n[0]&0x1f) == h264.NALUTypePPS:
			pps = n
		}
	}
	if sps == nil || pps == nil {
		return nil, 0, errors.New("porch: the clip's first keyframe has no SPS/PPS")
	}
	dts := make([]int64, len(aus))
	ex := h264.NewDTSExtractor()
	for i, a := range aus {
		d, err := ex.Extract(a.au, a.pts)
		if err != nil {
			return nil, 0, err
		}
		dts[i] = d
	}
	samples := make([]*pmp4.Sample, 0, len(aus))
	for i, a := range aus {
		var dur int64
		if i+1 < len(aus) {
			dur = dts[i+1] - dts[i]
		} else if i > 0 {
			dur = dts[i] - dts[i-1] // the last frame lasts as long as the one before
		}
		var nalus [][]byte
		for _, n := range a.au {
			if len(n) == 0 {
				continue
			}
			if t := h264.NALUType(n[0] & 0x1f); t != h264.NALUTypeSPS && t != h264.NALUTypePPS && t != h264.NALUTypeAccessUnitDelimiter {
				nalus = append(nalus, n)
			}
		}
		payload, err := h264.AVCC(nalus).Marshal()
		if err != nil {
			return nil, 0, err
		}
		samples = append(samples, &pmp4.Sample{
			Duration: uint32(max(dur, 0)), PTSOffset: int32(a.pts - dts[i]), IsNonSyncSample: !isKeyframe(a.au),
			PayloadSize: uint32(len(payload)), GetPayload: func() ([]byte, error) { return payload, nil },
		})
	}
	p := pmp4.Presentation{Tracks: []*pmp4.Track{{ID: 1, TimeScale: uint32(rate), Codec: &codecs.H264{SPS: sps, PPS: pps}, Samples: samples}}}
	var b bytes.Buffer
	if err := p.Marshal(&b); err != nil {
		return nil, 0, err
	}
	end := dts[len(dts)-1] + int64(samples[len(samples)-1].Duration)
	return b.Bytes(), time.Duration(float64(end-dts[0]) / float64(rate) * float64(time.Second)), nil
}
