// Package camera connects jarvisd to a household's cameras (docs/cc/camera-link.md). Nothing here
// runs until someone asks for it: a Live exists while a member watches or porch feed watches.
package camera

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path"
	"sync"
	"time"

	"github.com/bluenviron/gohlslib/v2"
	"github.com/bluenviron/gohlslib/v2/pkg/codecs"
	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtph264"
	"github.com/pion/rtp"
)

// PlaylistName is the playlist the mobile app asks for (jarvis-node-mobile cameraApi.ts);
// it is served as the muxer's own index.m3u8.
const PlaylistName = "stream.m3u8"

// Live is one camera's RTSP stream repackaged as HLS (MPEG-TS segments, no transcoding) for as
// long as someone is watching. H.264 video is required; AAC audio is passed through when the
// camera sends it.
type Live struct {
	client   *gortsplib.Client // the RTSP source, or nil
	closeSrc func()            // closes the source (RTSP client or WebRTC session)
	mux      *gohlslib.Muxer
	videoHLS *gohlslib.Track

	// muxMu serializes writes to mux with its Close: the camera's receive goroutines may still
	// be writing a frame when the stream closes, and the muxer isn't safe for both at once.
	muxMu     sync.Mutex
	muxClosed bool

	mu         sync.Mutex
	idle       *time.Timer
	touchAfter time.Duration
	closed     bool
	onEnd      func()
	viewers    int               // WebRTC peers holding the stream open (Hold)
	sinks      map[int]VideoSink // video subscribers (WebRTC peers)
	audioSinks map[int]AudioSink // sound subscribers (WebRTC peers)
	nextSink   int
	aac        *aacDecoder // the camera's AAC, decoded for the audio sinks; nil: no sound
	speaker    *speaker    // the camera's ONVIF backchannel; nil: no talk-back
	url        *base.URL   // the RTSP stream's (the speaker dials it); nil for WebRTC sources
	now        func() time.Time
	clockRate  int           // the video's RTP clock, for sample durations
	done       chan struct{} // closed by Close (Done); nil until asked for
	lastHLS    time.Time     // the latest HLS request (CloseIfUnwatched)

	// gop is the video since the latest keyframe, for a sink that wants to start at once
	// (AddVideoSinkFromKeyframe); empty until a keyframe, and after outgrowing MaxGOP.
	gop      []gopAU
	gopBytes int
}

type gopAU struct {
	au  [][]byte
	pts int64
}

// MaxGOP caps the access units kept since the latest keyframe (8 s at 15 fps); a longer GOP
// isn't replayed. porch.Decoder's queue holds this many.
const (
	MaxGOP      = 120
	maxGOPBytes = 16 << 20
)

// VideoSink receives each H.264 access unit (SPS/PPS in front of keyframes) and its
// presentation time in the video clock. It runs on the camera's receive goroutine: keep it short.
type VideoSink func(au [][]byte, pts int64)

// AddVideoSink subscribes fn to the video until the returned func is called.
func (l *Live) AddVideoSink(fn VideoSink) (remove func()) { return l.addVideoSink(fn, false) }

// AddVideoSinkFromKeyframe is AddVideoSink, but fn first gets the video since the latest
// keyframe (old timestamps, all at once), so a decoder starts now instead of at the next one.
func (l *Live) AddVideoSinkFromKeyframe(fn VideoSink) (remove func()) {
	return l.addVideoSink(fn, true)
}

func (l *Live) addVideoSink(fn VideoSink, replay bool) (remove func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if replay { // under the lock that deliver holds: the live video follows without a gap
		for _, g := range l.gop {
			fn(g.au, g.pts)
		}
	}
	if l.sinks == nil {
		l.sinks = map[int]VideoSink{}
	}
	id := l.nextSink
	l.nextSink++
	l.sinks[id] = fn
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.sinks, id)
	}
}

// ClockRate is the video's RTP clock rate (90 kHz for H.264).
func (l *Live) ClockRate() int { return l.clockRate }

// Hold keeps the stream open while a WebRTC peer watches, whatever the HLS idle timer says;
// the returned func lets go (once).
func (l *Live) Hold() (release func()) {
	l.mu.Lock()
	l.viewers++
	l.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			l.viewers--
			if l.viewers == 0 && !l.closed && l.idle != nil {
				l.idle.Reset(l.touchAfter) // the last peer left: idle from now
			}
			l.mu.Unlock()
		})
	}
}

