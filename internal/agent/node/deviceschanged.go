package node

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"
)

// Device state changed (docs/CHART-TILES.md C3): a package's device manager or protocol says a
// device changed (the SDK's device_state_changed), and the node tells jarvisd, which reads the
// device at once if a chart records it.

// devicesChangedWait batches a burst of changes (a cloud push naming several devices) into one
// POST; devicesChangedMax is the most one POST names (the server's limit).
const (
	devicesChangedWait = time.Second
	devicesChangedMax  = 50
)

// DevicesChanged posts the entity ids that changed to /node/device-state-changed, batched.
type DevicesChanged struct {
	CC    func() *CC                  // nil or a nil client: not connected, dropped
	After func(time.Duration, func()) // nil: time.AfterFunc
	Log   *slog.Logger

	mu      sync.Mutex
	pending []string
}

// Changed queues entityID; the batch goes out devicesChangedWait after the first.
func (d *DevicesChanged) Changed(entityID string) {
	if entityID == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if slices.Contains(d.pending, entityID) {
		return
	}
	d.pending = append(d.pending, entityID)
	if len(d.pending) > 1 {
		return
	}
	after := d.After
	if after == nil {
		after = func(w time.Duration, f func()) { time.AfterFunc(w, f) }
	}
	after(devicesChangedWait, d.flush)
}

func (d *DevicesChanged) flush() {
	d.mu.Lock()
	ids := d.pending
	d.pending = nil
	d.mu.Unlock()
	var cc *CC
	if d.CC != nil {
		cc = d.CC()
	}
	if cc == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for chunk := range slices.Chunk(ids, devicesChangedMax) {
		// Best effort: a missed one costs only the wait for the 5-minute reading.
		if err := cc.Do(ctx, http.MethodPost, "/api/v0/node/device-state-changed", map[string]any{"entity_ids": chunk}, nil); err != nil {
			d.Log.Debug("device state changed not sent", "entity_ids", chunk, "err", err)
		}
	}
}
