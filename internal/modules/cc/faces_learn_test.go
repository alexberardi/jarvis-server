package cc

import (
	"context"
	"math"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/faces"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// faceAt is a synthetic face with similarity sim to faceUnit(base), made distinct by dimension j.
func faceAt(base int, sim float32, j int) faces.Embedding {
	e := faceUnit(base)
	e[base] = sim
	e[j] = float32(math.Sqrt(float64(1 - sim*sim)))
	return e
}

// learnedOf is a member's learned faces' embeddings, oldest first.
func learnedOf(t *testing.T, e *env, person string) []faces.Embedding {
	t.Helper()
	rows, err := e.d.Read.Query(`SELECT embedding, crop FROM cc_face_embeddings
		WHERE kind = 'member' AND person_id = ? AND learned = 1 ORDER BY id`, person)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []faces.Embedding
	for rows.Next() {
		var raw []byte
		var crop string
		if err := rows.Scan(&raw, &crop); err != nil {
			t.Fatal(err)
		}
		if crop != "" {
			t.Fatalf("a learned face kept a picture: %q", crop)
		}
		emb, _ := embeddingOf(raw)
		out = append(out, emb)
	}
	return out
}

func (e *strangerEnv) visit(t *testing.T, emb faces.Embedding) faceSighting {
	t.Helper()
	who, ok, err := e.m.recordFaces(context.Background(), "hh1", porchEvent(t, e.env, "hh1", e.dev), testFaceModel,
		[]faceSample{{emb: emb, q: 1, crop: []byte{0xFF, 0xD8, 0xFF, 0xD9}}})
	if err != nil || !ok {
		t.Fatalf("visit: %v %v", ok, err)
	}
	return who
}

// A member matched at 0.45 or more teaches Jarvis that visit's face, as an embedding only;
// at 0.44 nothing is learned. Guests and strangers are never learned.
func TestLearnsMembersFacesAtTheDoor(t *testing.T) {
	e := newStrangerEnv(t)
	ctx := context.Background()
	for _, k := range []struct {
		kind, person string
		i            int
	}{{"member", "5", 0}, {"guest", "g1", 1}} {
		n := 1
		if k.kind == "member" {
			n = thinFaces // enrolled from several photos: not thin evidence
		}
		for ; n > 0; n-- {
			if _, err := e.m.addFace(ctx, "hh1", k.kind, k.person, testFaceModel, faceSample{emb: faceUnit(k.i)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if w := e.visit(t, faceAt(0, 0.44, 20)); w.Kind != "member" || w.PersonID != "5" {
		t.Fatalf("member at 0.44: %+v", w)
	}
	if got := learnedOf(t, e.env, "5"); len(got) != 0 {
		t.Fatalf("learned at 0.44: %d", len(got))
	}
	near := faceAt(0, 0.45, 21)
	if w := e.visit(t, near); w.Kind != "member" {
		t.Fatalf("member at 0.45: %+v", w)
	}
	if got := learnedOf(t, e.env, "5"); len(got) != 1 || got[0] != near {
		t.Fatalf("learned %v", got)
	}
	if w := e.visit(t, faceAt(1, 0.9, 22)); w.Kind != "guest" {
		t.Fatalf("guest: %+v", w)
	}
	e.visit(t, faceUnit(30)) // a new stranger
	var n int
	if err := e.d.Read.QueryRow(`SELECT COUNT(*) FROM cc_face_embeddings WHERE learned = 1`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d learned faces in all, want only the member's 1 (%v)", n, err)
	}
	if n := countFaces(t, e.env, "guest"); n != 1 {
		t.Fatalf("guest has %d faces, want the enrolled 1", n)
	}
}

// At 12 learned faces the oldest learned one is replaced; enrolled and claimed faces stay, and
// so do another member's and another model's learned faces.
func TestLearnedFacesAreCapped(t *testing.T) {
	e := newStrangerEnv(t)
	ctx := context.Background()
	if _, err := e.m.addFace(ctx, "hh1", "member", "5", testFaceModel, faceSample{emb: faceUnit(0)}); err != nil {
		t.Fatal(err)
	}
	if err := e.m.claimStranger(ctx, "hh1", e.group, 5, 5); err != nil { // "that's me": face 2's group
		t.Fatal(err)
	}
	if _, err := e.m.addFace(ctx, "hh1", "member", "6", testFaceModel, faceSample{emb: faceUnit(1)}); err != nil {
		t.Fatal(err)
	}
	if err := e.m.learnFace(ctx, "hh1", "6", testFaceModel, faceAt(1, 0.5, 100), faces.Day); err != nil {
		t.Fatal(err)
	}
	if err := e.m.learnFace(ctx, "hh1", "5", "other-model.onnx", faceAt(0, 0.5, 101), faces.Day); err != nil {
		t.Fatal(err)
	}
	var seen []faces.Embedding
	for j := 40; j < 54; j++ { // 14 visits
		f := faceAt(0, 0.6, j)
		seen = append(seen, f)
		if w := e.visit(t, f); w.Kind != "member" || w.PersonID != "5" {
			t.Fatalf("visit %d: %+v", j, w)
		}
	}
	var mine []faces.Embedding
	for _, f := range learnedOf(t, e.env, "5") {
		if f != faceAt(0, 0.5, 101) {
			mine = append(mine, f)
		}
	}
	if len(mine) != learnedFacesMax {
		t.Fatalf("%d learned faces, want %d", len(mine), learnedFacesMax)
	}
	for i, f := range mine {
		if f != seen[i+2] {
			t.Fatalf("learned face %d isn't visit %d: the oldest two should be gone", i, i+2)
		}
	}
	if len(learnedOf(t, e.env, "5")) != learnedFacesMax+1 {
		t.Fatal("the other model's learned face was replaced")
	}
	if len(learnedOf(t, e.env, "6")) != 1 {
		t.Fatal("another member's learned face was replaced")
	}
	var own int
	if err := e.d.Read.QueryRow(`SELECT COUNT(*) FROM cc_face_embeddings WHERE kind = 'member' AND person_id = '5'
		AND learned = 0`).Scan(&own); err != nil || own != 3 { // enrolled 1 + the claimed group's 2
		t.Fatalf("%d enrolled and claimed faces left, want 3 (%v)", own, err)
	}
}

// The member's switch stops learning and keeps what was learned; facial recognition off for the
// household learns nothing either.
func TestLearningSwitches(t *testing.T) {
	e := newStrangerEnv(t)
	ctx := context.Background()
	if _, err := e.m.addFace(ctx, "hh1", "member", "5", testFaceModel, faceSample{emb: faceUnit(0)}); err != nil {
		t.Fatal(err)
	}
	e.visit(t, faceAt(0, 0.8, 20))
	if err := e.m.setFaceLearning(ctx, "hh1", 5, false); err != nil {
		t.Fatal(err)
	}
	e.visit(t, faceAt(0, 0.8, 21))
	if got := learnedOf(t, e.env, "5"); len(got) != 1 {
		t.Fatalf("%d learned with the switch off, want the earlier 1 kept", len(got))
	}
	if err := e.m.setFaceLearning(ctx, "hh1", 5, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.d.Write.Exec(`UPDATE cc_faces_households SET enabled = 0`); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := e.m.recordFaces(ctx, "hh1", porchEvent(t, e.env, "hh1", e.dev), testFaceModel,
		[]faceSample{{emb: faceAt(0, 0.8, 22)}}); ok || err != nil {
		t.Fatalf("recorded with recognition off: %v %v", ok, err)
	}
	if got := learnedOf(t, e.env, "5"); len(got) != 1 {
		t.Fatalf("learned with recognition off: %d", len(got))
	}
}

// GET /faces shows the caller's learned count and switch; PUT /faces/me sets the switch; DELETE
// /faces/me/learned removes the caller's learned faces only, never their enrolment, the faces
// they claimed or the ones an admin added, nor another member's.
func TestLearnedFacesRoutes(t *testing.T) {
	e := newStrangerEnv(t)
	ctx := context.Background()
	member := bearer(e.auth.addUser(11, "hh1", authn.RoleMember))
	admin := bearer(e.auth.addUser(12, "hh1", authn.RoleAdmin))
	outsider := bearer(e.auth.addUser(13, "hh2", authn.RoleAdmin))
	if _, err := e.m.addFace(ctx, "hh1", "member", "11", testFaceModel, faceSample{emb: faceUnit(0)}); err != nil {
		t.Fatal(err)
	}
	own := e.see(t, 5).PersonID
	e.do("POST", facesBase+"/strangers/"+own+"/claim", nil, member).want(204)
	e.do("POST", facesBase+"/strangers/"+e.group+"/claim", map[string]any{"user_id": 11}, admin).want(204)
	if _, err := e.m.addFace(ctx, "hh1", "member", "12", testFaceModel, faceSample{emb: faceUnit(1)}); err != nil {
		t.Fatal(err)
	}
	for j := 20; j < 23; j++ {
		e.visit(t, faceAt(0, 0.7, j))
	}
	e.visit(t, faceAt(1, 0.7, 30)) // the admin's

	st := e.do("GET", facesBase, nil, member).want(200).json()
	if st["learned_faces"] != float64(3) || st["learn"] != true || st["my_faces"] != float64(4) {
		t.Fatalf("member state %v", st) // my_faces: enrolled 1, claimed 1, added 2; learned apart
	}

	e.do("PUT", facesBase+"/me", map[string]any{"learn": "no"}, member).want(400)
	e.do("PUT", facesBase+"/me", map[string]any{"learn": false, "x": 1}, member).want(400)
	e.do("PUT", "/api/v0/households/hh1/faces/me", map[string]any{"learn": false}, outsider).want(403)
	e.do("DELETE", "/api/v0/households/hh1/faces/me/learned", nil, outsider).want(403)
	if st := e.do("PUT", facesBase+"/me", map[string]any{"learn": false}, member).want(200).json(); st["learn"] != false || st["learned_faces"] != float64(3) {
		t.Fatalf("after turning learning off %v", st)
	}
	if st := e.do("GET", facesBase, nil, admin).want(200).json(); st["learn"] != true || st["learned_faces"] != float64(1) {
		t.Fatalf("the admin's own state %v", st)
	}

	e.do("DELETE", facesBase+"/me/learned", nil, member).want(204)
	st = e.do("GET", facesBase, nil, member).want(200).json()
	if st["learned_faces"] != float64(0) || st["my_faces"] != float64(4) || len(st["added_faces"].([]any)) != 1 || st["learn"] != false {
		t.Fatalf("after forgetting learned faces %v", st)
	}
	if got := learnedOf(t, e.env, "12"); len(got) != 1 {
		t.Fatalf("another member's learned faces: %d", len(got))
	}
	e.do("DELETE", facesBase+"/me/learned", nil, member).want(204) // nothing left: still fine
}
