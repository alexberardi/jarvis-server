package camera

import (
	"log/slog"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera/cameratest"
	"github.com/pion/webrtc/v4"
)

// viewer is a WHEP-style client: it offers to receive video and counts the H.264 RTP packets.
func viewer(t *testing.T, live *Live) (packets <-chan struct{}, peer *Peer, client *webrtc.PeerConnection) {
	t.Helper()
	pc, err := cameratest.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo,
		webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
		t.Fatal(err)
	}
	got := make(chan struct{}, 64)
	pc.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		if tr.Codec().MimeType != webrtc.MimeTypeH264 {
			t.Errorf("codec %s", tr.Codec().MimeType)
		}
		for {
			if _, _, err := tr.ReadRTP(); err != nil {
				return
			}
			select {
			case got <- struct{}{}:
			default:
			}
		}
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
	p, answer, err := Answer(live, pc.LocalDescription().SDP, nil, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
		t.Fatal(err)
	}
	return got, p, pc
}

func wait(t *testing.T, c <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(20 * time.Second):
		t.Fatalf("no %s", what)
	}
}

// One camera session serves HLS and several WebRTC viewers; the viewers hold it open past the
// HLS idle timeout, and it closes once the last one has left.
func TestOneCameraFeedsHLSAndWebRTCViewers(t *testing.T) {
	ended := make(chan struct{})
	live, err := StartLive(cameratest.Serve(t), 300*time.Millisecond, slog.New(slog.DiscardHandler), func() { close(ended) })
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()

	// Stands in for the app's HLS session: the test's own clients gather before Answer is called,
	// which on a host with many interfaces, under -race, outlasts the 300 ms idle timer.
	setup := live.Hold()
	a, pa, _ := viewer(t, live)
	b, pb, _ := viewer(t, live)
	setup()
	wait(t, a, "video at viewer a")
	wait(t, b, "video at viewer b")
	if w := get(t, live, "main_stream.m3u8"); w.Code != 200 {
		t.Fatalf("hls beside webrtc: %d", w.Code)
	}

	// Well past the HLS idle timeout: the viewers keep it open.
	select {
	case <-ended:
		t.Fatal("closed while viewers watched")
	case <-time.After(time.Second):
	}
	pa.Close()
	wait(t, b, "video at viewer b after a left")
	pb.Close()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("still open after the last viewer left")
	}
}

func TestAnswerRejectsABadOffer(t *testing.T) {
	live, err := StartLive(cameratest.Serve(t), time.Minute, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if _, _, err := Answer(live, "not sdp", nil, slog.New(slog.DiscardHandler), nil); err == nil {
		t.Fatal("answered garbage")
	}
	if n := holds(live); n != 0 {
		t.Fatalf("a refused offer still holds the stream: %d", n)
	}
}

func holds(l *Live) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.viewers
}

// The server's own ICE gathering can outlast the idle timer: Answer holds the stream from the
// start, not only once it has gathered.
func TestAnswerHoldsTheStreamWhileGathering(t *testing.T) {
	live, err := StartLive(cameratest.Serve(t), time.Minute, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	real := gatheringComplete
	t.Cleanup(func() { gatheringComplete = real })
	whileGathering := -1
	gatheringComplete = func(pc *webrtc.PeerConnection) <-chan struct{} {
		whileGathering = holds(live)
		return real(pc)
	}
	_, p, _ := viewer(t, live)
	if whileGathering != 1 {
		t.Fatalf("holds while gathering: %d", whileGathering)
	}
	p.Close()
	if n := holds(live); n != 0 {
		t.Fatalf("holds after the peer closed: %d", n)
	}
}

func TestCandidateKinds(t *testing.T) {
	sdp := "v=0\r\na=candidate:1 1 udp 2130706431 10.0.0.5 50000 typ host\r\n" +
		"a=candidate:2 1 udp 2130706431 4f1c2d3e-aaaa.local 50001 typ host\r\n" +
		"a=candidate:3 1 udp 1694498815 203.0.113.9 50002 typ srflx raddr 0.0.0.0 rport 0\r\n"
	if got := candidateKinds(sdp); got != "host=1 mdns=1 srflx=1" {
		t.Fatalf("%q", got)
	}
	if got := candidateKinds("v=0\r\n"); got != "none" {
		t.Fatalf("%q", got)
	}
}
