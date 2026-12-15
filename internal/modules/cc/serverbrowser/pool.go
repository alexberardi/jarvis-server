// Package serverbrowser runs Jarvis's own browser (docs/autonomy/ALWAYS-ON.md G5,
// docs/decisions/2026-12-14-server-browser.md): a headless Chromium per member, each with its own
// profile, so a sign-in is never used for another member's errand. A member's browser starts when
// something needs it and stops after Idle unused.
package serverbrowser

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultIdle is how long a member's browser stays up unused (decision 2).
const DefaultIdle = 10 * time.Minute

// Errors Get returns; the callers tell the member which.
var (
	// ErrNoChromium: there's no Chromium yet (still downloading, or the download failed).
	ErrNoChromium = errors.New("Jarvis's own browser isn't installed yet")
	// ErrNoSandbox: the kernel won't let Chromium sandbox itself (decision Q7: no sandbox, no
	// browser, unless a superuser allows it). `sudo jarvisd doctor --fix` adds the AppArmor profile.
	ErrNoSandbox = errors.New("Jarvis's own browser can't run safely on this server: Chromium's sandbox isn't available here (run `sudo jarvisd doctor --fix` on the server)")
	// ErrUnsupported: this server's OS can't run it yet.
	ErrUnsupported = errors.New("Jarvis's own browser doesn't run on this server's operating system yet")
)

// Config is what a Pool runs.
type Config struct {
	// Chromium is the binary (llm.Module.ChromiumPath); false when there is none.
	Chromium func() (string, bool)
	// AwaitChromium blocks while a Chromium download is under way (until it ends or ctx does), so
	// a browser asked for right after the switch went on starts once it's there. Nil: no wait.
	AwaitChromium func(ctx context.Context)
	// Dir holds a profile directory per member, Dir/<user id> (owner-only).
	Dir string
	// Idle is how long a browser stays up unused (default DefaultIdle).
	Idle time.Duration
	// NoSandbox reports whether a superuser allowed running without Chromium's sandbox where it
	// can't run (browser.allow_no_sandbox). Nil: never.
	NoSandbox func() bool
	// Dial is the only way the browsers reach the network (jarvisd's SSRF guard: public
	// addresses only). Required: without it no browser starts.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	Log  *slog.Logger
}

// Pool is the running browsers, one per member.
type Pool struct {
	cfg Config
	now func() time.Time

	mu     sync.Mutex
	open   map[int64]*Browser
	proxy  *proxy
	closed bool
}

// Downloads is the folder a member's browser saves downloads in (beside the profile, not in it).
func (p *Pool) Downloads(userID int64) string {
	return filepath.Join(p.cfg.Dir, strconv.FormatInt(userID, 10)+"-downloads")
}

// NewPool returns a pool with nothing running.
func NewPool(cfg Config) *Pool {
	if cfg.Idle <= 0 {
		cfg.Idle = DefaultIdle
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	return &Pool{cfg: cfg, now: time.Now, open: map[int64]*Browser{}}
}

// Browser is one member's running Chromium.
type Browser struct {
	*Conn
	UserID int64

	proc *process
	pool *Pool
	mu   sync.Mutex
	used time.Time
}

// Touch marks the browser used now, which keeps it up for another Idle.
func (b *Browser) Touch() {
	now := b.pool.now()
	b.mu.Lock()
	b.used = now
	b.mu.Unlock()
}

func (b *Browser) lastUsed() time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used
}

// Get returns the member's browser, starting it when it isn't running (or died), and marks it
// used.
// shortcut: one lock over every start, so two members starting at once wait for each other (a
// second or two); a per-member lock if that ever shows.
func (p *Pool) Get(ctx context.Context, userID int64) (*Browser, error) {
	if userID <= 0 {
		return nil, errors.New("serverbrowser: a browser belongs to a member")
	}
	if p.cfg.AwaitChromium != nil {
		p.cfg.AwaitChromium(ctx) // before the lock: a download must not hold up other members
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, ErrClosed
	}
	if b := p.open[userID]; b != nil {
		if !b.proc.exited() {
			b.Touch()
			return b, nil
		}
		delete(p.open, userID)
	}
	b, err := p.start(ctx, userID)
	if err != nil {
		return nil, err
	}
	p.open[userID] = b
	return b, nil
}

// Stop stops the member's browser, if it runs.
func (p *Pool) Stop(userID int64) {
	p.mu.Lock()
	b := p.open[userID]
	delete(p.open, userID)
	p.mu.Unlock()
	if b != nil {
		b.proc.stop()
	}
}

// Running lists the members whose browser is up.
func (p *Pool) Running() []int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []int64
	for uid, b := range p.open {
		if !b.proc.exited() {
			out = append(out, uid)
		}
	}
	return out
}

// Reap stops the browsers unused for Idle (and forgets dead ones). Run calls it every minute.
func (p *Pool) Reap() {
	now := p.now()
	p.mu.Lock()
	var stale []*Browser
	for uid, b := range p.open {
		if b.proc.exited() || now.Sub(b.lastUsed()) >= p.cfg.Idle {
			stale = append(stale, b)
			delete(p.open, uid)
		}
	}
	p.mu.Unlock()
	for _, b := range stale {
		p.cfg.Log.Info("serverbrowser: stopping an idle browser", "user", b.UserID)
		b.proc.stop()
		// What no finished errand took (a run counts the files it downloads itself, after it
		// started or carried on): nothing would ever attach it.
		_ = os.RemoveAll(p.Downloads(b.UserID))
	}
}

