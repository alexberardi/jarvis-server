package node

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"
)

// Board tiles changed (docs/PACKAGE-TILES.md P9): after one of a command's runs here (a voice
// turn, a fast path, a chat, a routine step), or when a package or built-in says so (a timer
// ringing), the node tells jarvisd which commands' tiles may show something new, so a board
// someone is looking at catches up in seconds instead of at its refresh time.

type changedKey struct{}

// WithChanged carries where a Director reports a command it ran (TilesChanged.Changed).
func WithChanged(ctx context.Context, f func(command string)) context.Context {
	return context.WithValue(ctx, changedKey{}, f)
}

// Changed reports that command ran, to the reporter WithChanged set (none: nothing).
func Changed(ctx context.Context, command string) {
	if f, _ := ctx.Value(changedKey{}).(func(string)); f != nil {
		f(command)
	}
}

// tilesChangedWait batches the commands a turn runs into one POST.
const tilesChangedWait = 500 * time.Millisecond

// TilesChanged posts the commands whose tiles changed to /node/tiles-changed, batched. Only
// commands that offer board tiles are sent.
type TilesChanged struct {
	CC    func() *CC                  // nil or a nil client: not connected, dropped
	After func(time.Duration, func()) // nil: time.AfterFunc
	Log   *slog.Logger

	mu      sync.Mutex
	tiled   func(ctx context.Context) []string // the commands that offer tiles now; nil: none yet
	pending []string
}

// SetTiled says which commands offer tiles (TiledCommands); until then nothing is sent.
func (t *TilesChanged) SetTiled(f func(ctx context.Context) []string) {
	t.mu.Lock()
	t.tiled = f
	t.mu.Unlock()
}

// Changed queues command; the batch goes out tilesChangedWait after the first.
func (t *TilesChanged) Changed(command string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if slices.Contains(t.pending, command) {
		return
	}
	t.pending = append(t.pending, command)
	if len(t.pending) > 1 {
		return
	}
	after := t.After
	if after == nil {
		after = func(d time.Duration, f func()) { time.AfterFunc(d, f) }
	}
	after(tilesChangedWait, t.flush)
}

func (t *TilesChanged) flush() {
	t.mu.Lock()
	cmds, tiledNow := t.pending, t.tiled
	t.pending = nil
	t.mu.Unlock()
	if tiledNow == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tiled := tiledNow(ctx)
	cmds = slices.DeleteFunc(cmds, func(c string) bool { return !slices.Contains(tiled, c) })
	var cc *CC
	if t.CC != nil {
		cc = t.CC()
	}
	if len(cmds) == 0 || cc == nil {
		return
	}
	// Best effort: a missed one costs only the tile's refresh time.
	if err := cc.Do(ctx, http.MethodPost, "/api/v0/node/tiles-changed", map[string]any{"commands": cmds}, nil); err != nil {
		t.Log.Debug("tiles changed not sent", "commands", cmds, "err", err)
	}
}

// TiledCommands is the commands in tools that declare board tiles.
func TiledCommands(tools Toolset) func(context.Context) []string {
	return func(ctx context.Context) []string {
		var out []string
		for _, d := range tools.Available(ctx) {
			if l, _ := d.Command["board_tiles"].([]any); len(l) > 0 {
				out = append(out, d.Name)
			}
		}
		return out
	}
}
