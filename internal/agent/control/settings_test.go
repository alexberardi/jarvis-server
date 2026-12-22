package control

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestSettingsDoesNotTreatPermissionFailureAsStopped(t *testing.T) {
	_, err := AskSettings(func() (net.Conn, error) { return nil, os.ErrPermission }, nil)
	if err == nil || errors.Is(err, ErrNotRunning) {
		t.Fatalf("unsafe fallback: %v", err)
	}
	_, err = AskSettings(func() (net.Conn, error) { return nil, os.ErrNotExist }, nil)
	if !errors.Is(err, ErrNotRunning) {
		t.Fatal(err)
	}
}

// pipes is a Listener of in-memory connections (net.Pipe): no socket to bind.
type pipes struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipes() *pipes { return &pipes{conns: make(chan net.Conn), closed: make(chan struct{})} }

func (p *pipes) Accept() (net.Conn, error) {
	select {
	case c := <-p.conns:
		return c, nil
	case <-p.closed:
		return nil, net.ErrClosed
	}
}
func (p *pipes) Close() error   { p.once.Do(func() { close(p.closed) }); return nil }
func (p *pipes) Addr() net.Addr { return &net.UnixAddr{Name: "pipe", Net: "unix"} }
func (p *pipes) dial() (net.Conn, error) {
	a, b := net.Pipe()
	p.conns <- b
	return a, nil
}

// The secrets commands carry their values to the agent and its JSON answer back, past the
// 64 KiB a request may have (setup guides).
func TestAskSecrets(t *testing.T) {
	ln := newPipes()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var mu sync.Mutex
	var got []string
	go func() {
		defer close(done)
		_ = ServeRequests(ctx, ln, func(cmd string, v map[string]any) (string, error) {
			mu.Lock()
			got = append(got, fmt.Sprint(cmd, " ", v))
			mu.Unlock()
			if v["BAD"] != nil {
				return "", errors.New("no package on this computer has the setting")
			}
			return `{"packages":[],"guide":"` + strings.Repeat("x", 100<<10) + `"}`, nil
		}, "v1")
	}()
	t.Cleanup(func() { cancel(); <-done })
	r, err := AskSecrets(ln.dial, nil)
	if err != nil || len(r.Answer) < 100<<10 {
		t.Fatalf("get: %v, %d bytes", err, len(r.Answer))
	}
	if _, err := AskSecrets(ln.dial, map[string]any{"KEY": "v"}); err != nil {
		t.Fatal(err)
	}
	var rej *RejectedError
	if _, err := AskSecrets(ln.dial, map[string]any{"BAD": "v"}); !errors.As(err, &rej) {
		t.Fatalf("refused: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"secrets-get map[]", "secrets-set map[KEY:v]", "secrets-set map[BAD:v]"}; !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
}
