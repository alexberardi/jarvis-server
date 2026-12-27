package camera

import (
	"log/slog"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera/cameratest"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

// holdToTalk is a WHEP client like the app: it opens listen-only and offers its microphone
// only while the member holds Talk, renegotiating on press and release.
type holdToTalk struct {
	t      *testing.T
	pc     *webrtc.PeerConnection
	peer   *Peer
	mic    *webrtc.TrackLocalStaticSample
	sender *webrtc.RTPSender
	up     chan struct{}
}

func openHoldToTalk(t *testing.T, lv *Live) (*holdToTalk, string) {
	t.Helper()
	pc, err := cameratest.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	for _, k := range []webrtc.RTPCodecType{webrtc.RTPCodecTypeVideo, webrtc.RTPCodecTypeAudio} {
		if _, err := pc.AddTransceiverFromKind(k, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
			t.Fatal(err)
		}
	}
	mic, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypePCMU, ClockRate: 8000}, "mic", "member")
	if err != nil {
		t.Fatal(err)
	}
	h := &holdToTalk{t: t, pc: pc, mic: mic, up: make(chan struct{})}
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		if s == webrtc.PeerConnectionStateConnected {
			close(h.up)
		}
	})
	offer := h.offer()
	p, answer, err := Answer(lv, offer, nil, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	h.peer = p
	h.apply(answer)
	return h, answer
}

func (h *holdToTalk) offer() string {
	h.t.Helper()
	offer, err := h.pc.CreateOffer(nil)
	if err != nil {
		h.t.Fatal(err)
	}
	gathered := webrtc.GatheringCompletePromise(h.pc)
	if err := h.pc.SetLocalDescription(offer); err != nil {
		h.t.Fatal(err)
	}
	<-gathered
	return h.pc.LocalDescription().SDP
}

func (h *holdToTalk) apply(answer string) {
	h.t.Helper()
	if err := h.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
		h.t.Fatal(err)
	}
}

// renegotiate sends a new offer on the session and applies the answer; it returns the answer.
func (h *holdToTalk) renegotiate() string {
	h.t.Helper()
	answer, err := h.peer.Renegotiate(h.offer())
	if err != nil {
		h.t.Fatal(err)
	}
	h.apply(answer)
	return answer
}

func (h *holdToTalk) press() string {
	h.t.Helper()
	var err error
	if h.sender, err = h.pc.AddTrack(h.mic); err != nil {
		h.t.Fatal(err)
	}
	return h.renegotiate()
}

func (h *holdToTalk) release() string {
	h.t.Helper()
	if err := h.pc.RemoveTrack(h.sender); err != nil {
		h.t.Fatal(err)
	}
	return h.renegotiate()
}

// say sends d of a 440 Hz tone from the microphone.
func (h *holdToTalk) say(d time.Duration) {
	for i := 0; i < int(d/(20*time.Millisecond)); i++ {
		_ = h.mic.WriteSample(media.Sample{Data: toneULaw(440, i*160, 160), Duration: 20 * time.Millisecond})
		time.Sleep(20 * time.Millisecond) // real time: the pacing the speaker's backchannel expects
	}
}

// heardWithin waits for a payload that isn't silence on the camera's speaker.
func heardWithin(heard <-chan []byte, d time.Duration) bool {
	deadline := time.After(d)
	for {
		select {
		case p := <-heard:
			if !silent(p) {
				return true
			}
		case <-deadline:
			return false
		}
	}
}

func drainBytes(c <-chan []byte) {
	for {
		select {
		case <-c:
		default:
			return
		}
	}
}

// W6 for native apps: a native WebRTC stack opens the microphone for as long as its audio can
// send, so the app opens listen-only and adds its talk channel only while Talk is held. The
// first answer says the camera has a speaker; each press and release renegotiates the session.
func TestTalkChannelOpensOnlyWhileHeld(t *testing.T) {
	url, heard := cameratest.ServeSpeaker(t)
	lv, err := StartLive(url, time.Minute, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lv.Close)
	h, answer := openHoldToTalk(t, lv)
	if !h.peer.Speaker() {
		t.Fatal("the peer does not report the camera's speaker")
	}
	if d := audioDirection(answer); d != "sendonly" {
		t.Fatalf("a listen-only offer was answered %q, want sendonly", d)
	}
	select {
	case <-h.up:
	case <-time.After(20 * time.Second):
		t.Fatal("not connected")
	}

	for round := 1; round <= 2; round++ { // the second round: the talk channel comes back after a release
		if d := audioDirection(h.press()); d != "sendrecv" {
			t.Fatalf("round %d: press answered %q, want sendrecv", round, d)
		}
		go h.say(3 * time.Second)
		if !heardWithin(heard, 5*time.Second) {
			t.Fatalf("round %d: the speaker heard nothing while Talk was held", round)
		}
		time.Sleep(3 * time.Second) // let the words finish
		if d := audioDirection(h.release()); d != "sendonly" {
			t.Fatalf("round %d: release answered %q, want sendonly", round, d)
		}
		drainBytes(heard)
		h.say(time.Second) // a track that is no longer negotiated sends nothing
		if heardWithin(heard, time.Second) {
			t.Fatalf("round %d: the speaker heard the member after Talk was released", round)
		}
	}
}

// A camera without a speaker never takes a talk channel, even when the app asks for one.
func TestRenegotiatingWithoutASpeakerStaysListenOnly(t *testing.T) {
	lv, err := StartLive(cameratest.ServeRefusingBackChannel(t), time.Minute, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lv.Close)
	h, _ := openHoldToTalk(t, lv)
	if h.peer.Speaker() {
		t.Fatal("a camera without a backchannel reports a speaker")
	}
	if d := audioDirection(h.press()); d != "sendonly" { // the door's sound only
		t.Fatalf("press on a camera without a speaker answered %q, want sendonly", d)
	}
}
