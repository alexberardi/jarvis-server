package cc

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera/cameratest"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/door"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/faces"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
	"github.com/alexberardi/jarvis-server/internal/modules/llm"
	"github.com/alexberardi/jarvis-server/internal/modules/tts"
)

// greetLLM writes "Welcome, <name>." for any greeting request and counts them.
type greetLLM struct {
	mu    sync.Mutex
	calls int
}

func (l *greetLLM) Chat(_ context.Context, req llm.ChatRequest) (*llm.ChatResponse, error) {
	l.mu.Lock()
	l.calls++
	l.mu.Unlock()
	user := *req.Messages[len(req.Messages)-1].Content.Text
	name := strings.SplitN(strings.TrimPrefix(user, "Name: "), ".", 2)[0]
	return &llm.ChatResponse{Content: "Welcome, " + name + "."}, nil
}

func (l *greetLLM) Stream(context.Context, llm.ChatRequest) (<-chan llm.Frame, error) {
	return nil, errors.New("not used")
}

func (l *greetLLM) Embed(context.Context, []string) (llm.Embeddings, error) {
	return llm.Embeddings{}, errors.New("not used")
}

func (l *greetLLM) n() int { l.mu.Lock(); defer l.mu.Unlock(); return l.calls }

// When a session opens, greetings for the household's members and guests are written and spoken
// (TTS) ahead, so a recognised person hears one without waiting for either; each is used once, kept for
// greetFresh, and not written for someone greeted within the backoff.
func TestDoorGreetingsAreWrittenAhead(t *testing.T) {
	tone, model := &toneTTS{}, &greetLLM{}
	se := newSigEnv(t, func(m *Module) { m.TTS = tone; m.LLM = model })
	ctx := context.Background()
	url, heard := cameratest.ServeSpeaker(t)
	lv, err := camera.StartLive(url, time.Minute, se.m.deps.Log, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer lv.Close()
	dev := porchCamera(t, se.env, "hh1")
	for _, k := range []struct {
		kind, person string
		i            int
	}{{"member", "5", 0}, {"member", "5", 1}, {"guest", "g1", 2}} { // the member has two faces
		if _, err := se.m.addFace(ctx, "hh1", k.kind, k.person, testFaceModel, faceSample{emb: faceUnit(k.i)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := se.d.Write.Exec(`INSERT INTO cc_faces_people (id, household_id, name, created_by, created_at)
		VALUES ('g1', 'hh1', 'Dana', 5, ?)`, dbTime(se.clock())); err != nil {
		t.Fatal(err)
	}
	w := &doorWatch{m: se.m, hh: "hh1", dev: dev, model: testFaceModel, live: lv}

	w.prepare(ctx)
	se.wait()
	if n := model.n(); n != 2 {
		t.Fatalf("%d greetings written, want one per person (2)", n)
	}
	nameless := se.m.doorGreeting(ctx, "hh1", "", false) // its time of day follows the household's zone
	if s := tone.texts(); len(s) != 3 || !slices.Contains(s, nameless) {
		t.Fatalf("spoken ahead %q, want both greetings and the nameless one", s)
	}
	w.prepare(ctx) // another session soon after: the ones written are still fresh
	se.wait()
	if n := model.n(); n != 2 {
		t.Fatalf("written again while fresh: %d", n)
	}

	se.m.doorFace(ctx, "hh1", dev, lv, faces.Enrolled{Kind: "guest", PersonID: "g1"}, 0.5, true)
	if s := tone.texts(); len(s) != 3 || !slices.Contains(s, "Welcome, Dana.") || model.n() != 2 {
		t.Fatalf("spoke %q after %d model calls; want the greeting written and spoken ahead", s, model.n())
	}
	select {
	case <-heard: // the speech made ahead reached the speaker
	case <-time.After(5 * time.Second):
		t.Fatal("the greeting made ahead was not played")
	}

	se.advance(greetFresh)
	w.prepare(ctx) // the member's is stale; the guest was just greeted (backoff)
	se.wait()
	if n := model.n(); n != 3 {
		t.Fatalf("%d greetings written, want the member's again only (3)", n)
	}
}

// A member or guest recognised during a session raises doorbell.face once per visit (a new
// event_id each time) for routines; strangers raise nothing. The greeting has a per-person
// backoff.
func TestDoorWatchRaisesDoorbellFaceForKnownPeopleOnly(t *testing.T) {
	se := newSigEnv(t)
	ctx := context.Background()
	dev := porchCamera(t, se.env, "hh1")
	facesOn(t, se.env, "hh1", true)
	for _, k := range []struct {
		kind, person string
		i            int
	}{{"member", "5", 0}, {"guest", "g1", 1}} {
		if _, err := se.m.addFace(ctx, "hh1", k.kind, k.person, testFaceModel, faceSample{emb: faceUnit(k.i)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := se.d.Write.Exec(`INSERT INTO cc_faces_people (id, household_id, name, created_by, created_at)
		VALUES ('g1', 'hh1', 'Dana', 5, ?)`, dbTime(se.clock())); err != nil {
		t.Fatal(err)
	}
	w := &doorWatch{m: se.m, hh: "hh1", dev: dev, model: testFaceModel}
	faceOf := map[int][]faceSample{1: {{emb: faceUnit(0), q: 1}}, 2: {{emb: faceUnit(1), q: 1}}, 3: {{emb: faceUnit(7), q: 1}}, 4: nil,
		5: {{emb: faceUnit(0), q: 1}}} // 5: the member's face on a track not yet confirmed (not in an area)
	confirmed := map[int]bool{1: true, 2: true, 3: true, 4: true}
	w.check(ctx, faceOf, confirmed, porch.Frame{})
	w.check(ctx, faceOf, confirmed, porch.Frame{}) // the same visits again: nothing new
	waitFor(t, func() bool { return countSignals(t, se, doorFaceKind) == 2 })
	if len(w.greeted) != 2 || !w.greeted[1] || !w.greeted[2] { // the stranger (3), the faceless track (4) and the unconfirmed one (5) aren't
		t.Fatalf("recognised visits %v", w.greeted)
	}
	var memberFacts string
	var uid int64
	if err := se.d.Read.QueryRow(`SELECT facts, user_id FROM cc_signals WHERE kind = ? AND subject = 'user:5'`, doorFaceKind).
		Scan(&memberFacts, &uid); err != nil {
		t.Fatal(err)
	}
	if uid != 5 || !strings.Contains(memberFacts, `"person_kind": "member"`) || !strings.Contains(memberFacts, `"event_id"`) {
		t.Fatalf("member signal: user %d facts %s", uid, memberFacts)
	}
	var guestSummary string
	if err := se.d.Read.QueryRow(`SELECT summary FROM cc_signals WHERE kind = ? AND subject = 'guest:g1'`, doorFaceKind).
		Scan(&guestSummary); err != nil || !strings.HasPrefix(guestSummary, "Dana is at ") {
		t.Fatalf("guest summary %q %v", guestSummary, err)
	}
}

func TestGreetingBackoffIsPerPerson(t *testing.T) {
	var g doorGreets
	now := time.Date(2026, 12, 7, 17, 0, 0, 0, time.UTC)
	if !g.due("hh:user:5", now) || g.due("hh:user:5", now.Add(14*time.Minute)) {
		t.Fatal("within the backoff: greeted once")
	}
	if !g.due("hh:guest:g1", now.Add(time.Minute)) {
		t.Fatal("another person is greeted")
	}
	if !g.due("hh:user:5", now.Add(16*time.Minute)) {
		t.Fatal("after the backoff: greeted again")
	}
}

func countSignals(t *testing.T, se *sigEnv, kind string) int {
	t.Helper()
	var n int
	if err := se.d.Read.QueryRow(`SELECT COUNT(*) FROM cc_signals WHERE kind = ?`, kind).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// toneTTS renders any text as half a second of a 440 Hz tone at 24 kHz.
type toneTTS struct {
	mu   sync.Mutex
	said []string
	lead time.Duration // digital silence before the tone, as a real TTS starts
}

func (f *toneTTS) AudioFormat() tts.Format {
	return tts.Format{SampleRate: 24000, Channels: 1, SampleWidth: 2, Provider: "kokoro"}
}

func (f *toneTTS) Speak(_ context.Context, text string) (Speech, error) {
	f.mu.Lock()
	f.said = append(f.said, text)
	f.mu.Unlock()
	quiet := int(f.lead.Seconds()*24000) * 2
	pcm := make([]byte, quiet+24000) // then 12000 samples: 0.5 s
	for i := 0; i < 12000; i++ {
		v := int16(8000 * math.Sin(2*math.Pi*440*float64(i)/24000))
		binary.LittleEndian.PutUint16(pcm[quiet+2*i:], uint16(v))
	}
	return &fakeSpeech{chunks: [][]byte{pcm[:10000], pcm[10000:]}}, nil
}

func (f *toneTTS) texts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.said...)
}

// The greeting reaches a camera's speaker (an RTSP backchannel like the user's Reolink) as
// 8 kHz mu-law, all of it; within the backoff the same person isn't greeted again, and while a
// member holds Talk the greeting doesn't cut in.
func TestDoorGreetingPlaysOnTheCameraSpeaker(t *testing.T) {
	tone := &toneTTS{}
	se := newSigEnv(t, func(m *Module) { m.TTS = tone; m.LLM = nil })
	ctx := context.Background()
	url, heard := cameratest.ServeSpeaker(t)
	lv, err := camera.StartLive(url, time.Minute, se.m.deps.Log, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer lv.Close()
	if !lv.HasSpeaker() {
		t.Fatal("the fake doorbell has no speaker")
	}
	var mu sync.Mutex
	var got []byte
	go func() {
		for p := range heard {
			mu.Lock()
			got = append(got, p...)
			mu.Unlock()
		}
	}()
	received := func() []byte { mu.Lock(); defer mu.Unlock(); return append([]byte(nil), got...) }
	dev := porchCamera(t, se.env, "hh1")
	member := faces.Enrolled{Kind: "member", PersonID: "5"}

	se.m.doorFace(ctx, "hh1", dev, lv, member, 0.5, true)
	want := 4000 + int(door.LeadIn/time.Millisecond)*8 + int(door.Trail/time.Millisecond)*8 // 0.5 s of speech at 8 kHz, plus the lead-in and tail
	waitFor(t, func() bool { return len(received()) >= want })
	if s := tone.texts(); len(s) != 1 || !strings.HasPrefix(s[0], "Hello, ") {
		t.Fatalf("spoken %q", s)
	}
	if a := received(); len(a) != want || len(bytes.Trim(a, "\xff\x7f\xfe\x7e")) == 0 {
		t.Fatalf("%d bytes heard (want %d, not silence)", len(a), want)
	}

	se.m.doorFace(ctx, "hh1", dev, lv, member, 0.5, true) // within the backoff
	if s := tone.texts(); len(s) != 1 {
		t.Fatalf("greeted again within the backoff: %q", s)
	}

	// Another doorbell where a member is holding Talk: the greeting waits its turn (not sent).
	url2, _ := cameratest.ServeSpeaker(t)
	busy, err := camera.StartLive(url2, time.Minute, se.m.deps.Log, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	if !busy.Speak(new(int), []byte{0x10, 0x20, 0x30}) {
		t.Fatal("the member's talk wasn't sent")
	}
	if se.m.speakAtDoor(ctx, busy, "Hello again") {
		t.Fatal("the greeting cut in on a member talking")
	}
}
