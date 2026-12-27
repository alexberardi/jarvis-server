package camera

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera/cameratest"
	"github.com/pion/webrtc/v4"
)

// With a TURN server configured (camera-webrtc D3), the answer offers a relayed candidate on
// it: a viewer away from home reaches jarvisd through the relay.
func TestAnswerGathersARelayCandidateFromTURN(t *testing.T) {
	url, user, pass := cameratest.TURN(t)
	live, err := StartLive(cameratest.Serve(t), time.Minute, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(live.Close)
	pc, err := cameratest.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo,
		webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
		t.Fatal(err)
	}
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := pc.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	p, answer, err := Answer(live, offer.SDP, []webrtc.ICEServer{{
		URLs: []string{url}, Username: user, Credential: pass,
	}}, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	if !strings.Contains(answer, "typ relay") {
		t.Fatalf("no relay candidate in the answer:\n%s", answer)
	}
}
