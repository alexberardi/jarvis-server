package camera

import (
	"bytes"
	"log/slog"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera/cameratest"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/phone/live"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

// talker is a WHEP client that receives video and offers its microphone (sendrecv audio), as
// the app does (D2: the talk-back track is in the first offer).
func talker(t *testing.T, lv *Live) (mic *webrtc.TrackLocalStaticSample, answer string, connected <-chan struct{}, door <-chan []int16) {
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
	mic, err = webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypePCMU, ClockRate: 8000}, "mic", "member")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pc.AddTransceiverFromTrack(mic, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionSendrecv}); err != nil {
		t.Fatal(err)
	}
	sound := make(chan []int16, 4096)
	pc.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		for tr.Kind() == webrtc.RTPCodecTypeAudio {
			pkt, _, err := tr.ReadRTP()
			if err != nil {
				return
			}
			select {
			case sound <- live.MulawDecode(pkt.Payload):
			default:
			}
		}
	})
	up := make(chan struct{})
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		if s == webrtc.PeerConnectionStateConnected {
			close(up)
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
	p, answer, err := Answer(lv, pc.LocalDescription().SDP, nil, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
		t.Fatal(err)
	}
	return mic, answer, up, sound
}

// loudness is the RMS of the next n samples of the door's sound.
func loudness(t *testing.T, door <-chan []int16, n int) float64 {
	t.Helper()
	var sum float64
	got := 0
	for got < n {
		select {
		case pcm := <-door:
			for _, v := range pcm {
				sum += float64(v) * float64(v)
			}
			got += len(pcm)
		case <-time.After(20 * time.Second):
			t.Fatal("no door sound")
		}
	}
	return math.Sqrt(sum / float64(got))
}

// drain empties what arrived so far.
func drain(c <-chan []int16) {
	for {
		select {
		case <-c:
		default:
			return
		}
	}
}

// audioDirection is the direction attribute of the answer's audio m-section.
func audioDirection(sdp string) string {
	sec := sdp[strings.Index(sdp, "m=audio"):]
	if i := strings.Index(sec[1:], "\nm="); i >= 0 {
		sec = sec[:i+1]
	}
	for _, d := range []string{"sendrecv", "sendonly", "recvonly", "inactive"} {
		if strings.Contains(sec, "a="+d) {
			return d
		}
	}
	return ""
}

// toneULaw is n samples of a hz sine at 8 kHz, mu-law.
func toneULaw(hz float64, from, n int) []byte {
	pcm := make([]int16, n)
	for i := range pcm {
		pcm[i] = int16(6000 * math.Sin(2*math.Pi*hz*float64(from+i)/8000))
	}
	return live.MulawEncode(pcm)
}

// W6 (D4, D6): what the member says reaches the camera's speaker unchanged, PCMU over the
// ONVIF backchannel; the answer offers talk (sendrecv) because the camera has a speaker.
func TestMemberTalksThroughTheCamera(t *testing.T) {
	url, heard := cameratest.ServeSpeaker(t)
	lv, err := StartLive(url, time.Minute, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lv.Close)
	if !lv.HasSpeaker() || !lv.HasAudio() {
		t.Fatalf("speaker %v, audio %v", lv.HasSpeaker(), lv.HasAudio())
	}
	mic, answer, up, door := talker(t, lv)
	if d := audioDirection(answer); d != "sendrecv" {
		t.Fatalf("audio %q, want sendrecv (listen and talk)", d)
	}
	select {
	case <-up:
	case <-time.After(20 * time.Second):
		t.Fatal("not connected")
	}
	quiet := loudness(t, door, 4000) // the door's tone, before the member talks
	stop := make(chan struct{})
	defer close(stop)
	go func() { // hold to talk: 20 ms frames of a 440 Hz tone
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for at := 0; ; at += 160 {
			select {
			case <-stop:
				return
			case <-tick.C:
			}
			_ = mic.WriteSample(media.Sample{Data: toneULaw(440, at, 160), Duration: 20 * time.Millisecond})
		}
	}()
	var got []byte
	for len(got) < 4000 {
		select {
		case p := <-heard:
			got = append(got, p...)
		case <-time.After(20 * time.Second):
			t.Fatalf("the speaker heard %d bytes", len(got))
		}
	}
	if hz := pitch(live.MulawDecode(got), 8000); math.Abs(hz-440) > 20 {
		t.Fatalf("the speaker heard %.0f Hz, want 440", hz)
	}
	// D4: while the member talks, the door's sound to them is ducked.
	drain(door)
	if talking := loudness(t, door, 4000); talking > quiet/2 {
		t.Fatalf("door sound %.0f RMS while talking, %.0f before: not ducked", talking, quiet)
	}
}

