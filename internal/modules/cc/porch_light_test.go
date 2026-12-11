package cc

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera/cameratest"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/faces"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
)

// faceLike is a synthetic face with similarity sims[i] to faceUnit(i) for each i, made unit
// length along dimension 100.
func faceLike(sims map[int]float32) faces.Embedding {
	var e faces.Embedding
	var sq float32
	for i, s := range sims {
		e[i] = s
		sq += s * s
	}
	e[100] = float32(math.Sqrt(float64(1 - sq)))
	return e
}

// lightEnv is a household with recognition and People you may know on, a doorbell, and names.
type lightEnv struct {
	*sigEnv
	dev string
}

func newLightEnv(t *testing.T, configure ...func(m *Module)) *lightEnv {
	t.Helper()
	se := newSigEnv(t, append([]func(m *Module){func(m *Module) { m.Names = fakeNames{5: "Alex", 6: "Sam"} }}, configure...)...)
	facesOn(t, se.env, "hh1", true)
	return &lightEnv{sigEnv: se, dev: porchCamera(t, se.env, "hh1")}
}

func (e *lightEnv) face(t *testing.T, kind, person string, emb faces.Embedding, light string) {
	t.Helper()
	if _, err := e.m.addFace(context.Background(), "hh1", kind, person, testFaceModel, faceSample{emb: emb, light: light,
		crop: []byte{0xFF, 0xD8, 0xFF, 0xD9}}); err != nil {
		t.Fatal(err)
	}
}

func (e *lightEnv) guest(t *testing.T, id, name string) {
	t.Helper()
	if _, err := e.d.Write.Exec(`INSERT INTO cc_faces_people (id, household_id, name, created_by, created_at)
		VALUES (?, 'hh1', ?, 5, ?)`, id, name, dbTime(e.clock())); err != nil {
		t.Fatal(err)
	}
}

func (e *lightEnv) visit(t *testing.T, emb faces.Embedding, light string) faceSighting {
	t.Helper()
	who, ok, err := e.m.recordFaces(context.Background(), "hh1", porchEvent(t, e.env, "hh1", e.dev), testFaceModel,
		[]faceSample{{emb: emb, q: 1, light: light, crop: []byte{0xFF, 0xD8, 0xFF, 0xD9}}})
	if err != nil || !ok {
		t.Fatalf("visit: %v %v", ok, err)
	}
	return who
}

