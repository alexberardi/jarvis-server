package livetest

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// fakeT records how a check ended; Fatalf and Skipf stop it as the real ones do (by panic here).
type fakeT struct {
	testing.TB
	logs        int
	end, reason string
}

type stopped struct{}

func (f *fakeT) Helper()             {}
func (f *fakeT) Logf(string, ...any) { f.logs++ }
func (f *fakeT) Fatalf(format string, a ...any) {
	f.end, f.reason = "fail", fmt.Sprintf(format, a...)
	panic(stopped{})
}
func (f *fakeT) Skipf(format string, a ...any) {
	f.end, f.reason = "skip", fmt.Sprintf(format, a...)
	panic(stopped{})
}

func run(f *fakeT, fn func()) {
	defer func() {
		if r := recover(); r != nil && r != (stopped{}) {
			panic(r)
		}
	}()
	fn()
}

func TestRetry(t *testing.T) {
	RetryWait = 0
	t.Run("passes on a later attempt", func(t *testing.T) {
		f, n := &fakeT{TB: t}, 0
		run(f, func() {
			(&Busy{}).Retry(f, 3, func() error {
				if n++; n < 3 {
					return errors.New("text instead of a tool call")
				}
				return nil
			})
		})
		if f.end != "" || n != 3 || f.logs != 2 {
			t.Fatalf("end %q after %d attempts, %d logs", f.end, n, f.logs)
		}
	})
	t.Run("a failure every attempt fails", func(t *testing.T) {
		f, n := &fakeT{TB: t}, 0
		b := &Busy{}
		b.last.Store(http.StatusBadRequest)
		run(f, func() { b.Retry(f, 3, func() error { n++; return errors.New("unsupported parameter") }) })
		if f.end != "fail" || n != 3 || f.reason != "unsupported parameter" {
			t.Fatalf("end %q %q after %d attempts", f.end, f.reason, n)
		}
	})
}

func TestBusyFatalf(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(map[string]int{"/busy": 529, "/limit": 429, "/bad": 400}[r.URL.Path])
	}))
	defer srv.Close()
	for path, want := range map[string]string{"/busy": "skip", "/limit": "skip", "/bad": "fail", "/down": "skip"} {
		b := &Busy{}
		url := srv.URL + path
		if path == "/down" {
			url = "http://127.0.0.1:1/" // nothing listens: a transport error, no status
		}
		if resp, err := b.Client().Get(url); err == nil {
			resp.Body.Close()
		}
		f := &fakeT{TB: t}
		run(f, func() { b.Fatalf(f, "check failed") })
		if f.end != want {
			t.Errorf("%s: %s, want %s (%s)", path, f.end, want, f.reason)
		}
	}
}

// A provider that never answers is cut off before the tests' own client gives up on jarvisd
// (cc's testClient, 30 s), so the check fails with an error Retry can retry and then skip.
func TestBusyClientTimesOut(t *testing.T) {
	hang := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-hang }))
	defer srv.Close()
	defer close(hang)
	old := ProviderTimeout
	ProviderTimeout = 50 * time.Millisecond
	defer func() { ProviderTimeout = old }()
	b := &Busy{}
	if resp, err := b.Client().Get(srv.URL); err == nil {
		resp.Body.Close()
		t.Fatal("a hung provider answered")
	}
	f := &fakeT{TB: t}
	run(f, func() { b.Fatalf(f, "check failed") })
	if f.end != "skip" {
		t.Errorf("%s, want skip (%s)", f.end, f.reason)
	}
	if old >= 30*time.Second {
		t.Errorf("ProviderTimeout %v is not under cc's 30 s test client", old)
	}
}
