//go:build darwin

package keychain

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeSecurity points security at a script for the test.
func fakeSecurity(t *testing.T, script string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "security")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old, oldTimeout := security, timeout
	security, timeout = p, 10*time.Second
	t.Cleanup(func() { security, timeout = old, oldTimeout })
}

// A security that never answers (no keychain it can reach: it hung in a fenced session) must
// not hang the agent: SetK2 holds the store's lock while it waits.
func TestNativeSecurityThatHangsIsUnavailable(t *testing.T) {
	fakeSecurity(t, "exec sleep 30")
	timeout = 200 * time.Millisecond
	for name, call := range map[string]func() error{
		"Get":    func() error { _, err := native{}.Get("k2-x"); return err },
		"Set":    func() error { return native{}.Set("k2-x", []byte("s")) },
		"Delete": func() error { return native{}.Delete("k2-x") },
	} {
		start := time.Now()
		err := call()
		if !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s = %v, want ErrUnavailable", name, err)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%s took %v", name, d)
		}
	}
}

// Set's error carries what security said (its stderr went to Set's own buffer).
func TestNativeSetErrorKeepsStderr(t *testing.T) {
	fakeSecurity(t, "echo 'User interaction is not allowed.' >&2; exit 51")
	err := native{}.Set("k2-x", []byte("s"))
	if err == nil || !strings.Contains(err.Error(), "User interaction is not allowed") {
		t.Fatal(err)
	}
}
