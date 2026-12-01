// Package cameratest is an in-process RTSP camera for tests: it loops a tiny H.264 clip
// (ffmpeg testsrc2, 64x64, 10 fps, baseline) and announces SPS/PPS only in the SDP, as ffmpeg
// and some IP cameras do.
package cameratest

import (
	_ "embed"
	"fmt"
	"net"
	"sync"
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
	sps, pps, aus, err := accessUnits()
	if err != nil {
		t.Fatal(err)
	}
	return sps, pps, aus
}

func accessUnits() (sps, pps []byte, aus [][][]byte, err error) {
	var nalus h264.AnnexB
	if err := nalus.Unmarshal(clip); err != nil {
		return nil, nil, nil, err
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
		return nil, nil, nil, fmt.Errorf("clip: sps=%v pps=%v aus=%d", sps != nil, pps != nil, len(aus))
	}
	return sps, pps, aus, nil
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

// Serve starts the camera and returns its rtsp:// URL; it stops when the test ends. It sends
// frames faster than their timestamps (tests want the stream now, not in real time).
func Serve(t testing.TB) string {
	t.Helper()
	url, stop, err := serve(FreeAddr(t), 5*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	return url
}

// ServeAddr starts the camera on addr (host:port) at the clip's real 10 fps, for a player
// that shows it (a browser's jitter buffer needs frames on time): its rtsp:// URL and stop.
func ServeAddr(addr string) (url string, stop func(), err error) {
	return serve(addr, time.Second/10)
}

func serve(addr string, pace time.Duration) (string, func(), error) {
	sps, pps, aus, err := accessUnits()
	if err != nil {
		return "", nil, err
	}
	forma := &format.H264{PayloadTyp: 96, PacketizationMode: 1, SPS: sps, PPS: pps}
	media := &description.Media{Type: description.MediaTypeVideo, Formats: []format.Format{forma}}
	h := &handler{}
	srv := &gortsplib.Server{Handler: h, RTSPAddress: addr}
	h.stream = &gortsplib.ServerStream{Server: srv, Desc: &description.Session{Medias: []*description.Media{media}}}
	if err := srv.Start(); err != nil {
		return "", nil, err
	}
	if err := h.stream.Initialize(); err != nil {
		srv.Close()
		return "", nil, err
	}
	enc, err := forma.CreateEncoder()
	if err != nil {
		h.stream.Close()
		srv.Close()
		return "", nil, err
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(pace)
		defer tick.Stop()
		var pts uint32
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-tick.C: // pacing only; the RTP clock runs at 10 fps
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
	var once sync.Once
	return "rtsp://" + addr + "/cam", func() {
		once.Do(func() {
			close(stop)
			<-done
			h.stream.Close()
			srv.Close()
		})
	}, nil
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
