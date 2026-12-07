package porch

// The tracker (docs/cc/porch-feed.md, tech stack): joins each frame's boxes into tracks, one per
// thing that comes and goes, greedily by overlap (IoU), ByteTrack-style without its second pass.
// A track is confirmed once seen in minHits frames, so a one-frame false find never reaches the
// log, and ends after maxMissed frames without a match, so a few frames where the detector loses a
// half-hidden person don't split the visit in two. Something that hasn't moved (a parked car)
// waits longer, since someone standing in front of it hides it for a while; and a box that
// overlaps a missed track closely joins it as a person or animal (YOLOX-tiny calls a person bent
// over a box a dog for a frame or two). A vehicle and a person never share a track. A parked
// vehicle someone walked in front of can be found as two halves, one track each; once the whole
// of it is found again, the half is folded into the track that has the whole (Track.Into).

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
	Areas       []string // the areas it was in, in order (an area again after another is listed again)
	Into        int      // set when it ended because it was part of track Into all along
	reported    bool     // returned as confirmed, so its end is reported too
	first       Box
	counts      map[string]int
	missed      int
}

// Tracker follows one session's tracks. The zero value is ready; with Areas set (and the
// frames' size W×H), a track is reported only once it has been in an area, so the street
// beyond the household's areas never reaches the log.
type Tracker struct {
	Areas []Area
	W, H  int
	next  int
	live  []*Track
}

// Family is the kind of thing a class is: person, vehicle or animal.
func Family(class string) string { return group(class) }

// FirstBox is where the track was first seen.
func (tr Track) FirstBox() Box { return tr.first }

// Cover is how much of the smaller box lies inside the other (0..1).
func Cover(a, b Box) float32 { return cover(a, b) }

// Still reports whether the track hasn't moved since it was first seen (a parked car).
func (tr Track) Still() bool { return tr.Hits >= minHits && cover(tr.first, tr.Box) > stillCover }

// Seen is the live tracks found in frame n, as they are now.
func (t *Tracker) Seen(n int) []Track {
	var out []Track
	for _, tr := range t.live {
		if tr.Last == n {
			out = append(out, *tr)
		}
	}
	return out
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
			if t.see(tr, n, boxes[best]) {
				confirmed = append(confirmed, *tr)
			}
		}
	}
	for j, tr := range t.live {
		if !matched[j] {
			tr.missed++
			tr.Into = t.whole(tr, matched)
		}
	}
	keep := t.live[:0]
	for _, tr := range t.live {
		if tr.Into != 0 || tr.missed > tr.patience() {
			if tr.reported {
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
			t.see(tr, n, b)
			t.live = append(t.live, tr)
		}
	}
	return confirmed, ended
}

// Flush ends every live track (the session closed) and returns the confirmed ones.
func (t *Tracker) Flush() []Track {
	var ended []Track
	for _, tr := range t.live {
		if tr.reported {
			ended = append(ended, *tr)
		}
	}
	t.live = nil
	return ended
}

// whole is the track, seen this frame, of the parked vehicle tr turned out to be part of: both
// still, and tr's box inside its box. 0 if none. Only vehicles: two people standing still one
// behind the other are two people.
func (t *Tracker) whole(tr *Track, matched []bool) int {
	if group(tr.Class) != "vehicle" || tr.patience() != maxMissedStill {
		return 0
	}
	for j, o := range t.live {
		if matched[j] && o != tr && group(o.Class) == "vehicle" && o.patience() == maxMissedStill &&
			area(o.Box) > area(tr.Box) && cover(o.Box, tr.Box) > stillCover {
			return o.ID
		}
	}
	return 0
}

func area(b Box) float32 { return (b.X1 - b.X0) * (b.Y1 - b.Y0) }

// see adds frame n's box to the track and reports whether that newly confirms it.
func (t *Tracker) see(tr *Track, n int, b Box) bool {
	tr.Box, tr.Last, tr.missed = b, n, 0
	tr.Hits++
	tr.counts[b.Class]++
	if tr.counts[b.Class] > tr.counts[tr.Class] {
		tr.Class = b.Class
	}
	if len(t.Areas) > 0 {
		if a := AreaOf(t.Areas, b, t.W, t.H); a != "" && (len(tr.Areas) == 0 || tr.Areas[len(tr.Areas)-1] != a) {
			tr.Areas = append(tr.Areas, a)
		}
	}
	if tr.reported || tr.Hits < minHits || (len(t.Areas) > 0 && len(tr.Areas) == 0) {
		return false
	}
	tr.reported = true
	return true
}

// patience is how many frames the track may go unseen before it ends.
func (tr *Track) patience() int {
	if tr.Still() {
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