func (e *lightEnv) lights(t *testing.T, kind, person string) []string {
	t.Helper()
	q, err := e.d.Read.Query(`SELECT light FROM cc_face_embeddings WHERE kind = ? AND person_id = ? ORDER BY id`, kind, person)
	if err != nil {
		t.Fatal(err)
	}
	out, err := scanStrings(q)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// The 2026-12-07 21:01 walk-up: the member (enrolled in daylight only) comes to the door at
// night and scores 0.46 against a guest saved tonight from one infrared face, and 0.40 against
// their own day faces. The visit is unsure: a greeting without a name, no doorbell.face, nothing
// learned, and the face offered as "Who was this?" with both. "That's me" gives the member their
// first night face, and the same face next time is the member.
func TestNightVisitAmbiguousWithAGuestIsUnsure(t *testing.T) {
	tone, model := &toneTTS{}, &greetLLM{}
	var logBuf safeBuffer
	withEnvExtra(t, envExtra{log: &logBuf})
	e := newLightEnv(t, func(m *Module) { m.TTS = tone; m.LLM = model })
	ctx := context.Background()
	url, _ := cameratest.ServeSpeaker(t)
	lv, err := camera.StartLive(url, time.Minute, e.m.deps.Log, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer lv.Close()
	e.face(t, "member", "5", faceUnit(0), faces.Day) // a phone photo
	e.face(t, "member", "5", faceUnit(1), faces.Day) // a daylight door face
	e.guest(t, "nana", "Nana")
	e.face(t, "guest", "nana", faceUnit(2), faces.Night) // one infrared face
	walkUp := faceLike(map[int]float32{0: 0.40, 2: 0.46})

	w := &doorWatch{m: e.m, hh: "hh1", dev: e.dev, model: testFaceModel, live: lv}
	w.check(ctx, map[int][]faceSample{1: {{emb: walkUp, q: 1, light: faces.Night}}}, map[int]bool{1: true}, porch.Frame{})
	e.wait()
	if !w.greeted[1] {
		t.Fatal("the unsure visit wasn't greeted")
	}
	if s := tone.texts(); len(s) != 1 || !strings.Contains(s[0], "welcome") || strings.Contains(s[0], "Nana") || strings.Contains(s[0], "Alex") {
		t.Fatalf("greeted %q; want one greeting without a name", s)
	}
	if model.n() != 0 {
		t.Fatalf("the model was asked %d times for a nameless greeting", model.n())
	}
	// The 2026-12-08 17:33 walk-up: the next session 24 s later is unsure between the same
	// people the other way round. One nameless greeting is enough.
	again := &doorWatch{m: e.m, hh: "hh1", dev: e.dev, model: testFaceModel, live: lv}
	again.check(ctx, map[int][]faceSample{1: {{emb: faceLike(map[int]float32{0: 0.44, 2: 0.42}), q: 1, light: faces.Night}}}, map[int]bool{1: true}, porch.Frame{})
	e.wait()
	if s := tone.texts(); len(s) != 1 {
		t.Fatalf("greeted %q; want the unsure visitor greeted once", s)
	}
	if n := countSignals(t, e.sigEnv, doorFaceKind); n != 0 {
		t.Fatalf("%d doorbell.face signals for an unsure match", n)
	}
	logs := logBuf.String()
	for _, want := range []string{"porch: face match", "verdict=unsure", "light=night", `winner="guest 0.46"`, `runner_up="member 0.40"`} {
		if !strings.Contains(logs, want) {
			t.Fatalf("the log has no %s:\n%s", want, logs)
		}
	}

	who := e.visit(t, walkUp, faces.Night)
	if who.Kind != "unknown" {
		t.Fatalf("the visit was recorded as %+v; want an entry of People you may know", who)
	}
	if got := learnedOf(t, e.env, "5"); len(got) != 0 {
		t.Fatalf("learned %d faces from an unsure match", len(got))
	}
	list, err := e.m.listStrangers(ctx, "hh1")
	if err != nil || len(list) != 1 {
		t.Fatalf("People you may know: %+v %v", list, err)
	}
	if g := list[0].Guesses; len(g) != 2 || g[0] != (faceGuessName{"guest", "nana", "Nana"}) || g[1] != (faceGuessName{"member", "5", "Alex"}) {
		t.Fatalf("Who was this? %+v; want Nana or Alex", g)
	}

	if err := e.m.claimStranger(ctx, "hh1", list[0].ID, 5, 5); err != nil { // "That's me"
		t.Fatal(err)
	}
	if l := e.lights(t, "member", "5"); len(l) != 3 || l[2] != faces.Night {
		t.Fatalf("the member's faces' light: %v; want their first night face", l)
	}

	w = &doorWatch{m: e.m, hh: "hh1", dev: e.dev, model: testFaceModel}
	w.check(ctx, map[int][]faceSample{1: {{emb: walkUp, q: 1, light: faces.Night}}}, map[int]bool{1: true}, porch.Frame{})
	waitFor(t, func() bool { return countSignals(t, e.sigEnv, doorFaceKind) == 1 })
	var subject string
	if err := e.d.Read.QueryRow(`SELECT subject FROM cc_signals WHERE kind = ?`, doorFaceKind).Scan(&subject); err != nil || subject != "user:5" {
		t.Fatalf("doorbell.face for %q %v; want the member", subject, err)
	}
	if who := e.visit(t, walkUp, faces.Night); who.Kind != "member" || who.PersonID != "5" {
		t.Fatalf("next time: %+v; want the member", who)
	}
	if l := e.lights(t, "member", "5"); len(l) != 4 || l[3] != faces.Night {
		t.Fatalf("the learned face's light: %v", l)
	}
}

// Two members or guests within faceMargin of each other are unsure, whatever the light; clear of
// it, the best is named as before.
func TestFaceMarginMakesUnsure(t *testing.T) {
	e := newLightEnv(t)
	e.face(t, "member", "5", faceUnit(0), faces.Day)
	e.face(t, "member", "6", faceUnit(1), faces.Day)
	near := faceLike(map[int]float32{0: 0.55, 1: 0.49})
	if v := matchFaces(e.known(t), []faceSample{{emb: near}}); !v.unsure() || v.named() {
		t.Fatalf("0.55 and 0.49: %+v; want unsure", v)
	}
	if who := e.visit(t, near, faces.Day); who.Kind != "unknown" {
		t.Fatalf("recorded %+v", who)
	}
	clear := faceLike(map[int]float32{0: 0.55, 1: 0.46})
	v := matchFaces(e.known(t), []faceSample{{emb: clear}})
	if b, _ := v.best(); !v.named() || b.PersonID != "5" {
		t.Fatalf("0.55 and 0.46: %+v; want member 5 named", v)
	}
	// A runner-up under faces.SameFace still counts when it's this close (21:01 with the
	// member's night score under the cutoff), and is offered as a guess.
	if v := matchFaces(e.known(t), []faceSample{{emb: faceLike(map[int]float32{0: 0.40, 1: 0.35})}}); v.named() || !v.unsure() || len(v.guesses()) != 2 {
		t.Fatalf("0.40 and 0.35 (runner-up under the cutoff): %+v; want unsure with both guesses", v)
	}
	// Far behind, it doesn't.
	if v := matchFaces(e.known(t), []faceSample{{emb: faceLike(map[int]float32{0: 0.50, 1: 0.30})}}); !v.named() {
		t.Fatalf("0.50 and 0.30: %+v; want named", v)
	}
	// Nor does a stranger's group: a member or guest still beats it (faces.Better).
	if who := e.visit(t, faceLike(map[int]float32{0: 0.60, 30: 0.58}), faces.Day); who.Kind != "member" {
		t.Fatalf("beside a stranger: %+v", who)
	}
}

// A person is only named from a face in the visit's light: a guest with day faces only seen at
// night is unsure, however close; in daylight the same face is named (the day path unchanged).
func TestSameLightRequired(t *testing.T) {
	e := newLightEnv(t)
	e.guest(t, "g1", "Dana")
	e.face(t, "guest", "g1", faceUnit(0), faces.Day)
	face := faceLike(map[int]float32{0: 0.9})
	if who := e.visit(t, face, faces.Night); who.Kind != "unknown" {
		t.Fatalf("night: %+v; want unsure", who)
	}
	if who := e.visit(t, face, faces.Day); who.Kind != "guest" || who.PersonID != "g1" {
		t.Fatalf("day: %+v; want the guest", who)
	}
	if who := e.visit(t, face, ""); who.Kind != "guest" {
		t.Fatalf("a sample with no light is day: %+v", who)
	}
	list, err := e.m.listStrangers(context.Background(), "hh1")
	if err != nil || len(list) != 1 || len(list[0].Guesses) != 1 || list[0].Guesses[0].Name != "Dana" {
		t.Fatalf("Who was this? %+v %v", list, err)
	}
	// Saved as a guest, the unsure face stays a night face: the guest is named at night now.
	if _, err := e.m.saveStranger(context.Background(), "hh1", list[0].ID, "Dana's twin", 5); err != nil {
		t.Fatal(err)
	}
	if who := e.visit(t, face, faces.Night); who.Kind != "guest" || who.PersonID == "g1" {
		t.Fatalf("night after saving: %+v; want the new guest", who)
	}
}

// With People you may know off, an unsure face is kept nowhere and nothing is learned.
func TestUnsureWithStrangersOffKeepsNothing(t *testing.T) {
	e := newLightEnv(t)
	facesOn(t, e.env, "hh1", false)
	e.face(t, "member", "5", faceUnit(0), faces.Day)
	if _, ok, err := e.m.recordFaces(context.Background(), "hh1", porchEvent(t, e.env, "hh1", e.dev), testFaceModel,
		[]faceSample{{emb: faceUnit(0), light: faces.Night}}); ok || err != nil {
		t.Fatalf("recorded %v %v", ok, err)
	}
	if n := countFaces(t, e.env, "unknown"); n != 0 || len(learnedOf(t, e.env, "5")) != 0 {
		t.Fatalf("kept %d faces", n)
	}
}

func (e *lightEnv) known(t *testing.T) []faces.Enrolled {
	t.Helper()
	k, err := e.m.knownFaces(context.Background(), "hh1", testFaceModel, true)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// cropJPEG is a 32×32 JPEG, grey or in colour.
func cropJPEG(t *testing.T, grey bool) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			v := uint8(60 + 4*x)
			c := color.RGBA{v, v, v, 255}
			if !grey {
				c = color.RGBA{v + 40, v + 10, v, 255}
			}
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// Faces stored before the light migration are tagged when jarvisd starts: a guest's or a
// stranger's from its crop, and day without a readable crop (members never have one).
func TestBackfillFaceLight(t *testing.T) {
	e := newLightEnv(t)
	ctx := context.Background()
	add := func(kind, person string, crop []byte) int64 {
		id, err := e.m.addFace(ctx, "hh1", kind, person, testFaceModel, faceSample{emb: faceUnit(0), crop: crop})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	night := add("unknown", "grp", cropJPEG(t, true))
	day := add("guest", "g1", cropJPEG(t, false))
	member := add("member", "5", nil)
	broken := add("unknown", "grp2", []byte("not a jpeg"))
	if _, err := e.d.Write.Exec(`UPDATE cc_face_embeddings SET light = NULL`); err != nil {
		t.Fatal(err)
	}
	if err := e.m.backfillFaceLight(ctx); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]string{night: faces.Night, day: faces.Day, member: faces.Day, broken: faces.Day} {
		var got string
		if err := e.d.Read.QueryRow(`SELECT light FROM cc_face_embeddings WHERE id = ?`, id).Scan(&got); err != nil || got != want {
			t.Errorf("face %d: %q %v, want %s", id, got, err, want)
		}
	}
}

// The nameless greeting fits the time of day without a name; "good night" is a goodbye.
func TestNamelessDoorGreeting(t *testing.T) {
	e := newLightEnv(t, func(m *Module) { m.LLM = &greetLLM{} })
	for _, c := range []struct {
		hour int
		want string
	}{{9, "Good morning, welcome."}, {14, "Good afternoon, welcome."}, {21, "Good evening, welcome."}, {2, "Hello, welcome."}} {
		now := time.Date(2026, 12, 7, c.hour, 1, 0, 0, time.Local)
		e.m.now = func() time.Time { return now }
		if got := e.m.doorGreeting(context.Background(), "hh1", "", false); got != c.want {
			t.Errorf("%02d:01: %q, want %q", c.hour, got, c.want)
		}
	}
}

// A person with fewer than thinFaces faces in the visit's light is named only at thinFloor or
// more: 21:01 with the member's own score far below (0.30) still doesn't name Nana (one night
// face, 0.46). At night that holds however many faces they have (2026-12-09 17:16: the user's
// wife matched him at 0.43); by day three faces are enough.
func TestThinEvidenceIsUnsure(t *testing.T) {
	e := newLightEnv(t)
	e.face(t, "member", "5", faceUnit(0), faces.Day)
	e.face(t, "guest", "nana", faceUnit(2), faces.Night)
	walkUp := faceLike(map[int]float32{0: 0.30, 2: 0.46})
	v := matchFaces(e.known(t), []faceSample{{emb: walkUp, light: faces.Night}})
	if v.named() || !v.unsure() {
		t.Fatalf("one night face at 0.46: %+v; want unsure", v)
	}
	if v := matchFaces(e.known(t), []faceSample{{emb: faceLike(map[int]float32{2: 0.52}), light: faces.Night}}); !v.named() {
		t.Fatalf("one night face at 0.52: %+v; want named", v)
	}
	e.face(t, "guest", "nana", faceUnit(2), faces.Night)
	e.face(t, "guest", "nana", faceUnit(2), faces.Night)
	if v := matchFaces(e.known(t), []faceSample{{emb: walkUp, light: faces.Night}}); v.named() {
		t.Fatalf("three night faces at 0.46: %+v; want unsure", v)
	}
	if v := matchFaces(e.known(t), []faceSample{{emb: faceLike(map[int]float32{2: 0.55}), light: faces.Night}}); !v.named() {
		t.Fatalf("three night faces at 0.55: %+v; want named", v)
	}
	e.face(t, "guest", "nana", faceUnit(2), faces.Day)
	e.face(t, "guest", "nana", faceUnit(2), faces.Day)
	e.face(t, "guest", "nana", faceUnit(2), faces.Day)
	if v := matchFaces(e.known(t), []faceSample{{emb: faceLike(map[int]float32{2: 0.46}), light: faces.Day}}); !v.named() {
		t.Fatalf("three day faces at 0.46 by day: %+v; want named", v)
	}
}
