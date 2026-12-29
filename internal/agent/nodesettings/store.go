package nodesettings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/alexberardi/jarvis-server/internal/agent/keychain"
)

// Files in the agent's config dir, next to node.json. Both carry the node id they belong to: a
// new sign-in (another node id) starts without the previous node's key, secrets and data. K2
// is in k2.json only where the OS has no keychain (OpenStoreKeyring).
const (
	K2File       = "k2.json"
	SettingsFile = "node-settings.json"
)

// K2 is this node's settings key as the relay delivered it.
type K2 struct {
	NodeID    string `json:"node_id"`
	K2        string `json:"k2"` // base64url, 32 bytes
	Kid       string `json:"kid"`
	CreatedAt string `json:"created_at"`
}

// Store holds the node's K2 and its settings: command secrets (keyed by key, scope and, for
// scope "user", the user), the disabled commands and the commands' stored data. Everything is
// in 0600 JSON files, K2 in the OS keychain where there is one (OpenStoreKeyring). Safe for
// concurrent use.
type Store struct {
	dir    string
	nodeID string
	kr     keychain.Keyring // nil: K2 is in k2.json
	log    *slog.Logger

	mu     sync.Mutex
	k2     *K2
	key    []byte
	s      settingsFile
	sealed bool // Seal: a factory reset is wiping the files
}

// ErrSealed is a write to a sealed store.
var ErrSealed = errors.New("nodesettings: the node is being reset")

// Seal makes every later write fail with ErrSealed without touching the files: a factory reset
// is wiping them, and a write landing between the wipe and the reboot would bring one back.
func (st *Store) Seal() {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.sealed = true
}

type secret struct {
	Key       string `json:"key"`
	Scope     string `json:"scope"`
	UserID    *int64 `json:"user_id,omitempty"`
	Value     string `json:"value"`
	ValueType string `json:"value_type,omitempty"`
}

