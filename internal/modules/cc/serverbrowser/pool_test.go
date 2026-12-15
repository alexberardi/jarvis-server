package serverbrowser

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/ssrf"
)

// The test binary doubles as a fake Chromium: with FAKE_CHROMIUM set it answers CDP on fds 3/4.
// FAKE_CHROMIUM=nosandbox acts out a kernel without a usable sandbox (unless --no-sandbox).
func TestMain(m *testing.M) {
	if mode := os.Getenv("FAKE_CHROMIUM"); mode != "" {
		fakeChromium(mode)
		return
	}
	os.Exit(m.Run())
}

func fakeChromium(mode string) {
	if mode == "nosandbox" && !slices.Contains(os.Args, "--no-sandbox") {
		fmt.Fprintln(os.Stderr, "[1214/190342.655830:FATAL:zygote_host_impl_linux.cc(145)] No usable sandbox! If you are running on Ubuntu 23.10+ ...")
		os.Exit(1)
	}
	for _, a := range os.Args {
		if p, ok := strings.CutPrefix(a, "--user-data-dir="); ok {
			os.WriteFile(filepath.Join(p, "fake-was-here"), nil, 0o600)
		}
	}
	in, out := os.NewFile(3, "in"), os.NewFile(4, "out")
	r := bufio.NewReader(in)
	for {
		frame, err := r.ReadBytes(0)
		if err != nil {
			os.Exit(0)
		}
		var m struct {
			ID     int64  `json:"id"`
			Method string `json:"method"`
		}
		json.Unmarshal(frame[:len(frame)-1], &m)
		var resp any = map[string]any{"id": m.ID, "result": map[string]any{"product": "HeadlessChrome/159.0.8154.59", "sandbox": !slices.Contains(os.Args, "--no-sandbox")}}
		if m.Method == "Browser.crash" {
			os.Exit(3)
		}
		b, _ := json.Marshal(resp)
		out.Write(append(b, 0))
	}
}

