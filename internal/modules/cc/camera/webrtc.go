package camera

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/sdp/v3"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

// Peer is one viewer's WebRTC session on a Live (docs/cc/camera-webrtc.md W1): the camera's H.264,
// forwarded without transcoding. It holds the Live open until it ends.
type Peer struct {
	pc      *webrtc.PeerConnection
	live    *Live
	nego    sync.Mutex // one renegotiation at a time
	release func()
	remove  func()
	once    sync.Once
	onEnd   func()
}

// Answer starts a peer for offerSDP (a WHEP offer: the client receives video) on live, and
// returns its SDP answer with every ICE candidate in it (no trickle, camera-webrtc D2). onEnd
// runs once when the peer ends (closed, failed or disconnected).
func Answer(live *Live, offerSDP string, iceServers []webrtc.ICEServer, log *slog.Logger, onEnd func()) (*Peer, string, error) {
	// Hold from the start: ICE gathering can outlast the stream's idle timer, which would close
	// the stream under a peer that is still being answered.
	release := live.Hold()
	answered := false
	defer func() {
		if !answered {
			release()
		}
	}()
	me := &webrtc.MediaEngine{}
	if err := me.RegisterDefaultCodecs(); err != nil {
		return nil, "", err
	}
	api := newWebRTCAPI(me)
	pc, err := api.NewPeerConnection(webrtc.Configuration{ICEServers: iceServers})
	if err != nil {
		return nil, "", err
	}
	track, err := webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000,
			SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f"},
		"video", "jarvis-camera")
	if err != nil {
		pc.Close()
		return nil, "", err
	}
	sender, err := pc.AddTrack(track)
	if err != nil {
		pc.Close()
		return nil, "", err
	}
	go drainRTCP(sender)
	var sound *webrtc.TrackLocalStaticSample
	if live.HasAudio() || live.HasSpeaker() {
		if sound, err = addAudio(pc, live.HasAudio(), live.HasSpeaker()); err != nil {
			pc.Close()
			return nil, "", err
		}
	}
	var talked atomic.Int64 // unix nanos of the member's last packet that reached the speaker
	p := &Peer{pc: pc, live: live, onEnd: onEnd}
	if live.HasSpeaker() {
		pc.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
			if tr.Kind() != webrtc.RTPCodecTypeAudio || tr.Codec().MimeType != webrtc.MimeTypePCMU {
				return
			}
			for {
				pkt, _, err := tr.ReadRTP()
				if err != nil {
					return
				}
				if live.Speak(p, pkt.Payload) {
					talked.Store(time.Now().UnixNano())
				}
			}
		})
	}

	if !live.HasSpeaker() {
		// pion upgrades a sendonly transceiver to sendrecv for a sendrecv offer; the answer must say
		// listen-only so the app shows no talk button (D7).
		if offerSDP, err = listenOnly(offerSDP, live.HasAudio()); err != nil {
			pc.Close()
			return nil, "", fmt.Errorf("camera: bad offer: %w", err)
		}
	}
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offerSDP}); err != nil {
		pc.Close()
		return nil, "", fmt.Errorf("camera: bad offer: %w", err)
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		pc.Close()
		return nil, "", fmt.Errorf("camera: answer: %w", err)
	}
	gathered := gatheringComplete(pc)
	if err := pc.SetLocalDescription(answer); err != nil {
		pc.Close()
		return nil, "", err
	}
	<-gathered

	p.release = release
	clock := live.ClockRate()
	if clock == 0 {
		clock = 90000
	}
	var started bool
	var last int64
	removeVideo := live.AddVideoSink(func(au [][]byte, pts int64) {
		if !started { // a viewer starts on a keyframe
			if !hasIDR(au) {
				return
			}
			started, last = true, pts
		}
		dur := time.Duration(pts-last) * time.Second / time.Duration(clock)
		if dur <= 0 || dur > time.Second {
			dur = time.Second / 30
		}
		last = pts
		if err := track.WriteSample(media.Sample{Data: annexB(au), Duration: dur}); err != nil && !errors.Is(err, errClosed) {
			log.Debug("camera: webrtc write", "err", err)
		}
	})
	removeAudio := func() {}
	if sound != nil {
		ducked := func() bool { return time.Since(time.Unix(0, talked.Load())) < duckFor }
		removeAudio = live.AddAudioSink(pcmuSink(sound, ducked, log))
	}
	p.remove = func() { removeVideo(); removeAudio() }
	log.Info("camera: viewer offered", "candidates", candidateKinds(offerSDP), "answered", candidateKinds(pc.LocalDescription().SDP))
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		log.Info("camera: viewer connection", "state", s.String()) // a phone that never connects falls back to HLS
		switch s {
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateDisconnected, webrtc.PeerConnectionStateClosed:
			go p.Close() // not on pion's callback goroutine
		}
	})
	answered = true
	return p, pc.LocalDescription().SDP, nil
}