// idleClose is the idle timer: it closes the stream unless a WebRTC peer still holds it.
func (l *Live) idleClose() {
	l.mu.Lock()
	if l.viewers > 0 && !l.closed {
		l.idle.Reset(l.touchAfter)
		l.mu.Unlock()
		return
	}
	l.mu.Unlock()
	l.Close()
}

// StartLive connects to rtspURL and starts muxing. idleAfter closes the stream when no HLS
// request has arrived for that long (the app was killed without stopping it); onEnd runs once
// when the stream ends for any reason.
func StartLive(rtspURL string, idleAfter time.Duration, log *slog.Logger, onEnd func()) (*Live, error) {
	return startLive(rtspURL, idleAfter, log, onEnd, false)
}

// StartVideo is StartLive with the video only: no sound and no speaker (no ONVIF backchannel
// asked for). Porch watch's connection to a camera's sub stream (docs/cc/porch-watch.md).
func StartVideo(rtspURL string, idleAfter time.Duration, log *slog.Logger, onEnd func()) (*Live, error) {
	return startLive(rtspURL, idleAfter, log, onEnd, true)
}

func startLive(rtspURL string, idleAfter time.Duration, log *slog.Logger, onEnd func(), videoOnly bool) (*Live, error) {
	u, err := base.ParseURL(rtspURL)
	if err != nil {
		return nil, fmt.Errorf("camera: bad stream URL: %w", err)
	}
	c, hangUp, desc, err := dial(u, !videoOnly)
	if unreachable(err) { // no camera answered: dialling again would only double the wait
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	if err != nil && !videoOnly { // a camera that refuses ONVIF's backchannel Require (551) still plays
		c, hangUp, desc, err = dial(u, false)
	}
	if err != nil {
		return nil, err
	}
	l := &Live{client: c, closeSrc: hangUp, onEnd: onEnd, touchAfter: idleAfter, now: time.Now, url: u}
	if err := l.setup(desc, log, videoOnly); err != nil {
		hangUp()
		if l.mux != nil {
			l.mux.Close()
		}
		return nil, err
	}
	l.mu.Lock()
	l.idle = time.AfterFunc(idleAfter, l.idleClose)
	l.mu.Unlock()
	go func() {
		err := c.Wait() // returns when the camera drops us or Close is called
		if err != nil && !l.isClosed() {
			log.Info("camera: stream ended", "err", err)
		}
		l.Close()
	}()
	return l, nil
}

// ErrUnreachable is a camera that didn't answer at all: off, unplugged or at another address.
var ErrUnreachable = errors.New("camera: unreachable")

func unreachable(err error) bool {
	var op *net.OpError
	return errors.As(err, &op)
}

// dial connects and describes the stream, asking for the ONVIF backchannel when backChannel;
// hangUp closes the connection (and counts it closed, Conns).
func dial(u *base.URL, backChannel bool) (c *gortsplib.Client, hangUp func(), desc *description.Session, err error) {
	c = &gortsplib.Client{Scheme: u.Scheme, Host: u.Host, RequestBackChannels: backChannel}
	if err := c.Start(); err != nil {
		return nil, nil, nil, fmt.Errorf("camera: connect: %w", err)
	}
	hangUp = conns.opened(u.Host, c.Close)
	desc, _, err = c.Describe(u)
	if err != nil {
		hangUp()
		return nil, nil, nil, fmt.Errorf("camera: describe: %w", err)
	}
	return c, hangUp, desc, nil
}

// conns counts jarvisd's RTSP connections by camera (host:port): a stream's, and its speaker's
// while someone talks. Tests check the peak (Conns): a camera gets no second stream.
var conns = connCount{open: map[string]int{}, peak: map[string]int{}}

type connCount struct {
	mu         sync.Mutex
	open, peak map[string]int
}

// opened counts a connection to host; the returned func closes it with closeFn and uncounts it
// once closeFn has returned.
func (cc *connCount) opened(host string, closeFn func()) func() {
	cc.mu.Lock()
	cc.open[host]++
	cc.peak[host] = max(cc.peak[host], cc.open[host])
	cc.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			closeFn()
			cc.mu.Lock()
			cc.open[host]--
			cc.mu.Unlock()
		})
	}
}

// ForgetConns clears host's counts: a test's fake camera may get a port an earlier one had.
func ForgetConns(host string) {
	conns.mu.Lock()
	defer conns.mu.Unlock()
	delete(conns.open, host)
	delete(conns.peak, host)
}

// Conns is how many RTSP connections jarvisd has open to host (host:port) now, and the most it
// has had open at once.
func Conns(host string) (open, peak int) {
	conns.mu.Lock()
	defer conns.mu.Unlock()
	return conns.open[host], conns.peak[host]
}

