package nodekey

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/agent/keychain"
)

func TestLoadKeepsOneKeyInTheKeychain(t *testing.T) {
	dir := t.TempDir()
	kr := &keychain.Memory{}
	k1, err := Load(dir, "n1", kr, nil)
	if err != nil {
		t.Fatal(err)
	}
	if kr.Len() != 1 {
		t.Fatalf("keychain items = %d, want 1", kr.Len())
	}
	if _, err := os.Stat(filepath.Join(dir, File)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a keychain computer wrote %s: %v", File, err)
	}
	k2, err := Load(dir, "n1", kr, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(k1.Bytes(), k2.Bytes()) {
		t.Fatal("a second Load made another key")
	}
	if len(k1.PublicKey().Bytes()) != 32 {
		t.Fatalf("public key is %d bytes", len(k1.PublicKey().Bytes()))
	}
}

func TestLoadWithoutAKeychainUsesA0600File(t *testing.T) {
	dir := t.TempDir()
	for _, kr := range []keychain.Keyring{nil, &keychain.Memory{Unavailable: true}} {
		k1, err := Load(dir, "n1", kr, nil)
		if err != nil {
			t.Fatal(err)
		}
		fi, err := os.Stat(filepath.Join(dir, File))
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
			t.Fatalf("mode = %v, want 0600", fi.Mode().Perm())
		}
		k2, err := Load(dir, "n1", kr, nil)
		if err != nil || !bytes.Equal(k1.Bytes(), k2.Bytes()) {
			t.Fatalf("reload: %v, same=%v", err, err == nil && bytes.Equal(k1.Bytes(), k2.Bytes()))
		}
	}
}

func TestLoadFallsBackToTheFileWhenTheKeychainWontStore(t *testing.T) {
	dir := t.TempDir()
	kr := &keychain.Memory{FailSet: errors.New("locked")}
	if _, err := Load(dir, "n1", kr, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, File)); err != nil {
		t.Fatalf("no file: %v", err)
	}
}

func TestLoadRefusesWhenTheKeychainCantBeRead(t *testing.T) {
	// A new key here would be refused by jarvisd (pinned): no key this run instead.
	if _, err := Load(t.TempDir(), "n1", &keychain.Memory{FailGet: errors.New("dbus")}, nil); err == nil {
		t.Fatal("Load made a key past an unreadable keychain")
	}
}

func TestANewEnrolmentGetsANewKey(t *testing.T) {
	for _, kr := range []keychain.Keyring{&keychain.Memory{}, nil} {
		dir := t.TempDir()
		k1, err := Load(dir, "old-node", kr, nil)
		if err != nil {
			t.Fatal(err)
		}
		k2, err := Load(dir, "new-node", kr, nil)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(k1.Bytes(), k2.Bytes()) {
			t.Fatal("the new node id kept the old key")
		}
	}
}

func TestForgetDeletesBoth(t *testing.T) {
	dir := t.TempDir()
	kr := &keychain.Memory{}
	if _, err := Load(dir, "n1", kr, nil); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(filepath.Join(dir, File), []byte("{}")); err != nil {
		t.Fatal(err)
	}
	had, err := Forget(dir, kr)
	if err != nil || !had {
		t.Fatalf("Forget = %v, %v", had, err)
	}
	if kr.Len() != 0 {
		t.Fatal("the keychain item stayed")
	}
	if _, err := os.Stat(filepath.Join(dir, File)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the file stayed")
	}
	if had, err := Forget(dir, &keychain.Memory{Unavailable: true}); err != nil || had {
		t.Fatalf("Forget of nothing = %v, %v", had, err)
	}
}
