package porch

import "testing"

func at(class string, x float32) Box {
	return Box{X0: x, Y0: 100, X1: x + 100, Y1: 300, Class: class, Score: 0.9}
}

// run feeds frames 0..len-1 and returns every confirmed and ended track, then Flush's.
func run(frames [][]Box) (confirmed, ended, flushed []Track) {
	var tr Tracker
	for n, boxes := range frames {
		c, e := tr.Update(n, boxes)
		confirmed, ended = append(confirmed, c...), append(ended, e...)
	}
	return confirmed, ended, tr.Flush()
}

// A person walks across and leaves: one track, confirmed on its second frame, ended maxMissed+1
// frames after it was last seen.
func TestTrackerOneVisit(t *testing.T) {
	var frames [][]Box
	for i := 0; i < 10; i++ {
		frames = append(frames, []Box{at("person", float32(40*i))})
	}
	for i := 0; i <= maxMissed; i++ {
		frames = append(frames, nil)
	}
	c, e, f := run(frames)
	if len(c) != 1 || c[0].Hits != minHits || len(e) != 1 || len(f) != 0 {
		t.Fatalf("confirmed %+v ended %+v flushed %+v", c, e, f)
	}
	if e[0].ID != c[0].ID || e[0].Class != "person" || e[0].First != 0 || e[0].Last != 9 || e[0].Hits != 10 {
		t.Fatalf("ended %+v", e[0])
	}
}

// A find in one frame only (a shadow, a far-off false person) is never confirmed or reported.
func TestTrackerIgnoresAOneFrameFind(t *testing.T) {
	c, e, f := run([][]Box{{at("person", 0)}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil})
	if len(c)+len(e)+len(f) != 0 {
		t.Fatalf("confirmed %+v ended %+v flushed %+v", c, e, f)
	}
}

// The detector loses someone for a few frames (bent over at the picture's edge): still one visit.
// A gap longer than maxMissed is two.
func TestTrackerBridgesShortGaps(t *testing.T) {
	frames := [][]Box{{at("person", 0)}, {at("person", 40)}}
	for i := 0; i < maxMissed; i++ {
		frames = append(frames, nil)
	}
	frames = append(frames, []Box{at("person", 80)}, []Box{at("person", 120)})
	_, e, f := run(frames)
	if len(e) != 0 || len(f) != 1 || f[0].Hits != 4 || f[0].Last != maxMissed+3 {
		t.Fatalf("short gap: ended %+v flushed %+v", e, f)
	}

	frames = [][]Box{{at("person", 0)}, {at("person", 40)}}
	for i := 0; i <= maxMissed; i++ {
		frames = append(frames, nil)
	}
	frames = append(frames, []Box{at("person", 80)}, []Box{at("person", 120)})
	_, e, f = run(frames)
	if len(e) != 1 || len(f) != 1 || e[0].ID == f[0].ID {
		t.Fatalf("long gap: ended %+v flushed %+v", e, f)
	}
}

// The same vehicle flips between car and truck: one track, named by its usual class. A person
// never joins a vehicle's track.
func TestTrackerKeepsClassFamilies(t *testing.T) {
	_, _, f := run([][]Box{
		{at("car", 0), at("person", 300)},
		{at("truck", 0), at("person", 300)},
		{at("car", 0), at("car", 300)},
		{at("car", 0)},
	})
	if len(f) != 2 {
		t.Fatalf("flushed %+v", f)
	}
	for _, tr := range f {
		switch tr.Class {
		case "car":
			if tr.Hits != 4 {
				t.Fatalf("car %+v", tr)
			}
		case "person":
			if tr.Hits != 2 {
				t.Fatalf("person %+v", tr)
			}
		default:
			t.Fatalf("track %+v", tr)
		}
	}
}

// Two people side by side are two tracks, and each keeps its own.
func TestTrackerTwoPeople(t *testing.T) {
	var frames [][]Box
	for i := 0; i < 5; i++ {
		frames = append(frames, []Box{at("person", float32(10*i)), at("person", float32(400-10*i))})
	}
	_, _, f := run(frames)
	if len(f) != 2 || f[0].Hits != 5 || f[1].Hits != 5 || f[0].Box.X0 == f[1].Box.X0 {
		t.Fatalf("flushed %+v", f)
	}
}

// A parked car hidden for longer than maxMissed (someone standing in front of it) is still the
// same car; it ends only after maxMissedStill.
func TestTrackerWaitsLongerForSomethingStill(t *testing.T) {
	half := at("car", 0)
	half.X1 = 50 // the half not hidden yet
	frames := [][]Box{{at("car", 0)}, {at("car", 1)}, {half}}
	for i := 0; i < maxMissedStill; i++ {
		frames = append(frames, nil)
	}
	frames = append(frames, []Box{at("car", 1)})
	_, e, f := run(frames)
	if len(e) != 0 || len(f) != 1 || f[0].Hits != 4 {
		t.Fatalf("hidden car: ended %+v flushed %+v", e, f)
	}
	frames = frames[:3]
	for i := 0; i <= maxMissedStill; i++ {
		frames = append(frames, nil)
	}
	if _, e, _ = run(frames); len(e) != 1 {
		t.Fatalf("gone car: ended %+v", e)
	}
}

// A box of another class right where a track was just missed is the same thing misnamed: it joins
// the track, which keeps its usual class. Far off, it does not.
func TestTrackerJoinsAMisnamedBox(t *testing.T) {
	_, _, f := run([][]Box{
		{at("person", 0)}, {at("person", 0)}, {at("person", 0)},
		{at("dog", 10)}, {at("dog", 10)},
		{at("person", 20)},
	})
	if len(f) != 1 || f[0].Class != "person" || f[0].Hits != 6 {
		t.Fatalf("flushed %+v", f)
	}
	_, _, f = run([][]Box{{at("person", 0)}, {at("person", 0)}, {at("dog", 300)}, {at("dog", 300)}})
	if len(f) != 2 {
		t.Fatalf("far dog: flushed %+v", f)
	}
}

// The doorbell, 2026-12-06 19:17: someone standing at a parked car's right end hides it, so the
// detector finds its left half, then (as they walk across) its right half, a second track; once
// they are past it, the whole car. The half is folded into the car's track, not reported gone.
func TestFoldsAHalfFoundParkedCar(t *testing.T) {
	var tr Tracker
	car := func(x0, x1 float32) Box { return Box{X0: x0, Y0: 245, X1: x1, Y1: 308, Class: "car"} }
	frames := [][]Box{
		{car(516, 594)}, {car(516, 589)}, {car(516, 573)}, {},
		{car(554, 637)}, {car(545, 637)}, {car(538, 636)}, {car(536, 635)}, {car(519, 630)},
		{car(516, 631)}, {car(516, 631)}, {car(516, 632)},
	}
	var confirmed, ended []Track
	for n, boxes := range frames {
		c, e := tr.Update(n, boxes)
		confirmed, ended = append(confirmed, c...), append(ended, e...)
	}
	if len(confirmed) != 2 || len(ended) != 1 || ended[0].ID != confirmed[1].ID || ended[0].Into != confirmed[0].ID {
		t.Fatalf("confirmed %+v\nended %+v", confirmed, ended)
	}
	if f := tr.Flush(); len(f) != 1 || f[0].ID != confirmed[0].ID || f[0].Last != len(frames)-1 {
		t.Fatalf("flushed %+v", f)
	}
}
