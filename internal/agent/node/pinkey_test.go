package node

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// Run registers the node's public key with jarvisd once it is reached.
func TestRunRegistersThePublicKey(t *testing.T) {
	f := newFakeJarvisd(t, func(int) int { return 200 })
	r := f.runner()
	r.PublicKey = make([]byte, 32)
	r.PublicKey[0] = 7
	cancel, done := run(r)
	defer func() { cancel(); <-done }()
	select {
	case got := <-f.keys:
		if want := `PUT {"public_key":"BwAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}`; got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no PUT /node/public-key")
	}
}

// A pinned different key (409) or an older jarvisd (404) is final for this run; a 5xx is
// tried again at the next connect.
func TestPinKeyRetriesOnlyWhatCanChange(t *testing.T) {
	for _, tc := range []struct {
		status int
		retry  bool
	}{{200, false}, {409, false}, {404, false}, {502, true}} {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(`{}`))
		}))
		r := &Runner{Creds: Creds{NodeID: "n1", NodeKey: "k"}, Log: quiet, PublicKey: make([]byte, 32)}
		cc := NewCC(srv.URL, r.Creds)
		r.pinKey(context.Background(), cc)
		r.pinKey(context.Background(), cc)
		srv.Close()
		if want := map[bool]int32{false: 1, true: 2}[tc.retry]; calls.Load() != want {
			t.Errorf("%d: %d calls, want %d", tc.status, calls.Load(), want)
		}
	}
}
