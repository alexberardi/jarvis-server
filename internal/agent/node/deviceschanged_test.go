package node

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"
)

// A burst of changes goes out as one POST after the wait, each device once, at most 50 a POST.
func TestDevicesChangedBatches(t *testing.T) {
	var mu sync.Mutex
	var posts [][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			EntityIDs []string `json:"entity_ids"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		if r.URL.Path != "/api/v0/node/device-state-changed" || r.Header.Get("X-API-Key") == "" {
			t.Errorf("%s %s", r.URL.Path, r.Header)
		}
		mu.Lock()
		posts = append(posts, b.EntityIDs)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	cc := NewCC(srv.URL, Creds{NodeID: "n1", NodeKey: "k1", ConfigURL: srv.URL})
	var timers []func()
	var waits []time.Duration
	dc := &DevicesChanged{CC: func() *CC { return cc }, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		After: func(d time.Duration, f func()) { waits = append(waits, d); timers = append(timers, f) }}

	dc.Changed("sensor.bedroom")
	dc.Changed("")
	dc.Changed("climate.hall")
	dc.Changed("sensor.bedroom")
	if len(timers) != 1 || waits[0] != devicesChangedWait {
		t.Fatalf("one batch: %d timers %v", len(timers), waits)
	}
	timers[0]()
	if !reflect.DeepEqual(posts, [][]string{{"sensor.bedroom", "climate.hall"}}) {
		t.Fatalf("posts: %v", posts)
	}

	// 51 devices at once: two POSTs.
	for i := range 51 {
		dc.Changed(fmt.Sprintf("sensor.s%d", i))
	}
	timers[1]()
	if len(posts) != 3 || len(posts[1]) != 50 || !reflect.DeepEqual(posts[2], []string{"sensor.s50"}) {
		t.Fatalf("chunks: %d posts", len(posts))
	}

	// Not connected: dropped, nothing queued for later.
	dc.CC = func() *CC { return nil }
	dc.Changed("sensor.bedroom")
	timers[2]()
	dc.CC = func() *CC { return cc }
	dc.Changed("climate.hall")
	timers[3]()
	if len(posts) != 4 || !reflect.DeepEqual(posts[3], []string{"climate.hall"}) {
		t.Fatalf("after reconnecting: %v", posts[3:])
	}
}
