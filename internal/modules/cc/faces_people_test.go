package cc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/blob"
)

// strangerEnv has facial recognition on and one stranger (face 2) seen twice, as one group.
type strangerEnv struct {
	*sigEnv
	dev   string
	group string
}

func newStrangerEnv(t *testing.T) *strangerEnv {
	t.Helper()
	se := newSigEnv(t)
	e := &strangerEnv{sigEnv: se, dev: porchCamera(t, se.env, "hh1")}
	facesOn(t, se.env, "hh1", true)
	e.group = e.see(t, 2).PersonID
	if again := e.see(t, 2); again.PersonID != e.group {
		t.Fatalf("the same stranger made two groups: %+v", again)
	}
	return e
}

func (e *strangerEnv) see(t *testing.T, i int) faceSighting {
	t.Helper()
	who, ok, err := e.m.recordFaces(context.Background(), "hh1", porchEvent(t, e.env, "hh1", e.dev), testFaceModel,
		[]faceSample{{emb: faceUnit(i), q: 1, crop: []byte{0xFF, 0xD8, 0xFF, 0xD9}}})
	if err != nil || !ok {
		t.Fatalf("face %d: %v %v", i, ok, err)
	}
	return who
}

// cropsOf is every crop key stored for a person, faces and sightings.
func (e *strangerEnv) cropsOf(t *testing.T, kind, person string) []string {
	t.Helper()
	q, err := e.d.Read.Query(`SELECT crop FROM cc_face_embeddings WHERE kind = ? AND person_id = ? AND crop != ''
		UNION ALL SELECT crop FROM cc_face_sightings WHERE kind = ? AND person_id = ? AND crop != ''`, kind, person, kind, person)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := scanStrings(q)
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

func (e *strangerEnv) rows(t *testing.T, table, kind, person string) int {
	t.Helper()
	var n int
	if err := e.d.Read.QueryRow(`SELECT COUNT(*) FROM `+table+` WHERE kind = ? AND person_id = ?`, kind, person).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *strangerEnv) gone(t *testing.T, keys []string) {
	t.Helper()
	for _, k := range keys {
		if _, _, err := e.m.deps.Blobs.Get(context.Background(), k); !errors.Is(err, blob.ErrNotFound) {
			t.Fatalf("%s is still stored: %v", k, err)
		}
	}
}

// People you may know lists the group once with both visits; saved as a guest, the next visit
// is named (criterion 2).
func TestSavedStrangerIsNamedNextTime(t *testing.T) {
	e := newStrangerEnv(t)
	ctx := context.Background()
	list, err := e.m.listStrangers(ctx, "hh1")
	if err != nil || len(list) != 1 || list[0].ID != e.group || list[0].Visits != 2 || list[0].Faces != 2 || list[0].FaceID == 0 {
		t.Fatalf("list %+v %v", list, err)
	}
	if _, err := e.m.saveStranger(ctx, "hh1", e.group, "  ", 1); err == nil {
		t.Fatal("saved without a name")
	}
	guest, err := e.m.saveStranger(ctx, "hh1", e.group, "Dana (dog walker)", 1)
	if err != nil {
		t.Fatal(err)
	}
	if w := e.see(t, 2); w.Kind != "guest" || w.PersonID != guest {
		t.Fatalf("next visit %+v", w)
	}
	if list, _ := e.m.listStrangers(ctx, "hh1"); len(list) != 0 {
		t.Fatalf("still listed: %+v", list)
	}
	if _, err := e.m.saveStranger(ctx, "hh1", e.group, "again", 1); !errors.Is(err, errNoFaceGroup) {
		t.Fatalf("saving a group twice: %v", err)
	}
}

// Ignoring a group deletes its faces, sightings and every picture at once (criterion 3);
// removing a guest does the same, with their name.
func TestIgnoreAndGuestRemovalDeleteEverything(t *testing.T) {
	e := newStrangerEnv(t)
	ctx := context.Background()
	keys := e.cropsOf(t, "unknown", e.group)
	if len(keys) != 4 { // two faces, two sightings
		t.Fatalf("crops %v", keys)
	}
	if err := e.m.forgetFaces(ctx, "hh1", "unknown", e.group); err != nil {
		t.Fatal(err)
	}
	if e.rows(t, "cc_face_embeddings", "unknown", e.group)+e.rows(t, "cc_face_sightings", "unknown", e.group) != 0 {
		t.Fatal("rows left after ignore")
	}
	e.gone(t, keys)

	other := e.see(t, 3).PersonID
	guest, err := e.m.saveStranger(ctx, "hh1", other, "Sam", 1)
	if err != nil {
		t.Fatal(err)
	}
	keys = e.cropsOf(t, "guest", guest)
	if err := e.m.forgetFaces(ctx, "hh1", "guest", guest); err != nil {
		t.Fatal(err)
	}
	var people int
	_ = e.d.Read.QueryRow(`SELECT COUNT(*) FROM cc_faces_people`).Scan(&people)
	if people != 0 || e.rows(t, "cc_face_embeddings", "guest", guest)+e.rows(t, "cc_face_sightings", "guest", guest) != 0 {
		t.Fatal("guest left behind")
	}
	e.gone(t, keys)
}

// A member claiming a group ("that's me") enrols those faces with their pictures deleted.
func TestClaimingAStrangerEnrolsTheMemberWithoutPictures(t *testing.T) {
	e := newStrangerEnv(t)
	ctx := context.Background()
	keys := e.cropsOf(t, "unknown", e.group)
	if err := e.m.claimStranger(ctx, "hh1", e.group, 7, 7); err != nil {
		t.Fatal(err)
	}
	if n := e.rows(t, "cc_face_embeddings", "member", "7"); n != 2 || len(e.cropsOf(t, "member", "7")) != 0 {
		t.Fatalf("%d member faces, crops %v", n, e.cropsOf(t, "member", "7"))
	}
	e.gone(t, keys)
	if w := e.see(t, 2); w.Kind != "member" || w.PersonID != "7" {
		t.Fatalf("next visit %+v", w)
	}
}

// Splitting a wrongly merged face moves it and the sighting that added it to a new group.
func TestSplitFaceUndoesAWrongMerge(t *testing.T) {
	e := newStrangerEnv(t)
	ctx := context.Background()
	var faceID int64
	if err := e.d.Read.QueryRow(`SELECT MAX(id) FROM cc_face_embeddings WHERE person_id = ?`, e.group).Scan(&faceID); err != nil {
		t.Fatal(err)
	}
	group, err := e.m.splitFace(ctx, "hh1", faceID)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range []string{e.group, group} {
		if f, s := e.rows(t, "cc_face_embeddings", "unknown", g), e.rows(t, "cc_face_sightings", "unknown", g); f != 1 || s != 1 {
			t.Fatalf("group %s: %d faces, %d sightings", g, f, s)
		}
	}
	if _, err := e.m.splitFace(ctx, "hh2", faceID); !errors.Is(err, errNoFaceGroup) {
		t.Fatalf("split across households: %v", err)
	}
}

// After the household's window an unreviewed stranger's faces, sightings and pictures go;
// a guest's stay.
func TestSweepDeletesUnreviewedStrangers(t *testing.T) {
	e := newStrangerEnv(t)
	ctx := context.Background()
	guest, err := e.m.saveStranger(ctx, "hh1", e.see(t, 3).PersonID, "Sam", 1)
	if err != nil {
		t.Fatal(err)
	}
	keys := e.cropsOf(t, "unknown", e.group)
	e.advance(29 * 24 * time.Hour)
	if err := e.m.sweepStrangers(ctx); err != nil {
		t.Fatal(err)
	}
	if e.rows(t, "cc_face_embeddings", "unknown", e.group) != 2 {
		t.Fatal("swept inside the window")
	}
	e.advance(2 * 24 * time.Hour)
	if err := e.m.sweepStrangers(ctx); err != nil {
		t.Fatal(err)
	}
	if e.rows(t, "cc_face_embeddings", "unknown", e.group)+e.rows(t, "cc_face_sightings", "unknown", e.group) != 0 {
		t.Fatal("stranger left after the window")
	}
	e.gone(t, keys)
	if e.rows(t, "cc_face_embeddings", "guest", guest) != 1 {
		t.Fatal("the guest was swept")
	}
}
