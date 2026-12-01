// Package cameratest is an in-process RTSP camera for tests: it loops a tiny H.264 clip
// (ffmpeg testsrc2, 64x64, 10 fps, baseline) and announces SPS/PPS only in the SDP, as ffmpeg
// and some IP cameras do.
package cameratest

import (
	_ "embed"
	"net"
	"testing"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
)

//go:embed clip.h264
var clip []byte

// AccessUnits is the clip's SPS, PPS and access units (SPS/PPS split out).
func AccessUnits(t testing.TB) (sps, pps []byte, aus [][][]byte) {
	t.Helper()
	var nalus h264.AnnexB
	if err := nalus.Unmarshal(clip); err != nil {
		t.Fatal(err)
	}
	for _, n := range nalus {
		switch n[0] & 0x1f {
		case 7:
			sps = n
		case 8:
			pps = n
		case 1, 5:
			aus = append(aus, [][]byte{n})
		}
	}
	if sps == nil || pps == nil || len(aus) < 5 {
		t.Fatalf("clip: sps=%v pps=%v aus=%d", sps != nil, pps != nil, len(aus))
	}
	return sps, pps, aus
}

type handler struct{ stream *gortsplib.ServerStream }

func (h *handler) OnDescribe(*gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
	return &base.Response{StatusCode: base.StatusOK}, h.stream, nil
}

func (h *handler) OnSetup(*gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
	return &base.Response{StatusCode: base.StatusOK}, h.stream, nil
}

func (h *handler) OnPlay(*gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
	return &base.Response{StatusCode: base.StatusOK}, nil
}

// Serve starts the camera and returns its rtsp:// URL; it stops when the test ends.
func Serve(t testing.TB) string {
	t.Helper()
	sps, pps, aus := AccessUnits(t)
	addr := FreeAddr(t)
	forma := &format.H264{PayloadTyp: 96, PacketizationMode: 1, SPS: sps, PPS: pps}
	media := &description.Media{Type: description.MediaTypeVideo, Formats: []format.Format{forma}}
	h := &handler{}
	srv := &gortsplib.Server{Handler: h, RTSPAddress: addr}
	h.stream = &gortsplib.ServerStream{Server: srv, Desc: &description.Session{Medias: []*description.Media{media}}}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	if err := h.stream.Initialize(); err != nil {
		t.Fatal(err)
	}
	enc, err := forma.CreateEncoder()
	if err != nil {
		t.Fatal(err)
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		var pts uint32
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond): // pacing only; the RTP clock runs at 10 fps
			}
			pkts, err := enc.Encode(aus[i%len(aus)])
			if err != nil {
				return
			}
			for _, p := range pkts {
				p.Timestamp = pts
				_ = h.stream.WritePacketRTP(media, p)
			}
			pts += 90000 / 10
		}
	}()
	t.Cleanup(func() {
		close(stop)
		<-done
		h.stream.Close()
		srv.Close()
	})
	return "rtsp://" + addr + "/cam"
}

// FreeAddr is a 127.0.0.1 address nothing listens on (an unreachable camera).
func FreeAddr(t testing.TB) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}
