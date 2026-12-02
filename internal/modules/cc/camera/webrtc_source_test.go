package camera

import (
	"log/slog"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera/cameratest"
)

// A WebRTC-only camera feeds the same hub as an RTSP one: a viewer gets its video.
func TestWebRTCCameraFeedsViewers(t *testing.T) {
	live, err := StartLiveWebRTC(cameratest.WebRTCProvider(t), time.Minute, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	got, p, _ := viewer(t, live)
	defer p.Close()
	wait(t, got, "the provider's video at the viewer")
}

// A camera with neither sound nor a speaker (the Nest today: its Opus isn't forwarded) answers
// the audio channel inactive. A sendonly channel without a track gave the browser a track in a
// stream of its own, which the player swapped in for the video: a black picture.
func TestCameraWithoutSoundAnswersAudioInactive(t *testing.T) {
	live, err := StartLiveWebRTC(cameratest.WebRTCProvider(t), time.Minute, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if live.HasAudio() || live.HasSpeaker() {
		t.Fatalf("the provider camera has audio %v, speaker %v", live.HasAudio(), live.HasSpeaker())
	}
	_, answer, _, _ := talker(t, live) // offers sendrecv audio, as the browser does
	if d := audioDirection(answer); d != "inactive" {
		t.Fatalf("audio answered %q, want inactive", d)
	}
}
