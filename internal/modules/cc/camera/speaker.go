package camera

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/base"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtplpcm"
)

// talkGap is how long the speaker stays with a member after their last packet (D4: the app
// sends only while the button is held), before someone else may talk.
const talkGap = time.Second

// talkIdle is how long the talk connection stays open after the last packet. The D340W skips
// its outdoor chime while a backchannel connection is open, idle or not, and drops what it
// hasn't played yet when the connection closes: it plays 1.6-2.0 s behind what it is sent
// (2026-12-09 probe at the door; docs/decisions/2026-12-09-doorbell-talk-on-demand.md).
var talkIdle = 2 * time.Second // a variable so tests can shorten it

// speaker is the camera's ONVIF backchannel (camera-webrtc W6): G.711 mu-law at 8 kHz, as the
// app sends it (D6: forwarded unchanged), one talker at a time. It has a connection of its own,
// open only while someone talks: the stream's connection never sets the backchannel up.
type speaker struct {
	url *base.URL

	talker   any       // who holds it (a Peer); under Live.mu
	lastTalk time.Time // their last packet; under Live.mu

	mu     sync.Mutex // the talk connection, its clock and its idle timer
	conn   *talkConn  // nil while nobody talks
	idle   *time.Timer
	ts     uint32 // the backchannel's RTP clock
	closed bool   // the stream closed: no new talk connection
	keep   int    // KeepTalking holds: no hang-up for idleness meanwhile
}

// talkConn is a connection set up with the backchannel (and the video, as the doorbell was
// heard with: its packets are dropped).
type talkConn struct {
	c      *gortsplib.Client
	media  *description.Media
	enc    *rtplpcm.Encoder
	hangUp func()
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
	l.mu.Unlock()
	return s.send(ulaw) == nil
}

// send plays ulaw on the talk connection, dialling it first when none is open.
func (s *speaker) send(ulaw []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("camera: the stream closed")
	}
	if err := s.connect(); err != nil {
		return err
	}
	tc := s.conn
	pkts, err := tc.enc.Encode(ulaw)
	if err != nil {
		return err
	}
	for _, p := range pkts {
		p.Timestamp += s.ts
		if err := tc.c.WritePacketRTP(tc.media, p); err != nil {
			return err
		}
	}
	s.ts += uint32(len(ulaw))
	s.idleAfter(tc)
	return nil
}

// idleAfter hangs up tc talkIdle from now, unless someone keeps it. Under s.mu.
func (s *speaker) idleAfter(tc *talkConn) {
	if s.idle != nil {
		s.idle.Stop()
	}
	s.idle = time.AfterFunc(talkIdle, func() {
		s.mu.Lock()
		kept := s.keep > 0
		s.mu.Unlock()
		if !kept {
			s.drop(tc)
		}
	})
}

// KeepTalking keeps the talk connection, once open, from hanging up between utterances until
// release (a door conversation: each reconnection costs ~0.5 s before Jarvis's reply). After
// release it hangs up talkIdle after the last packet as usual.
func (l *Live) KeepTalking() (release func()) {
	s := l.speaker
	if s == nil {
		return func() {}
	}
	s.mu.Lock()
	s.keep++
	s.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.keep--; s.keep == 0 && s.conn != nil {
				s.idleAfter(s.conn)
			}
		})
	}
}

// connect dials the talk connection unless one is open. Under s.mu.
func (s *speaker) connect() error {
	if s.conn != nil {
		return nil
	}
	if s.closed {
		return errors.New("camera: the stream closed")
	}
	tc, err := dialTalk(s.url)
	if err != nil {
		return err
	}
	s.conn = tc
	go func() {
		_ = tc.c.Wait() // the camera dropped it, or hangUp
		s.drop(tc)
	}()
	return nil
}

// MuteRing opens the talk connection now and keeps it until release: a Reolink D340W skips
// its outdoor chime while one is open (decision 2026-12-09-doorbell-talk-on-demand), so a
// stranger's press rings only indoors while Jarvis answers the door. It reports whether a
// connection is open.
func (l *Live) MuteRing() (release func(), ok bool) {
	release = l.KeepTalking()
	s := l.speaker
	if s == nil {
		return release, false
	}
	s.mu.Lock()
	err := s.connect()
	s.mu.Unlock()
	return release, err == nil
}

// Rang replaces an open talk connection after a doorbell press: a D340W plays nothing more on
// a connection that was open through the press (2026-12-07, and the stranger test on
// 2026-12-09 18:30), while one opened after it works. A held connection is re-dialled at once
// so the outdoor chime stays muted; an idle one just hangs up and the next Speak dials.
func (l *Live) Rang() {
	s := l.speaker
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tc := s.conn
	if tc == nil {
		return
	}
	s.conn = nil
	tc.hangUp()
	if s.keep > 0 {
		_ = s.connect() // on failure the next Speak dials again
	}
}

// drop hangs up tc, the talk connection or an earlier one.
func (s *speaker) drop(tc *talkConn) {
	s.mu.Lock()
	if s.conn == tc {
		s.conn = nil
	}
	s.mu.Unlock()
	tc.hangUp()
}

// close hangs up the talk connection for good: the stream closed.
func (s *speaker) close() {
	s.mu.Lock()
	s.closed = true
	tc := s.conn
	s.conn = nil
	if s.idle != nil {
		s.idle.Stop()
	}
	s.mu.Unlock()
	if tc != nil {
		tc.hangUp()
	}
}

// dialTalk opens a talk connection to the camera at u.
func dialTalk(u *base.URL) (*talkConn, error) {
	c, hangUp, desc, err := dial(u, true)
	if err != nil {
		return nil, err
	}
	m, g := findSpeaker(desc)
	if m == nil {
		hangUp()
		return nil, errors.New("camera: no backchannel")
	}
	enc, err := g.CreateEncoder()
	if err != nil {
		hangUp()
		return nil, err
	}
	medias := []*description.Media{m}
	var h264 *format.H264
	if v := desc.FindFormat(&h264); v != nil {
		medias = append([]*description.Media{v}, medias...)
	}
	for _, md := range medias {
		if _, err := c.Setup(desc.BaseURL, md, 0, 0); err != nil {
			hangUp()
			return nil, fmt.Errorf("camera: talk setup: %w", err)
		}
	}
	if _, err := c.Play(nil); err != nil {
		hangUp()
		return nil, fmt.Errorf("camera: talk play: %w", err)
	}
	return &talkConn{c: c, media: m, enc: enc, hangUp: hangUp}, nil
}

// silent is mu-law digital silence (0xFF and 0x7F are +0 and -0).
func silent(ulaw []byte) bool {
	return len(bytes.Trim(ulaw, "\xff\x7f")) == 0
}
