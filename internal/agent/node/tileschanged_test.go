package node

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"
)

type tiledTools struct{}

func (tiledTools) Available(context.Context) []ToolDef {
	return []ToolDef{
		{Name: "shopping_list", Command: map[string]any{"board_tiles": []any{map[string]any{"id": "items"}}}},
		{Name: "weather", Command: map[string]any{"board_tiles": []any{map[string]any{"id": "now"}}}},
		{Name: "calculate", Command: map[string]any{}},
	}
}

func (tiledTools) Call(context.Context, string, map[string]any, Request) (map[string]any, bool) {
	return nil, false
}

// A turn's commands go out as one POST, after the wait, and only those that offer tiles.
func TestTilesChangedBatchesTiledCommands(t *testing.T) {
	var mu sync.Mutex
	var posts [][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Commands []string }
		_ = json.NewDecoder(r.Body).Decode(&b)
		if r.URL.Path != "/api/v0/node/tiles-changed" || r.Header.Get("X-API-Key") == "" {
			t.Errorf("%s %s", r.URL.Path, r.Header)
		}
		mu.Lock()
		posts = append(posts, b.Commands)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	cc := NewCC(srv.URL, Creds{NodeID: "n1", NodeKey: "k1", ConfigURL: srv.URL})
	var timers []func()
	var waits []time.Duration
	tc := &TilesChanged{CC: func() *CC { return cc }, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		After: func(d time.Duration, f func()) { waits = append(waits, d); timers = append(timers, f) }}
	tc.Changed("weather") // before the tools are known: dropped
	timers[0]()
	timers, waits = nil, nil
	tc.SetTiled(TiledCommands(tiledTools{}))

	ctx := WithChanged(context.Background(), tc.Changed)
	Changed(ctx, "shopping_list")
	tc.Changed("calculate")
	tc.Changed("shopping_list")
	tc.Changed("weather")
	Changed(context.Background(), "weather") // no reporter: nothing
	if len(timers) != 1 || waits[0] != tilesChangedWait {
		t.Fatalf("one batch: %d timers %v", len(timers), waits)
	}
	timers[0]()
	tc.Changed("calculate") // a new batch with nothing tiled: no POST
	timers[1]()
	if !reflect.DeepEqual(posts, [][]string{{"shopping_list", "weather"}}) {
		t.Fatalf("posts: %v", posts)
	}

	// Not connected: dropped, nothing queued for later.
	tc.CC = func() *CC { return nil }
	tc.Changed("weather")
	timers[2]()
	if len(posts) != 1 {
		t.Fatalf("posted while not connected: %v", posts)
	}
}
