package faces

import "testing"

func unit(i int) Embedding {
	var e Embedding
	e[i] = 1
	return e
}

// The best person above the threshold wins; below it everyone is a stranger.
func TestMatch(t *testing.T) {
	near := unit(0)
	near[1] = 0.5 // closer to 0 than to 1
	known := []Enrolled{{"member", "ann", unit(0), Day}, {"guest", "bo", unit(1), Day}, {"member", "ann", unit(2), Day}}
	if k, s, ok := Match(unit(0), known, SameFace); !ok || k.PersonID != "ann" || s != 1 {
		t.Fatalf("%+v %v %v", k, s, ok)
	}
	if k, _, ok := Match(near, known, 0.4); !ok || k.PersonID != "ann" {
		t.Fatalf("near: %+v %v", k, ok)
	}
	if _, _, ok := Match(unit(3), known, SameFace); ok {
		t.Fatal("a stranger matched")
	}
	if _, _, ok := Match(unit(0), nil, SameFace); ok {
		t.Fatal("matched nobody")
	}
}

// A member or guest above the threshold beats a stranger's group that is closer (the user's face
// went to a hedge's "face" group at 0.42 over their own enrolment); below the threshold the group
// still wins, and between two strangers or two known people the closer one does.
func TestKnownPeopleBeatStrangerGroups(t *testing.T) {
	face := unit(0)
	face[1], face[2] = 0.9, 0.7 // most like the hedge (1), less like the member (2)
	hedge := Enrolled{"unknown", "hedge", unit(1), Day}
	member := Enrolled{"member", "alex", unit(2), Day}
	if k, _, ok := Match(face, []Enrolled{hedge, member}, 0.3); !ok || k.PersonID != "alex" {
		t.Fatalf("known person above the threshold: %+v %v", k, ok)
	}
	if k, _, ok := Match(face, []Enrolled{hedge, member}, 0.8); !ok || k.PersonID != "hedge" { // member 0.7, hedge 0.9 (embeddings are unit length)
		t.Fatalf("member below the threshold: %+v %v", k, ok)
	}
	other := Enrolled{"unknown", "other", unit(2), Day}
	if k, _, _ := Match(face, []Enrolled{other, hedge}, 0.3); k.PersonID != "hedge" {
		t.Fatalf("two strangers: %+v", k)
	}
	if !Better(member, 0.4, hedge, 0.9) || Better(hedge, 0.9, member, 0.4) || !Better(hedge, 0.5, other, 0.4) {
		t.Fatal("Better")
	}
}