// Run reaps idle browsers until ctx ends, then stops them all.
func (p *Pool) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			p.Close()
			return
		case <-t.C:
			p.Reap()
		}
	}
}

// Close stops every browser; Get fails after it.
func (p *Pool) Close() {
	p.mu.Lock()
	p.closed = true
	open := p.open
	p.open = map[int64]*Browser{}
	px := p.proxy
	p.proxy = nil
	p.mu.Unlock()
	if px != nil {
		px.close()
	}
	for _, b := range open {
		b.proc.stop()
	}
}

// args are Chromium's flags for a member's profile, its network through proxyAddr. No
// --no-sandbox unless noSandbox.
func args(profile, proxyAddr string, noSandbox bool) []string {
	a := []string{
		"--proxy-server=http://" + proxyAddr,
		"--proxy-bypass-list=<-loopback>", // loopback through the proxy too (which refuses it)
		"--force-webrtc-ip-handling-policy=disable_non_proxied_udp",
		"--remote-debugging-pipe",
		"--user-data-dir=" + profile,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-sync",
		"--password-store=basic",
		"--window-size=1280,800",
	}
	if runtime.GOOS == "darwin" {
		a = append(a, "--use-mock-keychain")
	}
	if noSandbox {
		a = append(a, "--no-sandbox")
	}
	return append(a, "about:blank")
}

// noSandboxMsg is how Chromium says the kernel won't let it sandbox itself.
const noSandboxMsg = "No usable sandbox"

func (p *Pool) start(ctx context.Context, userID int64) (*Browser, error) {
	if !pipeSupported {
		// shortcut: --remote-debugging-pipe needs inherited fds 3 and 4, which Go can't pass on
		// Windows; a Windows server needs a handle-based pipe before it can run the browser.
		return nil, ErrUnsupported
	}
	bin, ok := "", false
	if p.cfg.Chromium != nil {
		bin, ok = p.cfg.Chromium()
	}
	if !ok {
		return nil, ErrNoChromium
	}
	if p.cfg.Dial == nil {
		return nil, errors.New("serverbrowser: no network guard")
	}
	if p.proxy == nil {
		px, err := startProxy(p.cfg.Dial, p.cfg.Log)
		if err != nil {
			return nil, fmt.Errorf("serverbrowser: proxy: %w", err)
		}
		p.proxy = px
	}
	profile := filepath.Join(p.cfg.Dir, strconv.FormatInt(userID, 10))
	if err := os.MkdirAll(profile, 0o700); err != nil {
		return nil, fmt.Errorf("serverbrowser: profile: %w", err)
	}
	b, out, err := p.launch(ctx, bin, profile, userID, false)
	if err != nil && strings.Contains(out, noSandboxMsg) {
		if p.cfg.NoSandbox == nil || !p.cfg.NoSandbox() {
			p.cfg.Log.Warn("serverbrowser: Chromium's sandbox isn't available; not starting it", "user", userID)
			return nil, ErrNoSandbox
		}
		p.cfg.Log.Warn("serverbrowser: running WITHOUT Chromium's sandbox (browser.allow_no_sandbox)", "user", userID)
		b, out, err = p.launch(ctx, bin, profile, userID, true)
	}
	if err != nil {
		if out != "" {
			return nil, fmt.Errorf("serverbrowser: start: %w: %s", err, lastLine(out))
		}
		return nil, fmt.Errorf("serverbrowser: start: %w", err)
	}
	p.cfg.Log.Info("serverbrowser: started", "user", userID, "pid", b.proc.cmd.Process.Pid)
	return b, nil
}

// launch starts Chromium and waits for it to answer Browser.getVersion; on failure it returns
// what Chromium printed.
func (p *Pool) launch(ctx context.Context, bin, profile string, userID int64, noSandbox bool) (*Browser, string, error) {
	proc, conn, err := startProcess(bin, args(profile, p.proxy.addr(), noSandbox))
	if err != nil {
		return nil, "", err
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var v struct {
		Product string `json:"product"`
	}
	if err := conn.Call(cctx, "", "Browser.getVersion", nil, &v); err != nil {
		proc.stop()
		return nil, proc.output(), err
	}
	b := &Browser{Conn: conn, UserID: userID, proc: proc, pool: p}
	b.Touch()
	return b, "", nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// process is a running Chromium and its stderr tail.
type process struct {
	cmd  *exec.Cmd
	done chan struct{}
	out  *tail
}

func (p *process) exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

func (p *process) output() string {
	<-p.done
	return p.out.String()
}

// stop asks Chromium to quit, then kills its process group after 5 s.
func (p *process) stop() {
	if p.exited() {
		return
	}
	terminate(p.cmd)
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
		kill(p.cmd)
		<-p.done
	}
}

// tail keeps the last 8 KiB written to it.
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if n := len(t.b); n > 8<<10 {
		t.b = t.b[n-8<<10:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}
