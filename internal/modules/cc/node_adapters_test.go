package cc

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestNodeAdapters(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	changed := 0
	e.m.AdaptersChanged = func() { changed++ }
	dir := t.TempDir()
	file := func(name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("gguf"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	e.createNode("n1", "hh1")
	e.createNode("n2", "hh1")
	e.createNode("n3", "hh1")
	a1, a2 := file("n1.gguf"), file("n2.gguf")
	for _, s := range [][3]string{{"n2", "base", a2}, {"n1", "base", a1}, {"n3", "other", file("n3.gguf")}} {
		if err := e.m.SetNodeAdapter(ctx, s[0], s[1], s[2]); err != nil {
			t.Fatal(err)
		}
	}
	if changed != 3 {
		t.Fatalf("AdaptersChanged ran %d times, want 3", changed)
	}

	// Only the adapters trained on this base, by node.
	got := e.m.NodeAdapters(ctx, "base")
	if len(got) != 2 || got[0].NodeID != "n1" || got[0].Path != a1 || got[1].NodeID != "n2" {
		t.Fatal(got)
	}
	// A missing file is skipped; replacing an adapter keeps one row per node.
	if err := e.m.SetNodeAdapter(ctx, "n1", "base", filepath.Join(dir, "gone.gguf")); err != nil {
		t.Fatal(err)
	}
	if got := e.m.NodeAdapters(ctx, "base"); len(got) != 1 || got[0].NodeID != "n2" {
		t.Fatal(got)
	}
	// Removed explicitly, and with its node.
	if err := e.m.SetNodeAdapter(ctx, "n2", "", ""); err != nil {
		t.Fatal(err)
	}
	if got := e.m.NodeAdapters(ctx, "base"); len(got) != 0 {
		t.Fatal(got)
	}
	if _, err := e.d.Write.Exec(`DELETE FROM cc_nodes WHERE node_id = 'n3'`); err != nil {
		t.Fatal(err)
	}
	if got := e.m.NodeAdapters(ctx, "other"); len(got) != 0 {
		t.Fatal(got)
	}
}