func fakePool(t *testing.T, mode string, noSandbox bool) *Pool {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the pipe isn't supported on Windows")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_CHROMIUM", mode)
	p := NewPool(Config{
		Chromium:  func() (string, bool) { return exe, true },
		Dir:       t.TempDir(),
		NoSandbox: func() bool { return noSandbox },
		Dial:      (&net.Dialer{}).DialContext,
		Log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	t.Cleanup(p.Close)
	return p
}

func TestPoolOneBrowserPerMember(t *testing.T) {
	p := fakePool(t, "ok", false)
	ctx := context.Background()
	a, err := p.Get(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := p.Get(ctx, 1)
	b, err := p.Get(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if again != a || b == a || a.proc.cmd.Process.Pid == b.proc.cmd.Process.Pid {
		t.Fatal("want one browser per member, reused")
	}
	for _, uid := range []string{"1", "2"} {
		dir := filepath.Join(p.cfg.Dir, uid)
		if st, err := os.Stat(filepath.Join(dir, "fake-was-here")); err != nil || st == nil {
			t.Fatalf("member %s's profile isn't its own directory: %v", uid, err)
		}
		if st, _ := os.Stat(dir); st.Mode().Perm() != 0o700 {
			t.Fatalf("profile %s is %v, want owner-only", uid, st.Mode().Perm())
		}
	}
	var v struct {
		Sandbox bool `json:"sandbox"`
	}
	if err := a.Call(ctx, "", "Browser.getVersion", nil, &v); err != nil || !v.Sandbox {
		t.Fatalf("started without the sandbox (%v)", err)
	}
	if _, err := p.Get(ctx, 0); err == nil {
		t.Fatal("a browser with no member")
	}
}

func TestPoolStopsIdleBrowsers(t *testing.T) {
	p := fakePool(t, "ok", false)
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	p.now = func() time.Time { return now }
	ctx := context.Background()
	a, _ := p.Get(ctx, 1)
	p.Get(ctx, 2)
	for _, uid := range []int64{1, 2} { // a download no errand took
		if err := os.MkdirAll(p.Downloads(uid), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p.Downloads(uid), "left.pdf"), []byte("%PDF"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	now = now.Add(DefaultIdle - time.Minute)
	p.Get(ctx, 2) // member 2 used it again
	p.Reap()
	if got := p.Running(); len(got) != 2 {
		t.Fatalf("before Idle: running %v", got)
	}
	now = now.Add(time.Minute)
	p.Reap()
	if got := p.Running(); !slices.Equal(got, []int64{2}) {
		t.Fatalf("after Idle: running %v, want only member 2", got)
	}
	if !a.proc.exited() {
		t.Fatal("the idle browser's process still runs")
	}
	if _, err := os.Stat(p.Downloads(1)); !os.IsNotExist(err) {
		t.Fatalf("the stopped browser's downloads are still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(p.Downloads(2), "left.pdf")); err != nil {
		t.Fatalf("a running browser's downloads went: %v", err)
	}
	if err := a.Call(ctx, "", "Browser.getVersion", nil, nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("a call on a stopped browser: %v", err)
	}
	b, err := p.Get(ctx, 1)
	if err != nil || b == a {
		t.Fatalf("a stopped member's browser doesn't start again: %v", err)
	}
}

func TestPoolRestartsADeadBrowser(t *testing.T) {
	p := fakePool(t, "ok", false)
	ctx := context.Background()
	a, _ := p.Get(ctx, 1)
	a.Call(ctx, "", "Browser.crash", nil, nil)
	<-a.proc.done
	b, err := p.Get(ctx, 1)
	if err != nil || b == a || b.proc.exited() {
		t.Fatalf("after a crash: %v", err)
	}
}

func TestPoolRefusesWithoutSandbox(t *testing.T) {
	p := fakePool(t, "nosandbox", false)
	if _, err := p.Get(context.Background(), 1); !errors.Is(err, ErrNoSandbox) {
		t.Fatalf("no usable sandbox: %v, want ErrNoSandbox", err)
	}
	if len(p.Running()) != 0 {
		t.Fatal("something runs")
	}

	// A superuser allowed it (browser.allow_no_sandbox): it runs, flagged.
	p = fakePool(t, "nosandbox", true)
	b, err := p.Get(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Sandbox bool `json:"sandbox"`
	}
	b.Call(context.Background(), "", "Browser.getVersion", nil, &v)
	if v.Sandbox || !slices.Contains(b.proc.cmd.Args, "--no-sandbox") {
		t.Fatal("allowed without the sandbox, but not started with --no-sandbox")
	}
}

func TestPoolNoChromium(t *testing.T) {
	p := NewPool(Config{Chromium: func() (string, bool) { return "", false }, Dir: t.TempDir()})
	if _, err := p.Get(context.Background(), 1); !errors.Is(err, ErrNoChromium) && !errors.Is(err, ErrUnsupported) {
		t.Fatalf("no Chromium: %v", err)
	}
}

// A browser asked for while Chromium is still downloading waits for it (AwaitChromium) instead of
// failing the errand's first step.
func TestPoolWaitsForChromium(t *testing.T) {
	p := fakePool(t, "ok", false)
	exe := p.cfg.Chromium
	there := false
	p.cfg.Chromium = func() (string, bool) {
		if !there {
			return "", false
		}
		return exe()
	}
	p.cfg.AwaitChromium = func(context.Context) { there = true }
	if _, err := p.Get(context.Background(), 1); err != nil {
		t.Fatalf("after waiting for Chromium: %v", err)
	}
}

func TestPoolNeedsTheNetworkGuard(t *testing.T) {
	p := fakePool(t, "ok", false)
	p.cfg.Dial = nil
	if _, err := p.Get(context.Background(), 1); err == nil || !strings.Contains(err.Error(), "network guard") {
		t.Fatalf("started without the guard: %v", err)
	}
}

func TestChromiumArgsRouteThroughTheProxy(t *testing.T) {
	a := args("/p", "127.0.0.1:9", false)
	for _, want := range []string{"--proxy-server=http://127.0.0.1:9", "--proxy-bypass-list=<-loopback>"} {
		if !slices.Contains(a, want) {
			t.Fatalf("args %v lack %s", a, want)
		}
	}
}

func TestPoolCloseStopsAll(t *testing.T) {
	p := fakePool(t, "ok", false)
	ctx := context.Background()
	a, _ := p.Get(ctx, 1)
	b, _ := p.Get(ctx, 2)
	p.Close()
	if !a.proc.exited() || !b.proc.exited() {
		t.Fatal("Close left a browser running")
	}
	if _, err := p.Get(ctx, 1); !errors.Is(err, ErrClosed) {
		t.Fatalf("Get after Close: %v", err)
	}
}

// TestRealChromium starts the real chrome-headless-shell named by JARVIS_TEST_CHROMIUM and loads
// a page. JARVIS_TEST_CHROMIUM_NO_SANDBOX=1 allows it without the sandbox (a dev box without the
// AppArmor profile).
func TestRealChromium(t *testing.T) {
	bin := os.Getenv("JARVIS_TEST_CHROMIUM")
	if bin == "" {
		t.Skip("JARVIS_TEST_CHROMIUM is unset")
	}
	p := NewPool(Config{
		Chromium:  func() (string, bool) { return bin, true },
		Dir:       t.TempDir(),
		NoSandbox: func() bool { return os.Getenv("JARVIS_TEST_CHROMIUM_NO_SANDBOX") == "1" },
		Dial:      (&ssrf.Fetcher{}).Dialer().DialContext,
	})
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, err := p.Get(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	var tgt struct {
		TargetID string `json:"targetId"`
	}
	if err := b.Call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank"}, &tgt); err != nil {
		t.Fatal(err)
	}
	var att struct {
		SessionID string `json:"sessionId"`
	}
	if err := b.Call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": tgt.TargetID, "flatten": true}, &att); err != nil {
		t.Fatal(err)
	}
	loaded := make(chan struct{}, 1)
	b.OnEvent(func(e Event) {
		if e.Method == "Page.loadEventFired" && e.SessionID == att.SessionID {
			select {
			case loaded <- struct{}{}:
			default:
			}
		}
	})
	if err := b.Call(ctx, att.SessionID, "Page.enable", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := b.Call(ctx, att.SessionID, "Page.navigate", map[string]any{"url": "data:text/html,<title>Hi</title><p>jarvis</p>"}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-loaded:
	case <-ctx.Done():
		t.Fatal("the page never loaded")
	}
	var ev struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	if err := b.Call(ctx, att.SessionID, "Runtime.evaluate", map[string]any{"expression": "document.title + ' ' + document.body.innerText", "returnByValue": true}, &ev); err != nil {
		t.Fatal(err)
	}
	if ev.Result.Value != "Hi jarvis" {
		t.Fatalf("page: %q", ev.Result.Value)
	}

	// The server's own loopback services are out of reach: the proxy refuses them.
	lan := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("the browser reached a loopback server")
		fmt.Fprint(w, "<p>internal</p>")
	}))
	defer lan.Close()
	if err := b.Call(ctx, att.SessionID, "Page.navigate", map[string]any{"url": lan.URL}, nil); err != nil {
		t.Fatal(err)
	}
	select { // the proxy's refusal is a page of its own
	case <-loaded:
	case <-ctx.Done():
		t.Fatal("the refused page never loaded")
	}
	if err := b.Call(ctx, att.SessionID, "Runtime.evaluate", map[string]any{"expression": "document.body.innerText", "returnByValue": true}, &ev); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(ev.Result.Value, "internal") {
		t.Fatalf("loopback page loaded: %q", ev.Result.Value)
	}
}
