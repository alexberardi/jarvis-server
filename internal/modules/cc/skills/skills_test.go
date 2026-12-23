package skills

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/db"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "j.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := db.Migrate(ctx, d, "cc", os.DirFS(filepath.Join("..", "migrations"))); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	return &Store{DB: d, Now: func() time.Time { now = now.Add(time.Second); return now }}
}

func sk(name string, uid int64) Skill {
	return Skill{HouseholdID: "hh", UserID: uid, Name: name, WhenToUse: "when " + name, Instructions: "do " + name}
}

// Drafts are their member's only; a saved skill is its member's, or everyone's once shared.
func TestVisibility(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	draft, err := s.Create(ctx, sk("Draft", 7))
	if err != nil {
		t.Fatal(err)
	}
	mine := sk("Mine", 7)
	mine.Saved = true
	mineRow, _ := s.Create(ctx, mine)
	shared := sk("Shared", 8)
	shared.Saved, shared.Visibility = true, Household
	if _, err := s.Create(ctx, shared); err != nil {
		t.Fatal(err)
	}
	other := sk("Other's", 8)
	other.Saved = true
	otherRow, _ := s.Create(ctx, other)
	away := sk("Away", 7)
	away.HouseholdID, away.Saved = "hh2", true
	s.Create(ctx, away)

	names := func(l []Skill) (out []string) {
		for _, x := range l {
			out = append(out, x.Name)
		}
		return out
	}
	if l, _ := s.List(ctx, "hh", 7, false); len(l) != 2 || names(l)[0] != "Mine" || names(l)[1] != "Shared" {
		t.Fatalf("member 7 uses %v", names(l))
	}
	if l, _ := s.List(ctx, "hh", 7, true); len(l) != 3 || l[2].ID != draft.ID {
		t.Fatalf("with drafts %v", names(l))
	}
	if l, _ := s.List(ctx, "hh", 8, true); len(l) != 2 {
		t.Fatalf("member 8 sees %v (no one else's draft)", names(l))
	}
	if _, err := s.Get(ctx, "hh", 8, draft.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another member read a draft: %v", err)
	}
	if _, err := s.Get(ctx, "hh", 7, otherRow.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a private skill was read by another member: %v", err)
	}
	if _, err := s.Get(ctx, "hh2", 7, mineRow.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("read across households: %v", err)
	}
}

// A change of what a skill is matched by clears its vector; other edits keep it.
func TestUpdateClearsVector(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	x, _ := s.Create(ctx, sk("Groceries", 7))
	if err := s.SetVector(ctx, x, []byte{1, 2, 3, 4}, "m1"); err != nil {
		t.Fatal(err)
	}
	x, _ = s.Get(ctx, "hh", 7, x.ID)
	if x.VectorModel != "m1" {
		t.Fatalf("vector not stored: %+v", x)
	}
	x.Instructions = "different steps"
	x, _ = s.Update(ctx, x)
	if x, _ = s.Get(ctx, "hh", 7, x.ID); x.VectorModel != "m1" {
		t.Fatal("an instructions edit dropped the vector")
	}
	x.WhenToUse = "ordering food"
	s.Update(ctx, x)
	if x, _ = s.Get(ctx, "hh", 7, x.ID); x.VectorModel != "" || x.Vector != nil {
		t.Fatalf("a new when-to-use kept the old vector: %+v", x)
	}
	// A vector computed before an edit isn't stored after it.
	stale := x
	x.Name = "Food"
	s.Update(ctx, x)
	s.SetVector(ctx, stale, []byte{1, 2, 3, 4}, "m1")
	if x, _ = s.Get(ctx, "hh", 7, x.ID); x.VectorModel != "" {
		t.Fatal("a stale vector was stored")
	}
}

func TestValidate(t *testing.T) {
	for _, bad := range []Skill{
		{HouseholdID: "hh", UserID: 7, Name: "", Instructions: "x"},
		{HouseholdID: "hh", UserID: 7, Name: "x", Instructions: " "},
		{HouseholdID: "hh", UserID: 7, Name: "x", Instructions: "x", Visibility: "public"},
		{HouseholdID: "hh", UserID: 7, Name: "x", Instructions: "x", Examples: []string{"a", "b", "c", "d", "e", "f"}},
		{HouseholdID: "", UserID: 7, Name: "x", Instructions: "x"},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("%+v passed", bad)
		}
	}
	ok := Skill{HouseholdID: "hh", UserID: 7, Name: " x ", Instructions: "y", Examples: []string{" a ", ""}}
	if err := ok.Validate(); err != nil || ok.Name != "x" || ok.Visibility != Private || len(ok.Examples) != 1 || ok.Examples[0] != "a" {
		t.Fatalf("%v %+v", err, ok)
	}
}

// S4 (1): a name or alias said in the request, as whole words, picks the skill; the longest wins.
func TestNamed(t *testing.T) {
	list := []Skill{
		{ID: "a", Name: "Groceries"},
		{ID: "b", Name: "Weekly groceries", Aliases: []string{"the big shop"}},
		{ID: "c", Name: "Inbox zero"},
	}
	for req, want := range map[string]string{
		"run my weekly groceries skill":     "b",
		"do the Weekly-Groceries thing now": "b",
		"groceries please":                  "a",
		"time for the big shop":             "b",
		"inbox zero!":                       "c",
		"what's in my inbox":                "",
		"grocery store hours":               "",
	} {
		got, ok := Named(req, list)
		if (want == "") == ok || (ok && got.ID != want) {
			t.Errorf("%q: got %q %v, want %q", req, got.ID, ok, want)
		}
	}
	if got, ok := Find("sk_x", []Skill{{ID: "sk_x", Name: "Y"}}); !ok || got.ID != "sk_x" {
		t.Fatal("by id")
	}
	if got, ok := Find("weekly groceries.", list); !ok || got.ID != "b" {
		t.Fatal("by name, punctuation aside")
	}
	if _, ok := Find("", list); ok {
		t.Fatal("empty matched")
	}
}

func TestOverlap(t *testing.T) {
	s := Skill{Name: "Weekly groceries", WhenToUse: "ordering the weekly groceries from the store", Examples: []string{"order groceries"}}
	if o := Overlap("order my groceries", s); o != 1 {
		t.Fatalf("overlap %v", o)
	}
	if o := Overlap("what's the weather", s); o != 0 {
		t.Fatalf("overlap %v", o)
	}
	if o := Overlap("the a to", s); o != 0 {
		t.Fatalf("stop words only %v", o)
	}
}
