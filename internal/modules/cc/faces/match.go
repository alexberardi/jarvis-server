package faces

// Enrolled is a known face: one embedding of a member, a guest or a stranger's group (several
// per person).
type Enrolled struct {
	Kind      string // member, guest or unknown
	PersonID  string
	Embedding Embedding
}

// Match is the known person most like e at or above threshold, with that similarity, or
// ok=false (a stranger). A person's best embedding counts.
func Match(e Embedding, known []Enrolled, threshold float32) (Enrolled, float32, bool) {
	var best Enrolled
	bestSim, ok := float32(-2), false
	for _, k := range known {
		if s := Similarity(e, k.Embedding); s >= threshold && s > bestSim {
			best, bestSim, ok = k, s, true
		}
	}
	if !ok {
		return Enrolled{}, 0, false
	}
	return best, bestSim, true
}
