package nodesettings

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/agent/keychain"
)

var otherKey = b64([]byte("fedcba9876543210fedcba9876543210"))

func writeK2File(t *testing.T, dir string, k K2) {
	t.Helper()
	if err := writeJSON(filepath.Join(dir, K2File), k); err != nil {
		t.Fatal(err)
	}
}

func putItem(t *testing.T, kr *keychain.Memory, dir string, k K2) {
	t.Helper()
	b, _ := json.Marshal(k)
	if err := kr.Set(keychain.Account(dir), b); err != nil {
		t.Fatal(err)
	}
}

func itemOf(t *testing.T, kr *keychain.Memory, dir string) (K2, bool) {
	t.Helper()
	b, err := kr.Get(keychain.Account(dir))
	if errors.Is(err, keychain.ErrNotFound) || errors.Is(err, keychain.ErrUnavailable) {
		return K2{}, false
	}
	if err != nil {
		t.Fatal(err)
	}
	var k K2
	if err := json.Unmarshal(b, &k); err != nil {
		t.Fatal(err)
	}
	return k, true
}

func fileExists(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, K2File))
	return err == nil
}

// Where K2 lives after OpenStoreKeyring, for each starting point: moved from k2.json into the
// keychain, kept in the file (with a warning) where there is no keychain or it fails, and
// another node's key dropped from either place.
func TestOpenStoreKeyringMovesK2(t *testing.T) {
	mine := K2{NodeID: "n1", K2: testKey, Kid: "k2-a", CreatedAt: "2026-10-14T00:00:00Z"}
	newer := K2{NodeID: "n1", K2: otherKey, Kid: "k2-b", CreatedAt: "2026-12-01T00:00:00Z"}
	theirs := K2{NodeID: "n0", K2: otherKey, Kid: "k2-old", CreatedAt: "2026-09-01T00:00:00Z"}
	for _, tc := range []struct {
		name        string
		file, item  *K2
		unavailable bool
		failGet     error
		failSet     error
		wantKid     string // "" no K2
		wantFile    bool
		wantItem    bool
		itemKid     string // the item's kid, where it isn't wantKid
		wantLog     string
	}{
		{name: "fresh computer", wantKid: ""},
		{name: "k2.json moves into the keychain", file: &mine, wantKid: "k2-a", wantItem: true, wantLog: "moved the settings key"},
		{name: "already in the keychain", item: &mine, wantKid: "k2-a", wantItem: true},
		{name: "a newer k2.json replaces the keychain's", file: &newer, item: &mine, wantKid: "k2-b", wantItem: true},
		{name: "no keychain: the file stays", file: &mine, unavailable: true, wantKid: "k2-a", wantFile: true, wantLog: "no OS keychain"},
		{name: "keychain write fails: the file stays", file: &mine, failSet: errors.New("locked"), wantKid: "k2-a", wantFile: true, wantLog: "couldn't move"},
		{name: "keychain read fails: the file stays", file: &mine, failGet: errors.New("locked"), wantKid: "k2-a", wantFile: true, wantLog: "is in k2.json (0600) this run"},
		{name: "keychain read fails after the move: no key this run", item: &mine, failGet: errors.New("locked"), wantKid: "", wantItem: true, itemKid: "k2-a", wantLog: "this run has no settings key"},
		{name: "another node's file is dropped", file: &theirs, item: &mine, wantKid: "k2-a", wantItem: true},
		{name: "another node's item is dropped", item: &theirs, wantKid: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			kr := &keychain.Memory{}
			if tc.file != nil {
				writeK2File(t, dir, *tc.file)
			}
			if tc.item != nil {
				putItem(t, kr, dir, *tc.item)
			}
			kr.Unavailable, kr.FailGet, kr.FailSet = tc.unavailable, tc.failGet, tc.failSet
			var logs bytes.Buffer
			st, err := OpenStoreKeyring(dir, "n1", kr, slog.New(slog.NewTextHandler(&logs, nil)))
			if err != nil {
				t.Fatal(err)
			}
			kid := ""
			if st.k2 != nil {
				kid = st.k2.Kid
			}
			if kid != tc.wantKid || st.HasK2() != (tc.wantKid != "") {
				t.Fatalf("kid %q, want %q", kid, tc.wantKid)
			}
			if fileExists(dir) != tc.wantFile {
				t.Errorf("k2.json there: %v, want %v", fileExists(dir), tc.wantFile)
			}
			kr.Unavailable, kr.FailGet, kr.FailSet = false, nil, nil
			item, ok := itemOf(t, kr, dir)
			itemKid := tc.wantKid
			if tc.itemKid != "" {
				itemKid = tc.itemKid
			}
			if ok != tc.wantItem || (ok && item.Kid != itemKid) {
				t.Errorf("keychain item %+v (%v), want kid %q (%v)", item, ok, itemKid, tc.wantItem)
			}
			if !strings.Contains(logs.String(), tc.wantLog) {
				t.Errorf("log %q lacks %q", logs.String(), tc.wantLog)
			}
		})
	}
}

// SaveK2 and ForgetK2 go to the keychain; a restart reads the key back; the file never appears.
func TestKeyringSaveForgetAndReopen(t *testing.T) {
	dir, kr := t.TempDir(), &keychain.Memory{}
	st, err := OpenStoreKeyring(dir, "n1", kr, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveK2(testKey, "k2-a", "2026-12-22T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	if fileExists(dir) || kr.Len() != 1 {
		t.Fatalf("file %v, items %d", fileExists(dir), kr.Len())
	}
	again, err := OpenStoreKeyring(dir, "n1", kr, nil)
	if err != nil || !bytes.Equal(again.Key(), st.Key()) {
		t.Fatalf("reopen: %v", err)
	}
	// A new sign-in (another node id) never sees it, and drops it.
	if other, _ := OpenStoreKeyring(dir, "n2", kr, nil); other.HasK2() || kr.Len() != 0 {
		t.Fatalf("another node: has K2 %v, items %d", other.HasK2(), kr.Len())
	}
	if err := again.SaveK2(testKey, "k2-a", ""); err != nil {
		t.Fatal(err)
	}
	if err := again.ForgetK2(); err != nil || again.HasK2() || kr.Len() != 0 || fileExists(dir) {
		t.Fatalf("forget: %v, items %d", err, kr.Len())
	}
}

// A keychain that refuses a write this run: K2 goes to the file, and the next start moves it.
func TestSaveK2FallsBackToTheFile(t *testing.T) {
	dir, kr := t.TempDir(), &keychain.Memory{}
	st, _ := OpenStoreKeyring(dir, "n1", kr, nil)
	kr.FailSet = errors.New("locked")
	if err := st.SaveK2(testKey, "k2-a", ""); err != nil || !fileExists(dir) {
		t.Fatalf("save: %v, file %v", err, fileExists(dir))
	}
	kr.FailSet = nil
	again, err := OpenStoreKeyring(dir, "n1", kr, nil)
	if err != nil || !again.HasK2() || fileExists(dir) || kr.Len() != 1 {
		t.Fatalf("reopen: %v, file %v, items %d", err, fileExists(dir), kr.Len())
	}
}

func TestForgetKeyringK2(t *testing.T) {
	dir, kr := t.TempDir(), &keychain.Memory{}
	putItem(t, kr, dir, K2{NodeID: "n1", K2: testKey})
	if err := ForgetKeyringK2(kr, dir); err != nil || kr.Len() != 0 {
		t.Fatal(err, kr.Len())
	}
	if err := ForgetKeyringK2(&keychain.Memory{Unavailable: true}, dir); err != nil {
		t.Fatal("no keychain is no error:", err)
	}
}
