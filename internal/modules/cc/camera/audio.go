package camera

import (
	"encoding/binary"
	"log/slog"
	"time"

	"github.com/alexberardi/jarvis-server/internal/audio"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/phone/live"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	aacpcm "github.com/tphakala/go-aac/pcm"
)

// AudioSink receives the camera's sound as mono 16-bit PCM at rate Hz (camera-webrtc D6). It
// runs on the camera's receive goroutine: keep it short.
type AudioSink func(pcm []int16, rate int)

// AddAudioSink subscribes fn to the camera's sound until the returned func is called. A camera
// without audio never calls it.
func (l *Live) AddAudioSink(fn AudioSink) (remove func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.audioSinks == nil {
		l.audioSinks = map[int]AudioSink{}
	}
	id := l.nextSink
	l.nextSink++
	l.audioSinks[id] = fn
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.audioSinks, id)
	}
}

// HasAudio reports whether the camera sends sound the hub can decode.
func (l *Live) HasAudio() bool { return l.aac != nil }

// deliverAudio decodes the AAC access units to mono PCM for the audio sinks; only while there
// are any, so an HLS-only viewer costs no decoding.
func (l *Live) deliverAudio(aus [][]byte, log *slog.Logger) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.audioSinks) == 0 {
		return
	}
	for _, au := range aus {
		pcm, err := l.aac.decode(au)
		if err != nil {
			log.Debug("camera: aac decode", "err", err)
			continue
		}
		for _, sink := range l.audioSinks {
			sink(pcm, l.aac.dec.SampleRate())
		}
	}
}

// aacDecoder turns AAC-LC access units into mono PCM (tphakala/go-aac, pure Go, D6).
type aacDecoder struct {
	dec *aacpcm.FrameDecoder
	buf []byte
}

func newAACDecoder(asc []byte) (*aacDecoder, error) {
	d, err := aacpcm.NewRawDecoder(asc)
	if err != nil {
		return nil, err
	}
	return &aacDecoder{dec: d}, nil
}

// decode returns one access unit as mono samples (stereo averaged).
func (a *aacDecoder) decode(au []byte) ([]int16, error) {
	out, n, err := a.dec.DecodeFrame(a.buf[:0], au)
	if err != nil {
		return nil, err
	}
	a.buf = out
	ch := a.dec.Channels()
	pcm := make([]int16, n)
	for i := range n {
		var sum int32
		for c := range ch {
			sum += int32(int16(binary.LittleEndian.Uint16(out[2*(i*ch+c):])))
		}
		pcm[i] = int16(sum / int32(ch))
	}
	return pcm, nil
}

// addAudioTrack gives a viewer a sound track: G.711 PCMU at 8 kHz (D6: no pure-Go Opus
// encoder, so phone quality).
func addAudioTrack(pc *webrtc.PeerConnection) (*webrtc.TrackLocalStaticSample, error) {
	track, err := webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypePCMU, ClockRate: 8000}, "audio", "jarvis-camera")
	if err != nil {
		return nil, err
	}
	sender, err := pc.AddTrack(track)
	if err != nil {
		return nil, err
	}
	go drainRTCP(sender)
	return track, nil
}

// pcmuSink feeds the camera's sound to track, resampled to 8 kHz and mu-law encoded.
func pcmuSink(track *webrtc.TrackLocalStaticSample, log *slog.Logger) AudioSink {
	var rs *audio.Resampler
	return func(pcm []int16, rate int) {
		if rs == nil {
			rs = audio.NewResampler(rate, 8000)
		}
		ulaw := live.MulawEncode(rs.Process(pcm, nil))
		if len(ulaw) == 0 {
			return
		}
		if err := track.WriteSample(media.Sample{Data: ulaw, Duration: time.Duration(len(ulaw)) * time.Second / 8000}); err != nil {
			log.Debug("camera: webrtc audio write", "err", err)
		}
	}
}

// drainRTCP reads a sender's RTCP (receiver reports, NACKs) so the interceptors run.
func drainRTCP(s *webrtc.RTPSender) {
	buf := make([]byte, 1500)
	for {
		if _, _, err := s.Read(buf); err != nil {
			return
		}
	}
}