type record struct {
	Data      Object     `json:"data"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// Seq orders a command's records by first save, as the Pi's command_data rows come back
	// in insertion order (an upsert keeps its place).
	Seq int64 `json:"seq,omitempty"`
}

type settingsFile struct {
	NodeID   string   `json:"node_id"`
	Secrets  []secret `json:"secrets"`
	Disabled []string `json:"disabled_commands"`
	// DisabledFastPaths are the fast-path patterns turned off (the fast_path_registry push),
	// as "command/pattern_id": sparse, enabled is the default (N:'s disabled_fast_paths table).
	DisabledFastPaths []string `json:"disabled_fast_paths,omitempty"`
	// NoContextSharing are the commands switched out of sharing with call plans (the
	// context_sharing push, "Share with phone calls"): sparse, sharing is the default
	// (docs/decisions/2026-11-05-call-plan-node-context.md).
	NoContextSharing []string                     `json:"context_sharing_disabled,omitempty"`
	Data             map[string]map[string]record `json:"command_data"`
	NextSeq          int64                        `json:"next_seq,omitempty"`
	// SealedSeen are the sealed writes applied lately (request id → sealed_at), so a replay is
	// refused (ApplySealed); older than SealedMaxAge they are dropped.
	SealedSeen map[string]int64 `json:"sealed_seen,omitempty"`
	// SignInRefused is why a sealed sign-in in SealedSeen was refused (request id → message).
	SignInRefused map[string]string `json:"sign_in_refused,omitempty"`
}

// OpenStore loads the store for nodeID from dir, with K2 in k2.json. Files written for another
// node (an earlier sign-in) are removed, so their key, secrets and data never reach the new node.
func OpenStore(dir, nodeID string) (*Store, error) { return OpenStoreKeyring(dir, nodeID, nil, nil) }

// OpenStoreKeyring is OpenStore with K2 in kr, the OS keychain (decision
// 2026-12-22-desktop-agent-local-secrets-and-k2-keychain): a k2.json of this node is moved into
// it (read back before the file goes). Where kr has no keychain, or can't be read or written
// this run, K2 stays in the 0600 k2.json, with a warning. kr nil is OpenStore.
func OpenStoreKeyring(dir, nodeID string, kr keychain.Keyring, log *slog.Logger) (*Store, error) {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	st := &Store{dir: dir, nodeID: nodeID, s: settingsFile{NodeID: nodeID}, log: log}
	if err := st.loadK2(kr); err != nil {
		return nil, err
	}
	var s settingsFile
	switch err := readJSON(filepath.Join(dir, SettingsFile), &s); {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	case s.NodeID != nodeID:
		if err := os.Remove(filepath.Join(dir, SettingsFile)); err != nil {
			return nil, err
		}
	default:
		st.s = s
	}
	return st, nil
}

// loadK2 reads K2 from k2.json and kr and moves a file's key into kr.
func (st *Store) loadK2(kr keychain.Keyring) error {
	path := filepath.Join(st.dir, K2File)
	var file *K2
	var k K2
	switch err := readJSON(path, &k); {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return err
	case k.NodeID != st.nodeID:
		if err := os.Remove(path); err != nil {
			return err
		}
	default:
		if _, err := DecodeKey(k.K2); err != nil {
			return fmt.Errorf("%s: %w", K2File, err)
		}
		file = &k
	}
	if kr == nil {
		return st.useK2(file)
	}
	acct := keychain.Account(st.dir)
	var stored *K2
	b, err := kr.Get(acct)
	switch {
	case errors.Is(err, keychain.ErrUnavailable):
		st.log.Warn("k2: this computer has no OS keychain; the settings key stays in "+K2File+" (0600)", "err", err)
		return st.useK2(file)
	case errors.Is(err, keychain.ErrNotFound):
	case err != nil && file == nil:
		st.log.Warn("k2: couldn't read the OS keychain; this run has no settings key until the phone sends it again", "err", err)
		return nil
	case err != nil:
		st.log.Warn("k2: couldn't read the OS keychain; the settings key is in "+K2File+" (0600) this run", "err", err)
		return st.useK2(file)
	default:
		var kk K2
		if json.Unmarshal(b, &kk) != nil || kk.NodeID != st.nodeID {
			// Another node's key (an earlier sign-in), or not one of ours: it never reaches this node.
			if err := kr.Delete(acct); err != nil {
				st.log.Warn("k2: couldn't delete an earlier key from the OS keychain", "err", err)
			}
		} else if _, err := DecodeKey(kk.K2); err != nil {
			return fmt.Errorf("keychain K2: %w", err)
		} else {
			stored = &kk
		}
	}
	st.kr = kr
	if file == nil {
		return st.useK2(stored)
	}
	// A k2.json of this node is newer than the keychain's (a run without one wrote it): move it.
	if err := st.putKeyring(*file); err != nil {
		st.log.Warn("k2: couldn't move the settings key into the OS keychain; it stays in "+K2File+" (0600)", "err", err)
		st.kr = nil
		return st.useK2(file)
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	st.log.Info("k2: moved the settings key from " + K2File + " into the OS keychain")
	return st.useK2(file)
}

func (st *Store) useK2(k *K2) error {
	if k == nil {
		return nil
	}
	key, err := DecodeKey(k.K2)
	if err != nil {
		return err
	}
	st.k2, st.key = k, key
	return nil
}

// putKeyring stores k in the keychain and reads it back.
func (st *Store) putKeyring(k K2) error {
	b, err := json.Marshal(k)
	if err != nil {
		return err
	}
	acct := keychain.Account(st.dir)
	if err := st.kr.Set(acct, b); err != nil {
		return err
	}
	got, err := st.kr.Get(acct)
	if err != nil {
		return err
	}
	if !bytes.Equal(got, b) {
		return errors.New("the keychain item reads back different")
	}
	return nil
}

// ForgetKeyringK2 deletes dir's K2 from kr (a factory reset, uninstall --purge). A computer with
// no keychain, or no key in it, is no error.
func ForgetKeyringK2(kr keychain.Keyring, dir string) error {
	if err := kr.Delete(keychain.Account(dir)); err != nil && !errors.Is(err, keychain.ErrUnavailable) {
		return err
	}
	return nil
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// Numbers stay exact (a command's record may hold integers past 2^53).
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// writeJSON writes 0600 in a 0700 dir, atomically (as node.SaveCreds).
func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".settings-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Key is K2, or nil when none was provisioned.
func (st *Store) Key() []byte {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.key
}

// HasK2 says whether K2 is stored (the heartbeat's needs_k2 is its negation).
func (st *Store) HasK2() bool { return st.Key() != nil }

// SaveK2 validates and stores K2 (replacing any earlier one, as save_k2 does).
func (st *Store) SaveK2(k2, kid, createdAt string) error {
	key, err := DecodeKey(k2)
	if err != nil {
		return err
	}
	k := K2{NodeID: st.nodeID, K2: k2, Kid: kid, CreatedAt: createdAt}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.sealed {
		return ErrSealed
	}
	path := filepath.Join(st.dir, K2File)
	if st.kr != nil {
		err := st.putKeyring(k)
		if err == nil {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			st.k2, st.key = &k, key
			return nil
		}
		// The next start moves it into the keychain.
		st.log.Warn("k2: couldn't store the settings key in the OS keychain; it is in "+K2File+" (0600) for now", "err", err)
	}
	if err := writeJSON(path, k); err != nil {
		return err
	}
	st.k2, st.key = &k, key
	return nil
}

// ForgetK2 deletes K2 from the keychain, disk and memory (a reset from the web app, decision
// 2026-12-06-k2-reset); the stored settings stay. Forgetting a key that isn't there is no error.
func (st *Store) ForgetK2() error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.sealed {
		return ErrSealed
	}
	if st.kr != nil {
		if err := ForgetKeyringK2(st.kr, st.dir); err != nil {
			return err
		}
	}
	if err := os.Remove(filepath.Join(st.dir, K2File)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	st.k2, st.key = nil, nil
	return nil
}

func (st *Store) saveLocked() error {
	if st.sealed {
		return ErrSealed
	}
	st.s.NodeID = st.nodeID
	return writeJSON(filepath.Join(st.dir, SettingsFile), st.s)
}

func sameUser(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// userFor keeps a user id only for scope "user", as the Python node's secret service does.
func userFor(scope string, uid *int64) *int64 {
	if scope != "user" {
		return nil
	}
	return uid
}

func (st *Store) findLocked(key, scope string, uid *int64) int {
	for i, s := range st.s.Secrets {
		if s.Key == key && s.Scope == scope && sameUser(s.UserID, uid) {
			return i
		}
	}
	return -1
}

// Secret is a stored secret's value ("" when unset).
func (st *Store) Secret(key, scope string, uid *int64) string {
	st.mu.Lock()
	defer st.mu.Unlock()
	if i := st.findLocked(key, scope, userFor(scope, uid)); i >= 0 {
		return st.s.Secrets[i].Value
	}
	return ""
}

// SecretRow is one stored secret as N:'s secret_service returns it (models.secret.Secret).
type SecretRow struct {
	Key       string `json:"key"`
	Scope     string `json:"scope"`
	UserID    *int64 `json:"user_id"`
	Value     string `json:"value"`
	ValueType string `json:"value_type"`
}

// Secrets are the stored secrets of scope, as N:'s SecretRepository.get_all: a user's only
// when scope is "user" and uid is set, otherwise every one of that scope (all users' for "user").
func (st *Store) Secrets(scope string, uid *int64) []SecretRow {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := []SecretRow{}
	for _, s := range st.s.Secrets {
		if s.Scope != scope || (scope == "user" && uid != nil && !sameUser(s.UserID, uid)) {
			continue
		}
		vt := s.ValueType
		if vt == "" {
			vt = "string"
		}
		out = append(out, SecretRow{Key: s.Key, Scope: s.Scope, UserID: s.UserID, Value: s.Value, ValueType: vt})
	}
	return out
}

// ScopeOf is the scope a key is already stored under without a user, as get_secret_scope.
func (st *Store) ScopeOf(key string) string {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, s := range st.s.Secrets {
		if s.Key == key && s.UserID == nil {
			return s.Scope
		}
	}
	return ""
}

// SetSecret stores a value; "" deletes it (mobile clears a secret by pushing "").
func (st *Store) SetSecret(key, value, scope, valueType string, uid *int64) error {
	uid = userFor(scope, uid)
	st.mu.Lock()
	defer st.mu.Unlock()
	i := st.findLocked(key, scope, uid)
	switch {
	case value == "" && i < 0:
		return nil
	case value == "":
		st.s.Secrets = append(st.s.Secrets[:i], st.s.Secrets[i+1:]...)
	case i >= 0:
		st.s.Secrets[i].Value = value
		if valueType != "" {
			st.s.Secrets[i].ValueType = valueType
		}
	default:
		st.s.Secrets = append(st.s.Secrets, secret{Key: key, Scope: scope, UserID: uid, Value: value, ValueType: valueType})
	}
	return st.saveLocked()
}

// DeleteSecret removes a secret.
func (st *Store) DeleteSecret(key, scope string, uid *int64) error {
	return st.SetSecret(key, "", scope, "", uid)
}

// ForgetSecret removes a key in every scope, for every user (a removed package's settings).
func (st *Store) ForgetSecret(key string) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := st.s.Secrets[:0:0]
	for _, s := range st.s.Secrets {
		if s.Key != key {
			out = append(out, s)
		}
	}
	if len(out) == len(st.s.Secrets) {
		return nil
	}
	st.s.Secrets = out
	return st.saveLocked()
}

// Enabled says whether a command is offered (the command_registry config push).
func (st *Store) Enabled(command string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, c := range st.s.Disabled {
		if c == command {
			return false
		}
	}
	return true
}

// SetEnabled turns a command on or off.
func (st *Store) SetEnabled(command string, on bool) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := st.s.Disabled[:0:0]
	for _, c := range st.s.Disabled {
		if c != command {
			out = append(out, c)
		}
	}
	if !on {
		out = append(out, command)
	}
	st.s.Disabled = out
	return st.saveLocked()
}

// FastPathEnabled says whether a command's fast-path pattern is on.
func (st *Store) FastPathEnabled(command, patternID string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return !slices.Contains(st.s.DisabledFastPaths, command+"/"+patternID)
}

// SetFastPathEnabled turns a command's fast-path pattern on or off.
// ContextShared reports whether command answers context queries (call plans): on unless the
// household switched it off.
func (st *Store) ContextShared(command string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return !slices.Contains(st.s.NoContextSharing, command)
}

// SetContextShared switches command's sharing with call plans on or off.
func (st *Store) SetContextShared(command string, on bool) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := slices.DeleteFunc(slices.Clone(st.s.NoContextSharing), func(c string) bool { return c == command })
	if !on {
		out = append(out, command)
	}
	st.s.NoContextSharing = out
	return st.saveLocked()
}

func (st *Store) SetFastPathEnabled(command, patternID string, on bool) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	key := command + "/" + patternID
	out := slices.DeleteFunc(slices.Clone(st.s.DisabledFastPaths), func(k string) bool { return k == key })
	if !on {
		out = append(out, key)
	}
	st.s.DisabledFastPaths = out
	return st.saveLocked()
}

// --- command data (JarvisStorage's save/get/get_all/delete/delete_all) ---

func live(r record, now time.Time) bool { return r.ExpiresAt == nil || r.ExpiresAt.After(now) }

// Record is one stored command-data row.
type Record struct {
	Key       string
	Data      Object // a copy: changing it doesn't change the store
	ExpiresAt *time.Time
}

// SaveData upserts a record (an update keeps the record's place in the order).
func (st *Store) SaveData(command, key string, data Object, expires *time.Time) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.putLocked(command, key, data, expires)
	return st.saveLocked()
}

func (st *Store) putLocked(command, key string, data Object, expires *time.Time) {
	if st.s.Data == nil {
		st.s.Data = map[string]map[string]record{}
	}
	if st.s.Data[command] == nil {
		st.s.Data[command] = map[string]record{}
	}
	r, ok := st.s.Data[command][key]
	if !ok {
		st.s.NextSeq++
		r.Seq = st.s.NextSeq
	}
	r.Data, r.ExpiresAt = data.Clone(), expires
	st.s.Data[command][key] = r
}

// Data is a copy of a live record; false when there is none.
func (st *Store) Data(command, key string, now time.Time) (Object, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if r, ok := st.s.Data[command][key]; ok && live(r, now) {
		return r.Data.Clone(), true
	}
	return Object{}, false
}

// Records is every live record of a command, in the order they were first saved.
func (st *Store) Records(command string, now time.Time) []Record {
	st.mu.Lock()
	defer st.mu.Unlock()
	rows := st.s.Data[command]
	keys := make([]string, 0, len(rows))
	for k, r := range rows {
		if live(r, now) {
			keys = append(keys, k)
		}
	}
	slices.SortFunc(keys, func(a, b string) int {
		if c := rows[a].Seq - rows[b].Seq; c != 0 {
			if c < 0 {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})
	out := make([]Record, 0, len(keys))
	for _, k := range keys {
		r := rows[k]
		out = append(out, Record{Key: k, Data: r.Data.Clone(), ExpiresAt: r.ExpiresAt})
	}
	return out
}

// UpdateData overlays patch on a live record that ok accepts, atomically ({**existing,
// **patch}), and returns the merged record. The record keeps its expiry. found is false for a
// missing, expired or refused record.
func (st *Store) UpdateData(command, key string, patch Object, now time.Time, ok func(Object) bool) (merged Object, found bool, err error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	r, exists := st.s.Data[command][key]
	if !exists || !live(r, now) || !ok(r.Data) {
		return Object{}, false, nil
	}
	merged = r.Data.Clone()
	for _, k := range patch.keys {
		merged.Set(k, patch.vals[k])
	}
	st.putLocked(command, key, merged, r.ExpiresAt)
	return merged.Clone(), true, st.saveLocked()
}

// DeleteData removes one record and says whether it existed.
func (st *Store) DeleteData(command, key string) (bool, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, ok := st.s.Data[command][key]; !ok {
		return false, nil
	}
	delete(st.s.Data[command], key)
	return true, st.saveLocked()
}

// DeleteAllData removes a command's records and returns how many there were.
func (st *Store) DeleteAllData(command string) (int, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	n := len(st.s.Data[command])
	if n == 0 {
		return 0, nil
	}
	delete(st.s.Data, command)
	return n, st.saveLocked()
}
