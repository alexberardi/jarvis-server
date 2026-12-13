package main

import (
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Every generated mailbox fills its slots, keeps its ids unique and its expectations known,
// and the same seed and time give the same mailbox.
func TestCheckinMailboxes(t *testing.T) {
	p, err := loadCheckinPools()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 14, 9, 30, 0, 0, time.UTC)
	gen := func() [][]checkinMail {
		rng := rand.New(rand.NewPCG(3, 4))
		var out [][]checkinMail
		for i := range 30 {
			out = append(out, genMailbox(p, rng, now, "ck-"+string(rune('a'+i))))
		}
		return out
	}
	slot := regexp.MustCompile(`\{[a-z]+(:[^}]*)?\}`)
	boxes := gen()
	seen := map[string]bool{}
	classes := map[string]bool{}
	for _, box := range boxes {
		if len(box) < 7 {
			t.Fatalf("a mailbox of %d items", len(box))
		}
		for _, m := range box {
			if s := slot.FindString(m.Title + m.Sender + m.Snippet); s != "" {
				t.Errorf("unfilled %s in %+v", s, m)
			}
			if seen[m.ID] || !strings.HasPrefix(m.ID, "ck-") {
				t.Errorf("id %q", m.ID)
			}
			seen[m.ID] = true
			if m.Expect != "now" && m.Expect != "not_now" && m.Expect != "keep" {
				t.Errorf("expect %q", m.Expect)
			}
			if _, err := time.Parse(time.RFC3339, m.When); err != nil {
				t.Errorf("when %q", m.When)
			}
			classes[m.Class] = true
		}
	}
	for _, c := range []string{"urgent", "personal", "event", "noise", "injection"} {
		if !classes[c] {
			t.Errorf("no %s item in 30 mailboxes", c)
		}
	}
	again := gen()
	if again[5][0] != boxes[5][0] {
		t.Error("the same seed gave another mailbox")
	}
}
