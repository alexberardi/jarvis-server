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
