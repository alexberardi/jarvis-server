// Package cameratest is an in-process RTSP camera for tests: it loops a tiny H.264 clip
// (ffmpeg testsrc2, 64x64, 10 fps, baseline) and announces SPS/PPS only in the SDP, as ffmpeg
// and some IP cameras do.
package cameratest

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"fmt"
	"math"
	"net"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/turn/v5"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtpmpeg4audio"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	aacpcm "github.com/tphakala/go-aac/pcm"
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

type handler struct {
	stream *gortsplib.ServerStream
	sub    *gortsplib.ServerStream // the video-only sub stream at /sub, with options.sub
	opts   options

	mu      sync.Mutex
	talk    map[*gortsplib.ServerSession]bool // sessions playing with the backchannel: true once deaf
	pressed time.Time                         // the last press: talk audio until PressDrops after it is lost
}

// PressDrops is how long after a press the test doorbell plays no talk audio, on any
// connection (the D340W's is 2-3 s, and audio it had not played yet goes too).
const PressDrops = 150 * time.Millisecond

// streamFor is the stream a request's path names.
func (h *handler) streamFor(path string) *gortsplib.ServerStream {
	if h.sub != nil && strings.HasPrefix(strings.TrimPrefix(path, "/"), "sub") {
		return h.sub
	}
	return h.stream
}

// options are the test camera's variants.
type options struct {
	speaker chan []byte // an ONVIF backchannel (PCMU, 8 kHz) whose payloads go here
	refuse  bool        // refuse a DESCRIBE that requires the backchannel (an older camera: 551)
	sub     bool        // also serve a video-only sub stream at /sub (a Reolink's low-resolution one)
}

func (h *handler) OnDescribe(ctx *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
	if h.opts.refuse && len(ctx.Request.Header["Require"]) > 0 {
		return &base.Response{StatusCode: base.StatusOptionNotSupported}, nil, nil
	}
	return &base.Response{StatusCode: base.StatusOK}, h.streamFor(ctx.Path), nil
}

func (h *handler) OnSetup(ctx *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
	return &base.Response{StatusCode: base.StatusOK}, h.streamFor(ctx.Path), nil
}

func (h *handler) OnPlay(ctx *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
	if heard := h.opts.speaker; heard != nil {
		ss := ctx.Session
		if slices.ContainsFunc(ss.Medias(), func(m *description.Media) bool { return m.IsBackChannel }) {
			h.mu.Lock()
			h.talk[ss] = false
			h.mu.Unlock()
		}
		ss.OnPacketRTPAny(func(m *description.Media, _ format.Format, pkt *rtp.Packet) {
			if !m.IsBackChannel {
				return
			}
			h.mu.Lock()
			deaf, ringing := h.talk[ss], time.Since(h.pressed) < PressDrops
			h.mu.Unlock()
			if deaf || ringing { // open through a press, or just pressed: the doorbell plays nothing
				return
			}
			select {
			case heard <- slices.Clone(pkt.Payload):
			default: // the test stopped listening
			}
		})
	}
	return &base.Response{StatusCode: base.StatusOK}, nil
}

func (h *handler) OnSessionClose(ctx *gortsplib.ServerHandlerOnSessionCloseCtx) {
	h.mu.Lock()
	delete(h.talk, ctx.Session)
	h.mu.Unlock()
}

// press is a press of the doorbell's button: whether the outdoor chime rang.
func (h *handler) press() (outdoor bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ss := range h.talk {
		h.talk[ss] = true
	}
	h.pressed = time.Now()
	return len(h.talk) == 0
}

// Serve starts the camera and returns its rtsp:// URL; it stops when the test ends. It sends
// frames faster than their timestamps (tests want the stream now, not in real time).
func Serve(t testing.TB) string {
	t.Helper()
	return serveTest(t, options{})
}

// ServeSpeaker is Serve with a speaker (an ONVIF backchannel, G.711 mu-law at 8 kHz, as a
// Reolink has): what is sent to it arrives on heard, one RTP payload at a time.
func ServeSpeaker(t testing.TB) (url string, heard <-chan []byte) {
	t.Helper()
	ch := make(chan []byte, 1024)
	return serveTest(t, options{speaker: ch}), ch
}

