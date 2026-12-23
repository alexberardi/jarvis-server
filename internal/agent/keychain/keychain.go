// Package keychain keeps a small secret in the OS's credential store: the macOS login keychain
// (/usr/bin/security), the Windows Credential Manager (advapi32 Cred*, DPAPI-protected for
// the user) and the freedesktop Secret Service on Linux (GNOME Keyring, KWallet) over D-Bus.
// No cgo. Where none is reachable (a Pi with no desktop session, another OS) every call answers
// ErrUnavailable and the caller keeps its own file (decision
// docs/decisions/2026-12-22-desktop-agent-local-secrets-and-k2-keychain.md).
package keychain

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
)

// Service names every item the agent keeps (the keychain item's "where", Secret Service's
// service attribute, the credential's target prefix).
const Service = "jarvis-agent-k2"

var (
	// ErrUnavailable: this computer has no credential store the agent can use.
	ErrUnavailable = errors.New("keychain: no OS keychain available")
	// ErrNotFound: the store has no item for the account.
	ErrNotFound = errors.New("keychain: no such item")
)

// Keyring is one credential store. Accounts are short ASCII names without spaces (Account).
type Keyring interface {
	Get(account string) ([]byte, error)
	Set(account string, secret []byte) error
	Delete(account string) error // deleting what isn't there is no error
}

// Account names the item for a config dir, so several agents (dev instances) on one user keep
// one key each.
func Account(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	sum := sha256.Sum256([]byte(filepath.Clean(dir)))
	return "k2-" + hex.EncodeToString(sum[:8])
}

// Native is this OS's credential store (it may answer ErrUnavailable).
func Native() Keyring { return native{} }
