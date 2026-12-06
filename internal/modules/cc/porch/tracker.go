package porch

// The tracker (docs/cc/porch-feed.md, tech stack): joins each frame's boxes into tracks, one per
// thing that comes and goes, greedily by overlap (IoU), ByteTrack-style without its second pass.
// A track is confirmed once seen in minHits frames, so a one-frame false find never reaches the
// log, and ends after maxMissed frames without a match, so a few frames where the detector loses a
// half-hidden person don't split the visit in two. Something that hasn't moved (a parked car)
// waits longer, since someone standing in front of it hides it for a while; and a box that
// overlaps a missed track closely joins it as a person or animal (YOLOX-tiny calls a person bent
// over a box a dog for a frame or two). A vehicle and a person never share a track.

const (
	minHits        = 2
	maxMissed      = 8  // 2 s at porchFPS 4
	maxMissedStill = 40 // 10 s
	matchIoU       = 0.3
	sameThingIoU   = 0.5 // across classes
	stillCover     = 0.8 // "hasn't moved": the last box lies this much inside the first
)

// Track is one thing's visit, in frame numbers (Frame.N).
type Track struct {
	ID          int
	Class       string // the class seen most often
	Box         Box    // where it was last seen
	First, Last int    // the frames it was first and last seen in
	Hits        int
	first       Box
	counts      map[string]int
	missed      int
}

// Tracker follows one session's tracks. The zero value is ready.
type Tracker struct {
	next int
	live []*Track
}

// group is the class family a track keeps across frames: the detector flips between car and
// truck for the same vehicle, and between cat and dog.
func group(class string) string {
	switch class {
	case "car", "truck", "bus", "motorcycle":
		return "vehicle"
	case "cat", "dog":
		return "animal"
	}
	return class
}

// misnamed: the detector confuses these two classes' families (people and animals).
func misnamed(a, b string) bool {
	return group(a) != "vehicle" && group(b) != "vehicle"
}

// Update takes frame n's boxes. It returns the tracks confirmed by this frame and the confirmed
// tracks that ended with it.
func (t *Tracker) Update(n int, boxes []Box) (confirmed, ended []Track) {
	used := make([]bool, len(boxes))
	matched := make([]bool, len(t.live))
	for pass, need := range []float32{matchIoU, sameThingIoU} {
		for j, tr := range t.live {
			if matched[j] {
				continue
			}
			best, bestIoU := -1, need
			for i, b := range boxes {
				if used[i] || (group(b.Class) != group(tr.Class) && (pass == 0 || !misnamed(b.Class, tr.Class))) {
					continue
				}
				if v := IoU(tr.Box, b); v > bestIoU {
					best, bestIoU = i, v
				}
			}
			if best < 0 {
				continue
			}
			used[best], matched[j] = true, true
			tr.see(n, boxes[best])
			if tr.Hits == minHits {
				confirmed = append(confirmed, *tr)
			}
		}
	}
	for j, tr := range t.live {
		if !matched[j] {
			tr.missed++
		}
	}
	keep := t.live[:0]
	for _, tr := range t.live {
		if tr.missed > tr.patience() {
			if tr.Hits >= minHits {
				ended = append(ended, *tr)
			}
			continue
		}
		keep = append(keep, tr)
	}
	t.live = keep
	for i, b := range boxes {
		if !used[i] {
			t.next++
			tr := &Track{ID: t.next, Class: b.Class, First: n, first: b, counts: map[string]int{}}
			tr.see(n, b)
			t.live = append(t.live, tr)
		}
	}
	return confirmed, ended
}

// Flush ends every live track (the session closed) and returns the confirmed ones.
func (t *Tracker) Flush() []Track {
	var ended []Track
	for _, tr := range t.live {
		if tr.Hits >= minHits {
			ended = append(ended, *tr)
		}
	}
	t.live = nil
	return ended
}

func (tr *Track) see(n int, b Box) {
	tr.Box, tr.Last, tr.missed = b, n, 0
	tr.Hits++
	tr.counts[b.Class]++
	if tr.counts[b.Class] > tr.counts[tr.Class] {
		tr.Class = b.Class
	}
}

// patience is how many frames the track may go unseen before it ends.
func (tr *Track) patience() int {
	if tr.Hits >= minHits && cover(tr.first, tr.Box) > stillCover {
		return maxMissedStill
	}
	return maxMissed
}

// cover is how much of the smaller box lies inside the other: a parked car half hidden by someone
// in front of it is a smaller box in the same place.
func cover(a, b Box) float32 {
	iw := min(a.X1, b.X1) - max(a.X0, b.X0)
	ih := min(a.Y1, b.Y1) - max(a.Y0, b.Y0)
	if iw <= 0 || ih <= 0 {
		return 0
	}
	return iw * ih / min((a.X1-a.X0)*(a.Y1-a.Y0), (b.X1-b.X0)*(b.Y1-b.Y0))
}