func (l *Live) setup(desc *description.Session, log *slog.Logger, videoOnly bool) error {
	var h264 *format.H264
	videoMedia := desc.FindFormat(&h264)
	if videoMedia == nil {
		return errors.New("camera: the stream has no H.264 video (H.265 main streams: use the sub-stream)")
	}
	videoTrack := &gohlslib.Track{Codec: &codecs.H264{SPS: h264.SPS, PPS: h264.PPS}, ClockRate: h264.ClockRate()}
	l.videoHLS = videoTrack
	tracks := []*gohlslib.Track{videoTrack}

	var aac *format.MPEG4Audio
	var audioMedia *description.Media
	if !videoOnly {
		audioMedia = desc.FindFormat(&aac)
	}
	var audioTrack *gohlslib.Track
	if audioMedia != nil && aac.Config != nil {
		audioTrack = &gohlslib.Track{Codec: &codecs.MPEG4Audio{Config: *aac.Config}, ClockRate: aac.ClockRate()}
		tracks = append(tracks, audioTrack)
	}

	l.mux = &gohlslib.Muxer{Variant: gohlslib.MuxerVariantMPEGTS, Tracks: tracks, SegmentMinDuration: time.Second}
	if err := l.mux.Start(); err != nil {
		return fmt.Errorf("camera: hls: %w", err)
	}

	medias := desc.Medias[:0:0]
	medias = append(medias, videoMedia)
	if audioTrack != nil {
		medias = append(medias, audioMedia)
	}
	if m, _ := findSpeaker(desc); m != nil && !videoOnly {
		l.speaker = &speaker{url: l.url} // set up on a connection of its own, while someone talks
	}
	for _, m := range medias {
		if _, err := l.client.Setup(desc.BaseURL, m, 0, 0); err != nil {
			return fmt.Errorf("camera: setup: %w", err)
		}
	}

	videoDec, err := h264.CreateDecoder()
	if err != nil {
		return err
	}
	params := paramSets{sps: h264.SPS, pps: h264.PPS}
	l.clockRate = h264.ClockRate()
	l.client.OnPacketRTP(videoMedia, h264, func(pkt *rtp.Packet) {
		pts, ok := l.client.PacketPTS(videoMedia, pkt)
		if !ok {
			return
		}
		au, err := videoDec.Decode(pkt)
		if err != nil {
			if !errors.Is(err, rtph264.ErrNonStartingPacketAndNoPrevious) && !errors.Is(err, rtph264.ErrMorePacketsNeeded) {
				log.Debug("camera: h264", "err", err)
			}
			return
		}
		au = params.withParams(au)
		ntp, ok := l.client.PacketNTP(videoMedia, pkt)
		if !ok {
			ntp = time.Now()
		}
		l.deliver(au, pts, ntp, log)
	})
	if audioTrack != nil {
		audioDec, err := aac.CreateDecoder()
		if err != nil {
			return err
		}
		if asc, err := aac.Config.Marshal(); err == nil {
			if l.aac, err = newAACDecoder(asc); err != nil {
				log.Info("camera: sound not decodable, HLS only", "err", err) // HE-AAC: go-aac does AAC-LC only
			}
		}
		l.client.OnPacketRTP(audioMedia, aac, func(pkt *rtp.Packet) {
			pts, ok := l.client.PacketPTS(audioMedia, pkt)
			if !ok {
				return
			}
			aus, err := audioDec.Decode(pkt)
			if err != nil {
				return
			}
			ntp, ok := l.client.PacketNTP(audioMedia, pkt)
			if !ok {
				ntp = time.Now()
			}
			l.muxWrite(func() error { return l.mux.WriteMPEG4Audio(audioTrack, ntp, pts, aus) }, "aac", log)
			if l.aac != nil {
				l.deliverAudio(aus, log)
			}
		})
	}
	if _, err := l.client.Play(nil); err != nil {
		return fmt.Errorf("camera: play: %w", err)
	}
	return nil
}

// Handle serves the playlist and segments; file is the last path element of the request.
// Every request keeps the stream alive.
func (l *Live) Handle(w http.ResponseWriter, r *http.Request, file string) {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	l.idle.Reset(l.touchAfter)
	l.lastHLS = time.Now()
	l.mu.Unlock()
	if file == PlaylistName {
		file = "index.m3u8"
	}
	r2 := r.Clone(r.Context())
	r2.URL.Path = "/" + path.Base(file)
	l.mux.Handle(w, r2)
}