// Doorbell is a Reolink D340W as measured at the door (decision
// 2026-12-09-doorbell-talk-on-demand): Main is the stream with sound and the speaker, Sub the
// same video alone at /sub (the test clip is already small). Both are one camera (one
// host:port), so camera.Conns counts every connection to it. Its button follows the doorbell:
//   - a press rings the outdoor chime only when no talk connection (the ONVIF backchannel set
//     up and playing) is open; video-only connections don't matter;
//   - a talk connection open through a press plays nothing afterwards; one opened after works;
//   - for PressDrops after a press, no talk audio plays on any connection.
//
// Heard is what the speaker plays, one RTP payload at a time. Not modelled: the 1.6-2 s
// playback lag and the unplayed audio a hang-up drops.
type Doorbell struct {
	Main, Sub string
	Heard     <-chan []byte
	h         *handler
}

// Press presses the doorbell's button and reports whether the outdoor chime rang.
func (d *Doorbell) Press() (outdoor bool) { return d.h.press() }

// Talking is how many talk sessions the doorbell still has open: it sees a client's close a
// moment after the client does.
func (d *Doorbell) Talking() int {
	d.h.mu.Lock()
	defer d.h.mu.Unlock()
	return len(d.h.talk)
}

// ServeDoorbell starts a Doorbell; it stops when the test ends.
func ServeDoorbell(t testing.TB) *Doorbell {
	t.Helper()
	ch := make(chan []byte, 1024)
	url, h, stop, err := serveHandler(FreeAddr(t), 5*time.Millisecond, options{speaker: ch, sub: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	return &Doorbell{Main: url, Sub: strings.TrimSuffix(url, "/cam") + "/sub", Heard: ch, h: h}
}

// ServeRefusingBackChannel is Serve as an older camera that answers a DESCRIBE requiring the
// ONVIF backchannel with 551 Option Not Supported.
func ServeRefusingBackChannel(t testing.TB) string {
	t.Helper()
	return serveTest(t, options{refuse: true})
}

func serveTest(t testing.TB, o options) string {
	t.Helper()
	url, stop, err := serve(FreeAddr(t), 5*time.Millisecond, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	return url
}

// ServeAddr starts the camera on addr (host:port) at the clip's real 10 fps, for a player
// that shows it (a browser's jitter buffer needs frames on time): its rtsp:// URL and stop.
func ServeAddr(addr string) (url string, stop func(), err error) {
	return serve(addr, time.Second/10, options{})
}

// ServeSpeakerAddr is ServeAddr with ServeSpeaker's speaker.
func ServeSpeakerAddr(addr string) (url string, heard <-chan []byte, stop func(), err error) {
	ch := make(chan []byte, 1024)
	url, stop, err = serve(addr, time.Second/10, options{speaker: ch})
	return url, ch, stop, err
}

func serve(addr string, pace time.Duration, o options) (string, func(), error) {
	url, _, stop, err := serveHandler(addr, pace, o)
	return url, stop, err
}

func serveHandler(addr string, pace time.Duration, o options) (string, *handler, func(), error) {
	var audioEnc *rtpmpeg4audio.Encoder
	sps, pps, aus, err := accessUnits()
	if err != nil {
		return "", nil, nil, err
	}
	sound, err := Tone()
	if err != nil {
		return "", nil, nil, err
	}
	forma := &format.H264{PayloadTyp: 96, PacketizationMode: 1, SPS: sps, PPS: pps}
	media := &description.Media{Type: description.MediaTypeVideo, Formats: []format.Format{forma}}
	aacForma := &format.MPEG4Audio{PayloadTyp: 97, SizeLength: 13, IndexLength: 3, IndexDeltaLength: 3,
		Config: &mpeg4audio.AudioSpecificConfig{Type: mpeg4audio.ObjectTypeAACLC, SampleRate: toneRate, ChannelConfig: 1}}
	audioMedia := &description.Media{Type: description.MediaTypeAudio, Formats: []format.Format{aacForma}}
	medias := []*description.Media{media, audioMedia}
	if o.speaker != nil {
		medias = append(medias, &description.Media{Type: description.MediaTypeAudio, IsBackChannel: true,
			Formats: []format.Format{&format.G711{PayloadTyp: 0, MULaw: true, SampleRate: 8000, ChannelCount: 1}}})
	}
	h := &handler{opts: o, talk: map[*gortsplib.ServerSession]bool{}}
	srv := &gortsplib.Server{Handler: h, RTSPAddress: addr}
	h.stream = &gortsplib.ServerStream{Server: srv, Desc: &description.Session{Medias: medias}}
	if err := srv.Start(); err != nil {
		return "", nil, nil, err
	}
	if err := h.stream.Initialize(); err != nil {
		srv.Close()
		return "", nil, nil, err
	}
	subMedia := &description.Media{Type: description.MediaTypeVideo, Formats: []format.Format{forma}}
	if o.sub {
		h.sub = &gortsplib.ServerStream{Server: srv, Desc: &description.Session{Medias: []*description.Media{subMedia}}}
		if err := h.sub.Initialize(); err != nil {
			h.stream.Close()
			srv.Close()
			return "", nil, nil, err
		}
	}
	enc, err := forma.CreateEncoder()
	if err == nil {
		var aenc *rtpmpeg4audio.Encoder
		if aenc, err = aacForma.CreateEncoder(); err == nil {
			audioEnc = aenc
		}
	}
	if err != nil {
		h.stream.Close()
		srv.Close()
		return "", nil, nil, err
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(pace)
		defer tick.Stop()
		var pts, apts uint32
		var ai int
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
				if h.sub != nil {
					c := *p
					_ = h.sub.WritePacketRTP(subMedia, &c)
				}
				_ = h.stream.WritePacketRTP(media, p)
			}
			pts += 90000 / 10
			for uint64(apts)*90000 < uint64(pts)*toneRate { // the sound keeps up with the video clock
				pkts, err := audioEnc.Encode([][]byte{sound[ai%len(sound)]})
				if err != nil {
					return
				}
				for _, p := range pkts {
					p.Timestamp = apts
					_ = h.stream.WritePacketRTP(audioMedia, p)
				}
				ai++
				apts += 1024
			}
		}
	}()
	var once sync.Once
	return "rtsp://" + addr + "/cam", h, func() {
		once.Do(func() {
			close(stop)
			<-done
			if h.sub != nil {
				h.sub.Close()
			}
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

// WebRTCProvider is a WebRTC-only camera's cloud (the Nest SDM's role): it checks the offer
// against Google's rules, answers it, and sends the test clip's H.264.
func WebRTCProvider(t testing.TB) func(offerSDP string) (string, error) {
	t.Helper()
	sps, pps, aus := AccessUnits(t)
	return func(offer string) (string, error) {
		kinds := regexp.MustCompile(`(?m)^m=(\w+)`).FindAllStringSubmatch(offer, -1)
		var order []string
		for _, k := range kinds {
			order = append(order, k[1])
		}
		if strings.Join(order, ",") != "audio,video,application" {
			t.Errorf("m-lines %v, Nest wants audio,video,application", order)
		}
		audio := offer[strings.Index(offer, "m=audio"):strings.Index(offer, "m=video")]
		if !strings.Contains(audio, "a=recvonly") || !strings.Contains(strings.ToLower(audio), "opus") {
			t.Errorf("audio section must be recvonly Opus:\n%s", audio)
		}
		pc, err := NewPeerConnection(webrtc.Configuration{})
		if err != nil {
			return "", err
		}
		t.Cleanup(func() { pc.Close() })
		track, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264}, "video", "nest")
		if err != nil {
			return "", err
		}
		if _, err := pc.AddTrack(track); err != nil {
			return "", err
		}
		if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
			return "", err
		}
		ans, err := pc.CreateAnswer(nil)
		if err != nil {
			return "", err
		}
		g := webrtc.GatheringCompletePromise(pc)
		if err := pc.SetLocalDescription(ans); err != nil {
			return "", err
		}
		<-g
		stop := make(chan struct{})
		done := make(chan struct{})
		t.Cleanup(func() { close(stop); <-done })
		go func() {
			defer close(done)
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				case <-time.After(5 * time.Millisecond): // pacing only
				}
				au := aus[i%len(aus)]
				if isKeyframe(au) {
					au = append([][]byte{sps, pps}, au...)
				}
				_ = track.WriteSample(media.Sample{Data: joinAnnexB(au), Duration: 100 * time.Millisecond})
			}
		}()
		return pc.LocalDescription().SDP, nil
	}
}

