package camera

import (
	"bytes"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
)

// clipAUs is testdata/clip.h264 (ffmpeg testsrc2, 64x64, 10 fps, baseline) as access units,
// with its SPS and PPS split out: the fake camera announces them only in the SDP, like ffmpeg.
func clipAUs(t *testing.T) (sps, pps []byte, aus [][][]byte) {
	t.Helper()
	raw, err := os.ReadFile("testdata/clip.h264")
	if err != nil {
		t.Fatal(err)
	}
	var nalus h264.AnnexB
	if err := nalus.Unmarshal(raw); err != nil {
		t.Fatal(err)
	}
	for _, n := range nalus {
		switch n[0] & 0x1f {
		case nalSPS:
			sps = n
		case nalPPS:
			pps = n
		case 1, nalIDR:
			aus = append(aus, [][]byte{n})
		}
	}
	if sps == nil || pps == nil || len(aus) < 5 {
		t.Fatalf("clip: sps=%v pps=%v aus=%d", sps != nil, pps != nil, len(aus))
	}
	return sps, pps, aus
}

type fakeCamera struct {
	stream *gortsplib.ServerStream
}

func (f *fakeCamera) OnDescribe(*gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
	return &base.Response{StatusCode: base.StatusOK}, f.stream, nil
}

func (f *fakeCamera) OnSetup(*gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
	return &base.Response{StatusCode: base.StatusOK}, f.stream, nil
}

func (f *fakeCamera) OnPlay(*gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
	return &base.Response{StatusCode: base.StatusOK}, nil
}

// startFakeCamera serves the clip on a loop over RTSP and returns its URL.
func startFakeCamera(t *testing.T) string {
	t.Helper()
	sps, pps, aus := clipAUs(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	forma := &format.H264{PayloadTyp: 96, PacketizationMode: 1, SPS: sps, PPS: pps}
	media := &description.Media{Type: description.MediaTypeVideo, Formats: []format.Format{forma}}
	cam := &fakeCamera{}
	srv := &gortsplib.Server{Handler: cam, RTSPAddress: addr}
	cam.stream = &gortsplib.ServerStream{Server: srv, Desc: &description.Session{Medias: []*description.Media{media}}}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	if err := cam.stream.Initialize(); err != nil {
		t.Fatal(err)
	}
	enc, err := forma.CreateEncoder()
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	done := make(chan struct{})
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
				_ = cam.stream.WritePacketRTP(media, p)
			}
			pts += 90000 / 10
		}
	}()
	t.Cleanup(func() {
		close(stop)
		<-done
		cam.stream.Close()
		srv.Close()
	})
	return "rtsp://" + addr + "/cam"
}

// get serves one HLS file from l; a request that is still blocked after 20 s fails the test.
func get(t *testing.T, l *Live, file string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v0/cameras/stream/x/"+file, nil)
	done := make(chan struct{})
	go func() { l.Handle(w, r, file); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatalf("%s: no answer", file)
	}
	return w
}

func TestLiveServesHLSFromAnSDPOnlyH264Camera(t *testing.T) {
	url := startFakeCamera(t)
	ended := make(chan struct{})
	l, err := StartLive(url, time.Hour, slog.New(slog.DiscardHandler), func() { close(ended) })
	if err != nil {
		t.Fatal(err)
	}

	if w := get(t, l, PlaylistName); w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte("main_stream.m3u8")) {
		t.Fatalf("playlist: %d %s", w.Code, w.Body)
	}
	w := get(t, l, "main_stream.m3u8")
	seg := regexp.MustCompile(`(?m)^\S+\.ts$`).Find(w.Body.Bytes())
	if w.Code != 200 || seg == nil {
		t.Fatalf("media playlist: %d %s", w.Code, w.Body)
	}
	if w := get(t, l, string(seg)); w.Code != 200 || w.Body.Len() < 188 || w.Body.Bytes()[0] != 0x47 {
		t.Fatalf("segment %s: %d, %d bytes", seg, w.Code, w.Body.Len())
	}

	l.Close()
	<-ended
	l.Close() // idempotent
	if w := get(t, l, "main_stream.m3u8"); w.Code != 404 {
		t.Fatalf("after close: %d", w.Code)
	}
}

func TestStartLiveFailsWithoutACamera(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	if _, err := StartLive("rtsp://"+addr+"/cam", time.Hour, slog.New(slog.DiscardHandler), nil); err == nil {
		t.Fatal("started against a closed port")
	}
	if _, err := StartLive("http://example.invalid/", time.Hour, slog.New(slog.DiscardHandler), nil); err == nil {
		t.Fatal("started with a non-RTSP URL")
	}
}

func TestWithParamsPrependsMissingSPSAndPPSOnKeyframes(t *testing.T) {
	sps, pps, idr, slice := []byte{0x67, 1}, []byte{0x68, 2}, []byte{0x65, 3}, []byte{0x41, 4}
	p := paramSets{sps: sps, pps: pps}
	if got := p.withParams([][]byte{idr}); len(got) != 3 || got[0][0] != 0x67 || got[1][0] != 0x68 || got[2][0] != 0x65 {
		t.Fatalf("keyframe: %x", got)
	}
	if got := p.withParams([][]byte{slice}); len(got) != 1 {
		t.Fatalf("non-keyframe changed: %x", got)
	}
	newSPS := []byte{0x67, 9}
	if got := p.withParams([][]byte{newSPS, pps, idr}); len(got) != 3 || p.sps[1] != 9 {
		t.Fatalf("in-band params: %x, kept %x", got, p.sps)
	}
	if got := (&paramSets{}).withParams([][]byte{idr}); len(got) != 1 {
		t.Fatalf("no known params: %x", got)
	}
}
