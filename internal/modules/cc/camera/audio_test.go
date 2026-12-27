package camera

import (
	"log/slog"
	"math"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera/cameratest"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/phone/live"
	"github.com/pion/webrtc/v4"
)

// W7 (D6): the camera's AAC reaches a WebRTC viewer as G.711 PCMU at 8 kHz, and it is the
// camera's sound: the test camera's 1 kHz tone, not silence or noise.
func TestViewerHearsTheCameraAsPCMU(t *testing.T) {
	lv, err := StartLive(cameratest.Serve(t), time.Minute, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lv.Close)
	if !lv.HasAudio() {
		t.Fatal("the test camera's sound was not picked up")
	}
	pc, err := cameratest.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	for _, kind := range []webrtc.RTPCodecType{webrtc.RTPCodecTypeVideo, webrtc.RTPCodecTypeAudio} {
		if _, err := pc.AddTransceiverFromKind(kind, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
			t.Fatal(err)
		}
	}
	const want = 8000 // one second of samples
	heard := make(chan []int16, 1)
	pc.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		if tr.Kind() != webrtc.RTPCodecTypeAudio {
			return
		}
		if c := tr.Codec(); c.MimeType != webrtc.MimeTypePCMU || c.ClockRate != 8000 {
			t.Errorf("codec %s/%d", c.MimeType, c.ClockRate)
		}
		var pcm []int16
		for len(pcm) < want {
			pkt, _, err := tr.ReadRTP()
			if err != nil {
				return
			}
			pcm = append(pcm, live.MulawDecode(pkt.Payload)...)
		}
		heard <- pcm
	})
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	<-gathered
	p, answer, err := Answer(lv, pc.LocalDescription().SDP, nil, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
		t.Fatal(err)
	}
	var pcm []int16
	select {
	case pcm = <-heard:
	case <-time.After(20 * time.Second):
		t.Fatal("no sound reached the viewer")
	}
	pcm = pcm[2000:] // past the encoder's start-up and the viewer's first packets
	if hz := pitch(pcm, 8000); math.Abs(hz-cameratest.ToneHz) > 50 {
		t.Fatalf("heard %.0f Hz, want the camera's %d Hz tone", hz, cameratest.ToneHz)
	}
}

// pitch estimates a pure tone's frequency from its zero crossings.
func pitch(pcm []int16, rate int) float64 {
	cross := 0
	for i := 1; i < len(pcm); i++ {
		if (pcm[i-1] < 0) != (pcm[i] < 0) {
			cross++
		}
	}
	return float64(cross) / 2 / (float64(len(pcm)) / float64(rate))
}