// gatheringComplete is webrtc.GatheringCompletePromise; tests look at the stream while Answer gathers.
var gatheringComplete = webrtc.GatheringCompletePromise

var errClosed = errors.New("closed")

// candidateKinds counts an SDP's ICE candidates by type ("host", "srflx", "relay"; "mdns" for a
// host hidden behind a .local name, which only resolves with mDNS), e.g. "host=2 mdns=1".
func candidateKinds(sdp string) string {
	n := map[string]int{}
	for _, l := range strings.Split(sdp, "\n") {
		f := strings.Fields(strings.TrimPrefix(strings.TrimSpace(l), "a="))
		if len(f) < 8 || !strings.HasPrefix(f[0], "candidate:") || f[6] != "typ" {
			continue
		}
		kind := f[7]
		if kind == "host" && strings.HasSuffix(f[4], ".local") {
			kind = "mdns"
		}
		n[kind]++
	}
	var out []string
	for _, k := range []string{"host", "mdns", "srflx", "prflx", "relay"} {
		if n[k] > 0 {
			out = append(out, fmt.Sprintf("%s=%d", k, n[k]))
		}
	}
	return cmp.Or(strings.Join(out, " "), "none")
}

// Speaker reports whether the camera can play the member's voice (an ONVIF backchannel).
func (p *Peer) Speaker() bool { return p.live.HasSpeaker() }

// Renegotiate answers a new offer on the same session: the app offers its talk channel only
// while the member holds Talk and withdraws it on release, because a native WebRTC stack opens
// the microphone for as long as an audio channel can send (camera-webrtc W6).
func (p *Peer) Renegotiate(offerSDP string) (string, error) {
	p.nego.Lock()
	defer p.nego.Unlock()
	var err error
	if !p.live.HasSpeaker() {
		if offerSDP, err = listenOnly(offerSDP, p.live.HasAudio()); err != nil {
			return "", fmt.Errorf("camera: bad offer: %w", err)
		}
	}
	if err := p.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offerSDP}); err != nil {
		return "", fmt.Errorf("camera: bad offer: %w", err)
	}
	answer, err := p.pc.CreateAnswer(nil)
	if err != nil {
		return "", fmt.Errorf("camera: answer: %w", err)
	}
	gathered := webrtc.GatheringCompletePromise(p.pc)
	if err := p.pc.SetLocalDescription(answer); err != nil {
		return "", err
	}
	<-gathered // already complete without an ICE restart
	return p.pc.LocalDescription().SDP, nil
}

// duckFor keeps the door's sound low this long after the member's last word (D4).
const duckFor = 300 * time.Millisecond

// Close ends the peer and lets go of the Live. Safe to call more than once.
func (p *Peer) Close() {
	p.once.Do(func() {
		p.remove()
		p.release()
		_ = p.pc.Close()
		if p.onEnd != nil {
			p.onEnd()
		}
	})
}

func hasIDR(au [][]byte) bool {
	for _, n := range au {
		if len(n) > 0 && n[0]&0x1f == nalIDR {
			return true
		}
	}
	return false
}

// annexB joins an access unit's NAL units with start codes, as WriteSample's H.264 payloader expects.
func annexB(au [][]byte) []byte {
	var b bytes.Buffer
	for _, n := range au {
		b.Write([]byte{0, 0, 0, 1})
		b.Write(n)
	}
	return b.Bytes()
}

// listenOnly marks the offer's sending audio as receive-only (the viewer may listen, not talk),
// or, when the camera has no sound either, the whole audio channel inactive: answered sendonly
// with no track, it reached the browser as a track in a stream of its own.
func listenOnly(offer string, sound bool) (string, error) {
	var d sdp.SessionDescription
	if err := d.UnmarshalString(offer); err != nil {
		return "", err
	}
	for _, m := range d.MediaDescriptions {
		if m.MediaName.Media != "audio" {
			continue
		}
		for i, a := range m.Attributes {
			switch a.Key {
			case "sendrecv":
				m.Attributes[i].Key = "recvonly"
				if !sound {
					m.Attributes[i].Key = "inactive"
				}
			case "sendonly":
				m.Attributes[i].Key = "inactive"
			case "recvonly":
				if !sound {
					m.Attributes[i].Key = "inactive"
				}
			}
		}
	}
	b, err := d.Marshal()
	return string(b), err
}

// LoopbackCandidates makes the server's peers offer 127.0.0.1 candidates; tests set it so they
// connect in a network namespace with only lo. Production leaves it off (pion's default).
var LoopbackCandidates bool

func newWebRTCAPI(me *webrtc.MediaEngine) *webrtc.API {
	var se webrtc.SettingEngine
	se.SetIncludeLoopbackCandidate(LoopbackCandidates)
	return webrtc.NewAPI(webrtc.WithMediaEngine(me), webrtc.WithSettingEngine(se))
}
