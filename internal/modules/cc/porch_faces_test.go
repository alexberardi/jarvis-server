package cc

import (
	"context"
	"errors"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/faces"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
	"github.com/alexberardi/jarvis-server/internal/voice/ort"
	"github.com/alexberardi/jarvis-server/internal/voice/sherpa"
)

const testFaceModel = "sface-test.onnx"

func faceUnit(i int) faces.Embedding {
	var e faces.Embedding
	e[i] = 1
	return e
}

func facesOn(t *testing.T, e *env, hh string, strangers bool) {
	t.Helper()
	if _, err := e.d.Write.Exec(`INSERT INTO cc_faces_households (household_id, enabled, strangers, updated_at)
		VALUES (?, 1, ?, ?) ON CONFLICT (household_id) DO UPDATE SET enabled = 1, strangers = excluded.strangers`,
		hh, strangers, dbTime(e.clock())); err != nil {
		t.Fatal(err)
	}
}

func porchEvent(t *testing.T, e *env, hh, dev string) int64 {
	t.Helper()
	person := porch.Box{X0: 300, X1: 340, Y0: 200, Y1: 320, Class: "person", Score: 0.9}
	id, err := e.m.logPorchVisit(context.Background(), hh, dev, porchVisit{Track: porchTrack(t, nil, person, person), W: 640, H: 480,
		Started: e.clock(), Ended: e.clock()})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

type sightingRow struct {
	Kind, Person, Crop string
	Event              int64
}

func sightings(t *testing.T, e *env) []sightingRow {
	t.Helper()
	rows, err := e.d.Read.Query(`SELECT kind, person_id, crop, event_id FROM cc_face_sightings ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []sightingRow
	for rows.Next() {
		var s sightingRow
		if err := rows.Scan(&s.Kind, &s.Person, &s.Crop, &s.Event); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func countFaces(t *testing.T, e *env, kind string) int {
	t.Helper()
	var n int
	if err := e.d.Read.QueryRow(`SELECT COUNT(*) FROM cc_face_embeddings WHERE kind = ?`, kind).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A visit's face is named as the member or guest it matches; a stranger gets a group, and the
// same stranger later joins it; a member's sighting keeps no picture, a guest's and a
// stranger's do. Embeddings from another model never match.
func TestRecordFacesNamesKnownPeopleAndGroupsStrangers(t *testing.T) {
	se := newSigEnv(t)
	ctx := context.Background()
	dev := porchCamera(t, se.env, "hh1")
	facesOn(t, se.env, "hh1", true)
	crop := []byte{0xFF, 0xD8, 0xFF, 0xD9}
	for _, k := range []struct {
		kind, person string
		i            int
	}{{"member", "5", 0}, {"guest", "g1", 1}} {
		if _, err := se.m.addFace(ctx, "hh1", k.kind, k.person, testFaceModel, faceSample{emb: faceUnit(k.i)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := se.m.addFace(ctx, "hh1", "member", "6", "other-model.onnx", faceSample{emb: faceUnit(9)}); err != nil {
		t.Fatal(err)
	}
	see := func(i int) faceSighting {
		t.Helper()
		who, ok, err := se.m.recordFaces(ctx, "hh1", porchEvent(t, se.env, "hh1", dev), testFaceModel,
			[]faceSample{{emb: faceUnit(i), q: 1, crop: crop}})
		if err != nil || !ok {
			t.Fatalf("face %d: %v %v", i, ok, err)
		}
		return who
	}
	if w := see(0); w.Kind != "member" || w.PersonID != "5" {
		t.Fatalf("member: %+v", w)
	}
	if w := see(1); w.Kind != "guest" || w.PersonID != "g1" {
		t.Fatalf("guest: %+v", w)
	}
	first := see(2)
	if first.Kind != "unknown" {
		t.Fatalf("stranger: %+v", first)
	}
	if again := see(2); again.Kind != "unknown" || again.PersonID != first.PersonID {
		t.Fatalf("the same stranger again: %+v, first %+v", again, first)
	}
	if other := see(9); other.Kind != "unknown" || other.PersonID == first.PersonID { // member 6, other model
		t.Fatalf("another stranger: %+v", other)
	}
	s := sightings(t, se.env)
	if len(s) != 5 || s[0].Crop != "" || s[1].Crop == "" || s[2].Crop == "" {
		t.Fatalf("sightings %+v", s)
	}
	if _, _, err := se.m.deps.Blobs.Get(ctx, s[2].Crop); err != nil {
		t.Fatalf("stranger's crop: %v", err)
	}
	if n := countFaces(t, se.env, "unknown"); n != 3 { // the first stranger twice, the second once
		t.Fatalf("%d stranger faces", n)
	}
}

// With People you may know off, a stranger leaves nothing behind, while members are still
// named; with the household's switch off, nothing at all is recorded.
func TestRecordFacesRespectsTheSwitches(t *testing.T) {
	se := newSigEnv(t)
	ctx := context.Background()
	dev := porchCamera(t, se.env, "hh1")
	if _, err := se.m.addFace(ctx, "hh1", "member", "5", testFaceModel, faceSample{emb: faceUnit(0)}); err != nil {
		t.Fatal(err)
	}
	record := func(i int) bool {
		t.Helper()
		_, ok, err := se.m.recordFaces(ctx, "hh1", porchEvent(t, se.env, "hh1", dev), testFaceModel, []faceSample{{emb: faceUnit(i)}})
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if record(0) {
		t.Fatal("recorded with facial recognition off (the default)")
	}
	facesOn(t, se.env, "hh1", false)
	if !record(0) {
		t.Fatal("member not named with People you may know off")
	}
	if record(3) || countFaces(t, se.env, "unknown") != 0 {
		t.Fatal("a stranger was kept with People you may know off")
	}
	if _, err := se.d.Write.Exec(`UPDATE cc_faces_households SET enabled = 0`); err != nil {
		t.Fatal(err)
	}
	if record(0) {
		t.Fatal("recorded after the household's switch went off")
	}
	if n := len(sightings(t, se.env)); n != 1 {
		t.Fatalf("%d sightings", n)
	}
}

// testFacePipeline loads YuNet and SFace from JARVIS_FACE_MODELS, or skips.
func testFacePipeline(t *testing.T) *facePipeline {
	t.Helper()
	dir := os.Getenv("JARVIS_FACE_MODELS")
	if dir == "" {
		t.Skip("no face models (set JARVIS_FACE_MODELS)")
	}
	rt, err := ort.LoadEmbedded(filepath.Join(os.TempDir(), "jarvis-sherpa-test"))
	if errors.Is(err, sherpa.ErrUnsupported) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	d, err := faces.NewDetector(rt, filepath.Join(dir, "face_detection_yunet_2023mar.onnx"))
	if err != nil {
		t.Fatal(err)
	}
	e, err := faces.NewEmbedder(rt, filepath.Join(dir, "face_recognition_sface_2021dec.onnx"))
	if err != nil {
		t.Fatal(err)
	}
	p := &facePipeline{det: d, emb: e, model: testFaceModel}
	t.Cleanup(p.Close)
	return p
}

func fixtureFace(t *testing.T, name string) porch.Frame {
	t.Helper()
	in, err := os.Open(filepath.Join("..", "..", "..", "fixtures", "faces", name))
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	img, err := jpeg.Decode(in)
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	f := porch.Frame{W: b.Dx(), H: b.Dy(), RGB: make([]byte, 0, b.Dx()*b.Dy()*3)}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			f.RGB = append(f.RGB, byte(r>>8), byte(g>>8), byte(bl>>8))
		}
	}
	return f
}

// Enrolled from one portrait, a member is named from a portrait taken years later, found by
// looking inside the person's box as a session does; a different person is a stranger. A
// photo with no face is refused by name and stores nothing; the member's photo leaves no crop.
func TestEnrolledMemberIsNamedOnAVisit(t *testing.T) {
	p := testFacePipeline(t)
	se := newSigEnv(t)
	ctx := context.Background()
	dev := porchCamera(t, se.env, "hh1")
	facesOn(t, se.env, "hh1", true)
	blank := porch.Frame{W: 200, H: 200, RGB: make([]byte, 200*200*3)}
	added, problems, err := se.m.enrolFaces(ctx, p, "hh1", "member", memberFaceID(5), []porch.Frame{fixtureFace(t, "biden-a.jpg"), blank})
	if err != nil || added != 1 || problems[1] != "no face" || len(problems) != 1 {
		t.Fatalf("enrol: %d %v %v", added, problems, err)
	}
	var crop string
	if err := se.d.Read.QueryRow(`SELECT crop FROM cc_face_embeddings WHERE kind = 'member'`).Scan(&crop); err != nil || crop != "" {
		t.Fatalf("member crop %q %v", crop, err)
	}
	visit := func(name string) faceSighting {
		t.Helper()
		f := fixtureFace(t, name)
		person := porch.Track{ID: 1, Class: "person", Box: porch.Box{X0: 0, Y0: 0, X1: float32(f.W), Y1: float32(f.H), Class: "person"}}
		samples := map[int][]faceSample{1: nil}
		p.keepFaces(samples, []porch.Track{person}, f)
		if len(samples[1]) != 1 {
			t.Fatalf("%s: %d faces kept", name, len(samples[1]))
		}
		who, ok, err := se.m.recordFaces(ctx, "hh1", porchEvent(t, se.env, "hh1", dev), p.model, samples[1])
		if err != nil || !ok {
			t.Fatalf("%s: %v %v", name, ok, err)
		}
		t.Logf("%s: %s %s %.3f", name, who.Kind, who.PersonID, who.Similarity)
		return who
	}
	if w := visit("biden-b.jpg"); w.Kind != "member" || w.PersonID != "5" {
		t.Fatalf("the member: %+v", w)
	}
	if w := visit("harris.jpg"); w.Kind != "unknown" {
		t.Fatalf("a stranger: %+v", w)
	}
}

// One sample of a visit closer to a stranger's group and another clearing the threshold for a
// member: the member is named (the user's walk-up went to a hedge's group at 0.42).
func TestRecordFacesPrefersAMemberToAStrangerGroup(t *testing.T) {
	se := newSigEnv(t)
	ctx := context.Background()
	dev := porchCamera(t, se.env, "hh1")
	facesOn(t, se.env, "hh1", true)
	for n := 0; n < thinFaces; n++ { // enrolled from several photos: not thin evidence
		if _, err := se.m.addFace(ctx, "hh1", "member", "1", testFaceModel, faceSample{emb: faceUnit(0)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := se.m.addFace(ctx, "hh1", "unknown", "hedge", testFaceModel, faceSample{emb: faceUnit(1)}); err != nil {
		t.Fatal(err)
	}
	toHedge, toMember := faceUnit(1), faceUnit(0)
	toHedge[1], toHedge[0] = 0.9, 0.1
	toMember[0], toMember[1] = 0.45, 0.2
	who, ok, err := se.m.recordFaces(ctx, "hh1", porchEvent(t, se.env, "hh1", dev), testFaceModel,
		[]faceSample{{emb: toHedge, q: 2}, {emb: toMember, q: 1}})
	if err != nil || !ok || who.Kind != "member" || who.PersonID != "1" {
		t.Fatalf("%+v %v %v", who, ok, err)
	}
}
