// Package livetest names the cloud providers the live tests run against (llm's
// TestRemoteLive, cc's TestCloudLive): each one whose JARVIS_TEST_<NAME>_KEY is set, with
// JARVIS_TEST_<NAME>_MODEL and _URL overriding its default model and URL (a gateway). The endpoint is resolved the way a
// remote label's is (engine.NormalizeBaseURL, engine.RemoteAPI with auto), so a test sees
// what a user who pasted the provider's URL gets. CI: .github/workflows/cloud-live.yml.
package livetest

import (
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/llm/engine"
)

// Provider is one cloud endpoint to test.
type Provider struct {
	Name, BaseURL, API, Key, Model string
}

var providers = []struct{ name, env, url, model string }{
	{"anthropic", "ANTHROPIC", "https://api.anthropic.com", "claude-haiku-4-5-20251001"},
	{"openai", "OPENAI", "https://api.openai.com/v1", "gpt-6-luna"},
	{"gemini", "GEMINI", "https://generativelanguage.googleapis.com", "gemini-3.1-flash-lite"},
}

// Providers are the providers with a key set, in a fixed order.
func Providers() []Provider {
	var out []Provider
	for _, p := range providers {
		key := os.Getenv("JARVIS_TEST_" + p.env + "_KEY")
		if key == "" {
			continue
		}
		model := p.model
		if m := os.Getenv("JARVIS_TEST_" + p.env + "_MODEL"); m != "" {
			model = m
		}
		url := p.url
		if u := os.Getenv("JARVIS_TEST_" + p.env + "_URL"); u != "" {
			url = u
		}
		out = append(out, Provider{Name: p.name, BaseURL: engine.NormalizeBaseURL(url),
			API: engine.RemoteAPI(engine.APIAuto, url), Key: key, Model: model})
	}
	return out
}

// Busy remembers the provider's last HTTP status, so a check that fails while the provider
// is still refusing after jarvisd's retries (429, 5xx: Google's "experiencing high demand")
// or not answering at all (a timeout, a reset connection) skips instead: that is the
// provider's capacity, not a request it rejected.
type Busy struct{ last atomic.Int32 }

// unreachable is Busy's status for a request that got no HTTP answer.
const unreachable = -1

// ProviderTimeout bounds each provider request. It is under the tests' own client timeout on
// jarvisd (cc's testClient, 30 s), so a provider that hangs fails the check with an error
// Retry retries (and then skips as unreachable) instead of the test client failing it outright.
var ProviderTimeout = 20 * time.Second

// Client is the HTTP client for the llm.Service under test.
func (b *Busy) Client() *http.Client {
	return &http.Client{Timeout: ProviderTimeout, Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			b.last.Store(unreachable)
			return nil, err
		}
		b.last.Store(int32(resp.StatusCode))
		return resp, nil
	})}
}

// Fatalf fails the test, or skips it when the provider's last answer was 429 or 5xx.
func (b *Busy) Fatalf(t testing.TB, format string, args ...any) {
	t.Helper()
	if s := b.last.Load(); s == http.StatusTooManyRequests || s >= 500 || s == unreachable {
		t.Skipf("provider overloaded (HTTP %d after retries, -1: no answer), skipped: "+format, append([]any{s}, args...)...)
	}
	t.Fatalf(format, args...)
}

// RetryWait is the pause before each retry of a check, times the attempt.
var RetryWait = 2 * time.Second

// Retry runs check until it passes, at most attempts times, logging each failure, then fails
// with the last one (through Fatalf, so a provider still overloaded skips). It absorbs what a
// live model does now and then: an overload inside a 200 stream, a timeout, an answer in text
// where it usually calls the tool. A request the provider refuses, or a call jarvisd mangles,
// fails every attempt, so it still fails the test.
func (b *Busy) Retry(t testing.TB, attempts int, check func() error) {
	t.Helper()
	var err error
	for i := 1; i <= attempts; i++ {
		if err = check(); err == nil {
			return
		}
		t.Logf("attempt %d of %d failed: %v", i, attempts, err)
		if i < attempts {
			time.Sleep(time.Duration(i) * RetryWait)
		}
	}
	b.Fatalf(t, "%v", err)
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
