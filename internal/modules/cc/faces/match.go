package faces

// Enrolled is a known face: one embedding of a member, a guest or a stranger's group (several
// per person).
type Enrolled struct {
	Kind      string // member, guest or unknown
	PersonID  string
	Embedding Embedding
	Light     string // Day or Night: the light the face was seen in
}

// Match is the known person most like e at or above threshold, with that similarity, or
// ok=false (a stranger). A person's best embedding counts.
func Match(e Embedding, known []Enrolled, threshold float32) (Enrolled, float32, bool) {
	var best Enrolled
	bestSim, ok := float32(-2), false
	for _, k := range known {
		if s := Similarity(e, k.Embedding); s >= threshold && (!ok || Better(k, s, best, bestSim)) {
			best, bestSim, ok = k, s, true
		}
	}
	if !ok {
		return Enrolled{}, 0, false
	}
	return best, bestSim, true
}

// Better reports whether a at similarity sa is a better match than b at sb. A member or guest
// always beats a stranger's group: a group is only a guess, and a bad one (a face-like pattern
// in a hedge) would otherwise take faces from the people the household named. Otherwise the
// closer one wins.
func Better(a Enrolled, sa float32, b Enrolled, sb float32) bool {
	if ka, kb := a.Kind != "unknown", b.Kind != "unknown"; ka != kb {
		return ka
	}
	return sa > sb
}
