package cc

import (
	"context"
	"strings"
	"testing"
	"time"
)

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
	faceOf := map[int][]faceSample{1: {{emb: faceUnit(0), q: 1}}, 2: {{emb: faceUnit(1), q: 1}}, 3: {{emb: faceUnit(7), q: 1}}, 4: nil}
	w.check(ctx, faceOf)
	w.check(ctx, faceOf) // the same visits again: nothing new
	waitFor(t, func() bool { return countSignals(t, se, doorFaceKind) == 2 })
	if len(w.greeted) != 2 || !w.greeted[1] || !w.greeted[2] { // the stranger (3) and the faceless track (4) aren't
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
