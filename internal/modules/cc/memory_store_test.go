package cc

import (
	"context"
	"testing"
)

func TestEmbedMemoSharesTheTurnsEmbedding(t *testing.T) {
	me := newMemEnv(t)
	ctx := withEmbedMemo(context.Background())
	a, _ := me.m.embedOne(ctx, "bins tonight", embedTimeout)
	b, _ := me.m.embedOne(ctx, "bins tonight", embedTimeout)
	me.emb.mu.Lock()
	calls := me.emb.calls
	me.emb.mu.Unlock()
	if a == nil || len(a) != len(b) || calls != 1 {
		t.Fatalf("embed calls %d, vectors %d/%d; want one call shared", calls, len(a), len(b))
	}
	if c, _ := me.m.embedOne(ctx, "something else", embedTimeout); c == nil {
		t.Fatal("another text should embed")
	}
}
