package camera

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

// Peer is one viewer's WebRTC session on a Live (docs/cc/camera-webrtc.md W1): the camera's H.264,
// forwarded without transcoding. It holds the Live open until it ends.
type Peer struct {
	pc      *webrtc.PeerConnection
	release func()
	remove  func()
	once    sync.Once
	onEnd   func()
}

// Answer starts a peer for offerSDP (a WHEP offer: the client receives video) on live, and
// returns its SDP answer with every ICE candidate in it (no trickle, camera-webrtc D2). onEnd
// runs once when the peer ends (closed, failed or disconnected).
func Answer(live *Live, offerSDP string, iceServers []webrtc.ICEServer, log *slog.Logger, onEnd func()) (*Peer, string, error) {
	me := &webrtc.MediaEngine{}
	if err := me.RegisterDefaultCodecs(); err != nil {
		return nil, "", err
	}
	api := webrtc.NewAPI(webrtc.WithMediaEngine(me))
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
	if live.HasAudio() {
		if sound, err = addAudioTrack(pc); err != nil {
			pc.Close()
			return nil, "", err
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
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(answer); err != nil {
		pc.Close()
		return nil, "", err
	}
	<-gathered

	p := &Peer{pc: pc, release: live.Hold(), onEnd: onEnd}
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
		removeAudio = live.AddAudioSink(pcmuSink(sound, log))
	}
	p.remove = func() { removeVideo(); removeAudio() }
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		switch s {
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateDisconnected, webrtc.PeerConnectionStateClosed:
			go p.Close() // not on pion's callback goroutine
		}
	})
	return p, pc.LocalDescription().SDP, nil
}

var errClosed = errors.New("closed")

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
