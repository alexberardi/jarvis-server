package voice

import (
	"context"
	"testing"
	"time"
)

// N5: the test sound starts quiet (TestSoundFloor of the chime's loudness) and reaches full
// only at its end, so a speaker set loud doesn't startle the room.
func TestTestSoundStartsQuiet(t *testing.T) {
	full := 0.25 * 32767 // synth's peak
	head := testSound[:chimeRate/20]
	tail := testSound[len(testSound)-chimeRate/5:]
	if got := float64(peak(head)) / full; got > TestSoundFloor+0.05 {
		t.Fatalf("first 50 ms at %.2f of full, want about %.2f", got, TestSoundFloor)
	}
	if got := float64(peak(tail)) / full; got < 0.9 {
		t.Fatalf("last 200 ms at %.2f of full, want about 1", got)
	}
	if d := time.Duration(len(testSound)) * time.Second / chimeRate; d < time.Second || d > 2*time.Second {
		t.Fatalf("test sound lasts %v", d)
	}
}

// The pipeline plays it between turns, through the speaker, and listens again after.
func TestMicPlaysTheTestSound(t *testing.T) {
	r, stop := ringRig(t)
	defer stop()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := r.p.Mic.TestSound(ctx); err != nil {
		t.Fatal(err)
	}
	outs := r.spk.all()
	if len(outs) != 1 || outs[0].rate != chimeRate || len(outs[0].pcm) != len(testSound) {
		t.Fatalf("played %d sounds", len(outs))
	}
	if calls := r.srv.callList(); len(calls) != 0 {
		t.Fatalf("server calls: %v", calls)
	}
}

func TestTestSoundWithoutAPipeline(t *testing.T) {
	if err := NewMic().TestSound(context.Background()); err != ErrMicUnavailable {
		t.Fatalf("err = %v", err)
	}
}
