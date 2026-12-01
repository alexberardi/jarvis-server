package camera

import (
	"bytes"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtplpcm"
)

// talkGap is how long the speaker stays with a member after their last packet (D4: the app
// sends only while the button is held), before someone else may talk.
const talkGap = time.Second

// speaker is the camera's ONVIF backchannel (camera-webrtc W6): G.711 mu-law at 8 kHz, as the
// app sends it (D6: forwarded unchanged), one talker at a time.
type speaker struct {
	media *description.Media
	enc   *rtplpcm.Encoder

	talker   any       // who holds it (a Peer)
	lastTalk time.Time // their last packet
	ts       uint32    // the backchannel's RTP clock
}

// findSpeaker is a backchannel the hub can feed: mu-law, 8 kHz mono.
// shortcut: A-law and other rates are not offered a talk button; add a transcode when a camera needs it.
func findSpeaker(desc *description.Session) (*description.Media, *format.G711) {
	for _, m := range desc.Medias {
		if !m.IsBackChannel {
			continue
		}
		for _, f := range m.Formats {
			if g, ok := f.(*format.G711); ok && g.MULaw && g.SampleRate == 8000 && g.ChannelCount == 1 {
				return m, g
			}
		}
	}
	return nil, nil
}

// HasSpeaker reports whether members can talk through the camera (its capabilities include a
// reachable speaker, D7); the WHEP answer offers talk-back only then.
func (l *Live) HasSpeaker() bool { return l.speaker != nil }

// Speak plays a talker's mu-law audio on the camera's speaker. It reports false, sending
// nothing, while another talker holds the speaker (until talkGap after their last packet) or
// when the camera has none. Digital silence (a muted track) is not talk.
func (l *Live) Speak(talker any, ulaw []byte) bool {
	if l.speaker == nil || silent(ulaw) {
		return false
	}
	l.mu.Lock()
	s := l.speaker
	now := l.now()
	if l.closed || (s.talker != nil && s.talker != talker && now.Sub(s.lastTalk) < talkGap) {
		l.mu.Unlock()
		return false
	}
	s.talker, s.lastTalk = talker, now
	pkts, err := s.enc.Encode(ulaw)
	if err != nil {
		l.mu.Unlock()
		return false
	}
	for _, p := range pkts {
		p.Timestamp += s.ts
	}
	s.ts += uint32(len(ulaw))
	l.mu.Unlock()
	for _, p := range pkts {
		if err := l.client.WritePacketRTP(s.media, p); err != nil {
			return false
		}
	}
	return true
}

// silent is mu-law digital silence (0xFF and 0x7F are +0 and -0).
func silent(ulaw []byte) bool {
	return len(bytes.Trim(ulaw, "\xff\x7f")) == 0
}
