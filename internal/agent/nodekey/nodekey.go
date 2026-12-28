// Package nodekey is the node's own X25519 key pair (docs/SETUP-PARITY.md, Q1 b): the web and
// the phone seal secrets to its public half, which jarvisd pins per node on first sight; the
// private half never leaves this computer. It is kept like K2 (decision
// 2026-12-22-desktop-agent-local-secrets-and-k2-keychain): in the OS keychain, else in a 0600
// node_key.json in the state dir. A key is bound to the node id it was made for, so a new
// enrolment (always a new node id) gets a new key; sign-out, factory reset and uninstall --purge
// delete it (Forget).
package nodekey

import (
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/alexberardi/jarvis-server/internal/agent/keychain"
)

// File is the key's file in the state dir where there is no keychain.
const File = "node_key.json"

type stored struct {
	NodeID     string `json:"node_id"`
	PrivateKey string `json:"private_key"` // base64, the raw 32-byte X25519 scalar
}

// Account names dir's node key in the keychain (K2's is keychain.Account).
func Account(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	sum := sha256.Sum256([]byte(filepath.Clean(dir)))
	return "nodekey-" + hex.EncodeToString(sum[:8])
}

// Load returns nodeID's key from kr or dir's node_key.json, and makes and keeps one when there
// is none (or only another node's, which is deleted). kr nil, or a computer without a keychain,
// keeps it in the file. A keychain that answers but can't be read is an error: making a new key
// then would make jarvisd refuse it (pinned), so this run goes without one.
func Load(dir, nodeID string, kr keychain.Keyring, log *slog.Logger) (*ecdh.PrivateKey, error) {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	useKR := kr != nil
	if useKR {
		b, err := kr.Get(Account(dir))
		switch {
		case errors.Is(err, keychain.ErrUnavailable):
			useKR = false
		case errors.Is(err, keychain.ErrNotFound):
		case err != nil:
			return nil, fmt.Errorf("node key: the OS keychain: %w", err)
		default:
			if k, ok := decode(b, nodeID); ok {
				return k, nil
			}
			if err := kr.Delete(Account(dir)); err != nil {
				return nil, fmt.Errorf("node key: deleting an earlier key: %w", err)
			}
		}
	}
	path := filepath.Join(dir, File)
	switch b, err := os.ReadFile(path); {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if k, ok := decode(b, nodeID); ok {
			return k, nil
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(stored{NodeID: nodeID, PrivateKey: base64.StdEncoding.EncodeToString(k.Bytes())})
	if err != nil {
		return nil, err
	}
	if useKR {
		err := kr.Set(Account(dir), b)
		if err == nil {
			return k, nil
		}
		log.Warn("node key: couldn't store it in the OS keychain; it goes in "+File+" (0600)", "err", err)
	} else {
		log.Info("node key: this computer has no OS keychain; it is kept in " + File + " (0600)")
	}
	return k, writeFile(path, b)
}

// decode is b's key when it was made for nodeID.
func decode(b []byte, nodeID string) (*ecdh.PrivateKey, bool) {
	var s stored
	if json.Unmarshal(b, &s) != nil || s.NodeID != nodeID {
		return nil, false
	}
	raw, err := base64.StdEncoding.DecodeString(s.PrivateKey)
	if err != nil {
		return nil, false
	}
	k, err := ecdh.X25519().NewPrivateKey(raw)
	return k, err == nil
}

// writeFile writes b 0600 in a 0700 dir, through a temp file so a crash leaves no half key.
func writeFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Forget deletes dir's node key from kr and the file (sign-out, factory reset, uninstall
// --purge). It reports whether there was one. No keychain, or no key, is no error.
func Forget(dir string, kr keychain.Keyring) (bool, error) {
	had := false
	var errs []error
	if kr != nil {
		_, err := kr.Get(Account(dir))
		switch {
		case err == nil:
			had = true
			if err := kr.Delete(Account(dir)); err != nil {
				errs = append(errs, err)
			}
		case errors.Is(err, keychain.ErrNotFound), errors.Is(err, keychain.ErrUnavailable):
		default:
			errs = append(errs, err)
		}
	}
	switch err := os.Remove(filepath.Join(dir, File)); {
	case err == nil:
		had = true
	case !errors.Is(err, os.ErrNotExist):
		errs = append(errs, err)
	}
	return had, errors.Join(errs...)
}