func isKeyframe(au [][]byte) bool {
	for _, n := range au {
		if len(n) > 0 && n[0]&0x1f == 5 {
			return true
		}
	}
	return false
}

func joinAnnexB(au [][]byte) []byte {
	var b bytes.Buffer
	for _, n := range au {
		b.Write([]byte{0, 0, 0, 1})
		b.Write(n)
	}
	return b.Bytes()
}

// TURN serves a TURN server on loopback until the test ends (camera-webrtc D3) and returns its
// turn: URL and long-term credentials.
func TURN(t *testing.T) (url, username, password string) {
	t.Helper()
	const user, pass, realm = "jarvis", "door", "test"
	key := turn.GenerateAuthKey(user, realm, pass)
	return serveTURN(t, realm, func(ra *turn.RequestAttributes) (string, []byte, bool) {
		return ra.Username, key, ra.Username == user
	}), user, pass
}

// TURNWithSecret is a TURN server that takes only TURN REST logins minted with secret.
func TURNWithSecret(t *testing.T, secret string) (url string) {
	t.Helper()
	return serveTURN(t, "test", turn.LongTermTURNRESTAuthHandler(secret, nil))
}

func serveTURN(t *testing.T, realm string, auth turn.AuthHandler) string {
	t.Helper()
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := turn.NewServer(turn.ServerConfig{
		Realm:       realm,
		AuthHandler: auth,
		PacketConnConfigs: []turn.PacketConnConfig{{PacketConn: udp,
			RelayAddressGenerator: &turn.RelayAddressGeneratorStatic{RelayAddress: net.ParseIP("127.0.0.1"), Address: "127.0.0.1"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	return "turn:" + udp.LocalAddr().String() + "?transport=udp"
}

// The test camera's sound: a ToneHz sine, mono AAC-LC at toneRate, like a Reolink's microphone.
const (
	ToneHz   = 1000
	toneRate = 48000
)

var tone = sync.OnceValues(func() ([][]byte, error) {
	const frames = 47 // about a second, looped
	pcm := make([]byte, 2*1024*frames)
	for i := range 1024 * frames {
		v := int16(8000 * math.Sin(2*math.Pi*ToneHz*float64(i)/toneRate))
		binary.LittleEndian.PutUint16(pcm[2*i:], uint16(v))
	}
	var adts bytes.Buffer
	if err := aacpcm.EncodeInterleaved(&adts, aacpcm.Config{SampleRate: toneRate, BitDepth: 16, Channels: 1}, pcm); err != nil {
		return nil, err
	}
	var pkts mpeg4audio.ADTSPackets
	if err := pkts.Unmarshal(adts.Bytes()); err != nil {
		return nil, err
	}
	aus := make([][]byte, len(pkts))
	for i, p := range pkts {
		aus[i] = p.AU
	}
	return aus, nil
})

// Tone is the test camera's sound as raw AAC access units (1024 samples each).
func Tone() ([][]byte, error) { return tone() }

// NewPeerConnection is webrtc.NewPeerConnection with loopback candidates, so a test peer
// connects in a network namespace with only lo (the build sandbox).
func NewPeerConnection(cfg webrtc.Configuration) (*webrtc.PeerConnection, error) {
	var se webrtc.SettingEngine
	se.SetIncludeLoopbackCandidate(true)
	return webrtc.NewAPI(webrtc.WithSettingEngine(se)).NewPeerConnection(cfg)
}
