package keychain

import (
	"errors"
	"os"
	"testing"
)

func TestAccountIsPerDirAndShellSafe(t *testing.T) {
	a, b := Account("/home/u/.config/jarvis-agent"), Account("/home/u/.config/jarvis-agent-dev/x")
	if a == b || len(a) != len("k2-")+16 {
		t.Fatal(a, b)
	}
	if Account("/home/u/.config/jarvis-agent/") != a {
		t.Fatal("trailing slash names another item")
	}
}

func TestMemory(t *testing.T) {
	m := &Memory{}
	if _, err := m.Get("a"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := m.Set("a", []byte("s")); err != nil {
		t.Fatal(err)
	}
	if b, err := m.Get("a"); err != nil || string(b) != "s" {
		t.Fatal(b, err)
	}
	if err := m.Delete("a"); err != nil || m.Len() != 0 {
		t.Fatal(err)
	}
	m.Unavailable = true
	if _, err := m.Get("a"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

// The real store: JARVIS_KEYCHAIN_NATIVE=1 go test -run TestNative ./internal/agent/keychain/
// (adds, reads, replaces and deletes one throwaway item).
func TestNativeRoundTrip(t *testing.T) {
	if os.Getenv("JARVIS_KEYCHAIN_NATIVE") != "1" {
		t.Skip("set JARVIS_KEYCHAIN_NATIVE=1 to use this computer's keychain")
	}
	k, acct := Native(), "k2-nativetest"
	t.Cleanup(func() { _ = k.Delete(acct) })
	if _, err := k.Get(acct); !errors.Is(err, ErrNotFound) {
		t.Fatal("before:", err)
	}
	for _, v := range []string{`{"k2":"first"}`, `{"k2":"second / + ="}`} {
		if err := k.Set(acct, []byte(v)); err != nil {
			t.Fatal(err)
		}
		if b, err := k.Get(acct); err != nil || string(b) != v {
			t.Fatal(string(b), err)
		}
	}
	if err := k.Delete(acct); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Get(acct); !errors.Is(err, ErrNotFound) {
		t.Fatal("after:", err)
	}
	if err := k.Delete(acct); err != nil {
		t.Fatal("deleting twice:", err)
	}
}
