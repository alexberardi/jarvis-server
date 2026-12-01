package camera

import (
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/bluenviron/gohlslib/v2"
	"github.com/bluenviron/gohlslib/v2/pkg/codecs"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	pcodecs "github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media/samplebuilder"
)

// Answerer sends jarvisd's SDP offer to the camera's provider (through its node's device
// package, SDK get_webrtc_stream) and returns the provider's answer.
type Answerer func(offerSDP string) (answerSDP string, err error)

// StartLiveWebRTC is StartLive for a camera that only streams over WebRTC (docs/cc/camera-webrtc.md
// W5; the user's Nest doorbell): jarvisd is the WebRTC client. The offer follows Google's rules
// for Nest (D7): m-lines audio, video, application in that order, audio receive-only (Opus), video
// receive-only (H.264). The received H.264 feeds HLS (video only) and every WebRTC viewer, like
// an RTSP camera's.
func StartLiveWebRTC(answer Answerer, idleAfter time.Duration, log *slog.Logger, onEnd func()) (*Live, error) {
	me := &webrtc.MediaEngine{}
	if err := me.RegisterDefaultCodecs(); err != nil {
		return nil, err
	}
	pc, err := webrtc.NewAPI(webrtc.WithMediaEngine(me)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*Live, error) {
		_ = pc.Close()
		return nil, err
	}
	recv := webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, recv); err != nil {
		return fail(err)
	}
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, recv); err != nil {
		return fail(err)
	}
	if _, err := pc.CreateDataChannel("dataSendChannel", nil); err != nil { // the application m-line
		return fail(err)
	}

	videoTrack := &gohlslib.Track{Codec: &codecs.H264{}, ClockRate: 90000}
	l := &Live{closeSrc: func() { _ = pc.Close() }, onEnd: onEnd, touchAfter: idleAfter, videoHLS: videoTrack,
		clockRate: 90000}
	l.mux = &gohlslib.Muxer{Variant: gohlslib.MuxerVariantMPEGTS, Tracks: []*gohlslib.Track{videoTrack},
		SegmentMinDuration: time.Second}
	if err := l.mux.Start(); err != nil {
		return fail(fmt.Errorf("camera: hls: %w", err))
	}

	pc.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		if tr.Kind() != webrtc.RTPCodecTypeVideo {
			// shortcut: the audio (Opus) is read and dropped until talk-back and audio land
			// (camera-webrtc W6/W7); forward it to viewers then.
			for {
				if _, _, err := tr.ReadRTP(); err != nil {
					return
				}
			}
		}
		l.receiveH264(tr, log)
	})
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		if s == webrtc.PeerConnectionStateFailed || s == webrtc.PeerConnectionStateClosed {
			go l.Close()
		}
	})

	offer, err := pc.CreateOffer(nil)
	if err != nil {
		l.mux.Close()
		return fail(err)
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		l.mux.Close()
		return fail(err)
	}
	<-gathered
	answerSDP, err := answer(pc.LocalDescription().SDP)
	if err != nil {
		l.mux.Close()
		return fail(err)
	}
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answerSDP}); err != nil {
		l.mux.Close()
		return fail(fmt.Errorf("camera: the provider's answer: %w", err))
	}
	l.mu.Lock()
	l.idle = time.AfterFunc(idleAfter, l.idleClose)
	l.mu.Unlock()
	return l, nil
}

// receiveH264 turns the provider's H.264 RTP into access units for HLS and the viewers.
func (l *Live) receiveH264(tr *webrtc.TrackRemote, log *slog.Logger) {
	sb := samplebuilder.New(256, &pcodecs.H264Packet{}, tr.Codec().ClockRate)
	var params paramSets
	var first uint32
	var started bool
	for {
		pkt, _, err := tr.ReadRTP()
		if err != nil {
			if !errors.Is(err, errClosed) && !l.isClosed() {
				log.Debug("camera: webrtc source ended", "err", err)
			}
			return
		}
		sb.Push(pkt)
		for s := sb.Pop(); s != nil; s = sb.Pop() {
			var au h264.AnnexB
			if err := au.Unmarshal(s.Data); err != nil || len(au) == 0 {
				continue
			}
			if !started {
				first, started = s.PacketTimestamp, true
			}
			l.deliver(params.withParams(au), int64(s.PacketTimestamp-first), time.Now(), log)
		}
	}
}