// Close stops the stream. Safe to call more than once and from any goroutine.
func (l *Live) Close() {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return
	}
	l.closed = true
	if l.idle != nil {
		l.idle.Stop()
	}
	if l.done != nil {
		close(l.done)
	}
	l.mu.Unlock()
	if l.speaker != nil {
		l.speaker.close()
	}
	l.closeSrc()
	l.muxMu.Lock()
	l.muxClosed = true
	l.mux.Close()
	l.muxMu.Unlock()
	if l.onEnd != nil {
		l.onEnd()
	}
}

// Done is closed when the stream ends.
func (l *Live) Done() <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.done == nil {
		l.done = make(chan struct{})
		if l.closed {
			close(l.done)
		}
	}
	return l.done
}

// hlsRecent is how recently an HLS request keeps the stream watched (CloseIfUnwatched); players
// ask every segment (about a second).
const hlsRecent = 10 * time.Second

// CloseIfUnwatched closes the stream unless a WebRTC peer holds it or an HLS player asked for it
// within hlsRecent: a porch session's end on a watched camera, which takes the camera back
// (docs/cc/porch-watch.md). It reports whether it closed the stream.
func (l *Live) CloseIfUnwatched() bool {
	l.mu.Lock()
	watched := l.viewers > 0 || (!l.lastHLS.IsZero() && time.Since(l.lastHLS) < hlsRecent)
	l.mu.Unlock()
	if watched {
		return false
	}
	l.Close()
	return true
}

func (l *Live) isClosed() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closed
}

// paramSets keeps the latest H.264 SPS/PPS: from the SDP at first, then from the stream.
// Cameras that only announce them in the SDP (ffmpeg, some IP cameras) send keyframes without
// them, and the HLS muxer cannot start a segment without them.
type paramSets struct{ sps, pps []byte }

const (
	nalIDR = 5
	nalSPS = 7
	nalPPS = 8
)

// withParams records in-band SPS/PPS and puts the known ones in front of a keyframe that lacks them.
func (p *paramSets) withParams(au [][]byte) [][]byte {
	idr, hasSPS, hasPPS := false, false, false
	for _, nalu := range au {
		if len(nalu) == 0 {
			continue
		}
		switch nalu[0] & 0x1f {
		case nalIDR:
			idr = true
		case nalSPS:
			hasSPS, p.sps = true, nalu
		case nalPPS:
			hasPPS, p.pps = true, nalu
		}
	}
	if !idr || (hasSPS && hasPPS) || p.sps == nil || p.pps == nil {
		return au
	}
	out := make([][]byte, 0, len(au)+2)
	if !hasSPS {
		out = append(out, p.sps)
	}
	if !hasPPS {
		out = append(out, p.pps)
	}
	return append(out, au...)
}

// muxWrite runs one write to the HLS muxer unless it has closed.
func (l *Live) muxWrite(write func() error, kind string, log *slog.Logger) {
	l.muxMu.Lock()
	defer l.muxMu.Unlock()
	if l.muxClosed {
		return
	}
	if err := write(); err != nil {
		log.Debug("camera: mux "+kind, "err", err)
	}
}

// deliver hands one H.264 access unit to HLS and every video subscriber.
func (l *Live) deliver(au [][]byte, pts int64, ntp time.Time, log *slog.Logger) {
	l.muxWrite(func() error { return l.mux.WriteH264(l.videoHLS, ntp, pts, au) }, "h264", log)
	l.mu.Lock()
	l.keepGOP(au, pts)
	for _, sink := range l.sinks {
		sink(au, pts)
	}
	l.mu.Unlock()
}

// keepGOP adds au to the video since the latest keyframe; called with l.mu held. Access units
// are kept as delivered: sinks (the HLS muxer, the porch decoder's queue) already keep them.
func (l *Live) keepGOP(au [][]byte, pts int64) {
	if hasIDR(au) {
		clear(l.gop)
		l.gop, l.gopBytes = l.gop[:0], 0
	} else if len(l.gop) == 0 {
		return // no keyframe since the start or since the cap: nothing would decode
	}
	n := 0
	for _, nalu := range au {
		n += len(nalu)
	}
	if len(l.gop) >= MaxGOP || l.gopBytes+n > maxGOPBytes {
		clear(l.gop)
		l.gop, l.gopBytes = l.gop[:0], 0
		return
	}
	l.gop = append(l.gop, gopAU{au: au, pts: pts})
	l.gopBytes += n
}
