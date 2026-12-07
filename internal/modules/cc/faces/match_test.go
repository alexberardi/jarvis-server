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
	known := []Enrolled{{"member", "ann", unit(0)}, {"guest", "bo", unit(1)}, {"member", "ann", unit(2)}}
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