// D7: a camera without a speaker answers listen-only, so the app shows no talk button.
func TestNoSpeakerAnswersListenOnly(t *testing.T) {
	lv, err := StartLive(cameratest.Serve(t), time.Minute, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lv.Close)
	_, answer, _, _ := talker(t, lv)
	if lv.HasSpeaker() || audioDirection(answer) != "sendonly" {
		t.Fatalf("speaker %v, audio %q", lv.HasSpeaker(), audioDirection(answer))
	}
}

// A camera that refuses ONVIF's backchannel Require (551) still plays, without talk-back.
func TestCameraRefusingTheBackChannelStillPlays(t *testing.T) {
	lv, err := StartLive(cameratest.ServeRefusingBackChannel(t), time.Minute, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lv.Close)
	if lv.HasSpeaker() || !lv.HasAudio() {
		t.Fatalf("speaker %v, audio %v", lv.HasSpeaker(), lv.HasAudio())
	}
}

// One member talks at a time: the speaker stays with the last talker until talkGap after
// their last packet. A muted track's digital silence is not talk.
func TestOneTalkerAtATime(t *testing.T) {
	url, heard := cameratest.ServeSpeaker(t)
	lv, err := StartLive(url, time.Minute, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lv.Close)
	now := time.Unix(1000, 0)
	lv.now = func() time.Time { return now }
	a, b := new(int), new(int)
	ta, tb := toneULaw(440, 0, 160), toneULaw(880, 0, 160)
	steps := []struct {
		who   any
		ulaw  []byte
		after time.Duration
		ok    bool
	}{
		{a, ta, 0, true},
		{b, tb, 0, false}, // a holds it
		{b, tb, talkGap - time.Millisecond, false},
		{a, ta, 0, true},       // a again, keeps it
		{b, tb, talkGap, true}, // a has been quiet for talkGap
		{a, bytes.Repeat([]byte{0xff}, 160), talkGap, false}, // silence
	}
	var sent [][]byte
	for i, s := range steps {
		now = now.Add(s.after)
		if got := lv.Speak(s.who, s.ulaw); got != s.ok {
			t.Fatalf("step %d: Speak %v, want %v", i, got, s.ok)
		}
		if s.ok {
			sent = append(sent, s.ulaw)
		}
	}
	for i, want := range sent {
		select {
		case got := <-heard:
			if !bytes.Equal(got, want) {
				t.Fatalf("payload %d differs", i)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("payload %d never reached the speaker", i)
		}
	}
}

// The stream's own connection never sets the backchannel up (a D340W skips its outdoor chime
// while one is open): talk opens a connection of its own, which closes talkIdle after the
// last packet and opens again for the next words.
func TestTalkOpensItsOwnConnectionOnlyWhileTalking(t *testing.T) {
	defer func(d time.Duration) { talkIdle = d }(talkIdle)
	talkIdle = 50 * time.Millisecond
	url, heard := cameratest.ServeSpeaker(t)
	lv, err := StartLive(url, time.Minute, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lv.Close)
	host := lv.url.Host
	base, _ := Conns(host) // the stream's connection (and any an earlier test left at this port)
	me := new(int)
	open := func(want int) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			if n, _ := Conns(host); n == base+want {
				return
			}
			if time.Now().After(deadline) {
				n, _ := Conns(host)
				t.Fatalf("%d connections open; want %d", n, base+want)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if !lv.HasSpeaker() {
		t.Fatal("no speaker")
	}
	for round := 0; round < 2; round++ {
		if !lv.Speak(me, toneULaw(440, 0, 160)) {
			t.Fatalf("round %d: Speak refused", round)
		}
		select {
		case <-heard:
		case <-time.After(10 * time.Second):
			t.Fatalf("round %d: never reached the speaker", round)
		}
		open(1) // the talk connection, beside the stream's
		open(0) // closed after talkIdle
	}
	// A conversation keeps it between utterances, and lets it go talkIdle after release.
	release := lv.KeepTalking()
	lv.Speak(me, toneULaw(440, 0, 160))
	<-heard
	open(1)
	time.Sleep(5 * talkIdle) // shortcut: a wall-clock wait for "still open"; ~250 ms
	open(1)
	// A press swaps the held connection for a fresh one, which still plays.
	lv.speaker.mu.Lock()
	before := lv.speaker.conn
	lv.speaker.mu.Unlock()
	lv.Rang()
	lv.speaker.mu.Lock()
	after := lv.speaker.conn
	lv.speaker.mu.Unlock()
	if after == nil || after == before {
		t.Fatalf("Rang kept the connection open through the press: %p -> %p", before, after)
	}
	open(1)
	lv.Speak(me, toneULaw(440, 0, 160))
	<-heard
	release()
	open(0)
	lv.Speak(me, toneULaw(440, 0, 160))
	lv.Close()
	open(-1) // the stream's connection and the talk connection both closed
}
