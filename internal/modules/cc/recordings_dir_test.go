package cc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/porch"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/blob"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// readOnlyDir is a folder jarvisd can't write in; the test skips as root (root writes anyway).
func readOnlyDir(t *testing.T) string {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root can write in a read-only folder")
	}
	d := filepath.Join(t.TempDir(), "ro")
	if err := os.Mkdir(d, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(d, 0o700) })
	return d
}

// The Recordings folder takes only an absolute path to an existing folder jarvisd can write in,
// stored clean; "" is the default. A household admin can't set it (it is a path on the server).
func TestRecordingsDirSetting(t *testing.T) {
	e := newEnv(t, envOpts{noMQTT: true})
	ctx := context.Background()
	sc := settings.Scope{HouseholdID: "hh1"}
	tmp := t.TempDir()
	file := filepath.Join(tmp, "a-file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"relative/clips", filepath.Join(tmp, "missing"), file, readOnlyDir(t)} {
		if err := e.m.Settings().Set(ctx, settingRecordingsDir, bad, sc); !errors.Is(err, settings.ErrInvalidValue) {
			t.Fatalf("%q: %v, want invalid", bad, err)
		}
	}
	if err := e.m.Settings().Set(ctx, settingRecordingsDir, tmp+"/./", sc); err != nil {
		t.Fatal(err)
	}
	if got := e.m.recordingsDir(ctx, "hh1"); got != tmp {
		t.Fatalf("stored %q, want %q", got, tmp)
	}
	if err := e.m.Settings().Set(ctx, settingRecordingsDir, "", sc); err != nil {
		t.Fatal(err)
	}
	e.m.deps.Config.Home = "/var/lib/jarvisd"
	if got := e.m.recordingsDir(ctx, "hh1"); got != "/var/lib/jarvisd/recordings" {
		t.Fatalf("default %q", got)
	}

	admin := e.auth.addUser(1, "hh1", authn.RoleAdmin)
	e.do("PUT", "/api/v0/mobile/household/hh1/settings/"+settingRecordingsDir, map[string]any{"value": tmp}, bearer(admin)).want(404)
}

// The folder picker lists the server's folders, never files: a link to a folder is listed, a
// folder jarvisd can't read is not, and it says whether jarvisd can write where it is. Only a
// superuser may browse.
func TestServerFoldersListsFoldersOnly(t *testing.T) {
	e := newEnv(t, envOpts{noMQTT: true})
	admin := e.auth.addUser(1, "hh1", authn.RoleAdmin)
	super := e.auth.addUser(9, "", "")
	e.auth.users[super] = authn.User{ID: 9, IsSuperuser: true}

	root := t.TempDir()
	for _, d := range []string{"clips", "media/tv"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "secret.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "media"), filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "secret.txt"), filepath.Join(root, "file-link")); err != nil {
		t.Fatal(err)
	}
	want := "clips,linked,media"
	if os.Geteuid() != 0 {
		if err := os.Mkdir(filepath.Join(root, "locked"), 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(filepath.Join(root, "locked"), 0o700) })
	}

	q := "/api/v0/server-folders?path=" + root
	e.do("GET", q, nil, bearer(admin)).want(403)
	e.do("GET", "/api/v0/recordings-folder?household_id=hh1", nil, bearer(admin)).want(403)
	r := e.do("GET", q, nil, bearer(super)).want(200).json()
	var got []string
	for _, d := range r["dirs"].([]any) {
		got = append(got, d.(string))
	}
	real, _ := filepath.EvalSymlinks(root)
	if strings.Join(got, ",") != want || r["path"] != real || r["parent"] != filepath.Dir(real) || r["writable"] != true {
		t.Fatalf("listing %+v", r)
	}
	if strings.Contains(string(e.do("GET", q, nil, bearer(super)).body), "secret") {
		t.Fatal("a file name was listed")
	}
	e.do("GET", "/api/v0/server-folders?path=relative", nil, bearer(super)).want(400)
	e.do("GET", "/api/v0/server-folders?path="+filepath.Join(root, "secret.txt"), nil, bearer(super)).want(400)
	// The root has no parent. Checked without listing the real '/': on a Mac its autofs mounts
	// (/net, /home) can block a stat for minutes.
	if got := parentOf(filepath.VolumeName(root) + string(filepath.Separator)); got != "" {
		t.Fatalf("the root's parent %q", got)
	}
	if os.Geteuid() != 0 {
		ro := readOnlyDir(t)
		if r := e.do("GET", "/api/v0/server-folders?path="+ro, nil, bearer(super)).want(200).json(); r["writable"] != false {
			t.Fatalf("a read-only folder: %+v", r)
		}
	}

	// No path starts at the household's folder (the default here, made by no clip yet: the
	// nearest folder above it).
	e.m.deps.Config.Home = filepath.Join(root, "media", "jarvisd")
	if r := e.do("GET", "/api/v0/server-folders?household_id=hh1", nil, bearer(super)).want(200).json(); r["path"] != filepath.Join(real, "media") {
		t.Fatalf("start %+v", r)
	}
	if r := e.do("GET", "/api/v0/recordings-folder?household_id=hh1", nil, bearer(super)).want(200).json(); r["path"] != filepath.Join(root, "media", "jarvisd", "recordings") || r["default"] != r["path"] {
		t.Fatalf("folder %+v", r)
	}
}

// A clip is saved as a plain MP4 file in the household's Recordings folder and its porch event
// holds the path; a folder jarvisd can't write in keeps it in the blob store instead.
func TestPorchClipSavedInRecordingsFolder(t *testing.T) {
	se := newSigEnv(t)
	ctx := context.Background()
	dev := porchCamera(t, se.env, "hh1")
	dir := t.TempDir()
	se.set(settingRecordingsDir, dir, "hh1")
	person := porch.Box{X0: 300, X1: 340, Y0: 200, Y1: 320, Class: "person", Score: 0.9}
	at := se.clock()
	logVisit := func() int64 {
		t.Helper()
		id, err := se.m.logPorchVisit(ctx, "hh1", dev, porchVisit{Track: porchTrack(t, nil, person, person), W: 640, H: 480, Started: at, Ended: at})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	mp4 := []byte("\x00\x00\x00\x18ftypisom-and-the-rest")
	clip := porchClipFile{mp4: mp4, len: 3 * time.Second, area: porch.Area{ID: "door", Kind: "door"}}

	id := logVisit()
	se.m.savePorchClip(ctx, "hh1", dev, id, clip)
	var path string
	if err := se.d.Read.QueryRow(`SELECT clip FROM cc_porch_events WHERE id = ?`, id).Scan(&path); err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != filepath.Join(dir, "hh1") || !strings.HasSuffix(path, fmt.Sprintf("-%d.mp4", id)) {
		t.Fatalf("clip saved at %q", path)
	}
	if b, err := os.ReadFile(path); err != nil || string(b[4:8]) != "ftyp" {
		t.Fatalf("not a plain MP4: %q %v", b, err)
	}

	// The folder stops being writable after it was set (a disk remounted read-only).
	if os.Geteuid() != 0 {
		if err := os.Chmod(filepath.Join(dir, "hh1"), 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir, "hh1"), 0o700) })
		id = logVisit()
		se.m.savePorchClip(ctx, "hh1", dev, id, clip)
		if err := se.d.Read.QueryRow(`SELECT clip FROM cc_porch_events WHERE id = ?`, id).Scan(&path); err != nil || filepath.IsAbs(path) || path == "" {
			t.Fatalf("fallback clip %q %v", path, err)
		}
		if _, _, err := se.m.deps.Blobs.Get(ctx, path); err != nil {
			t.Fatal(err)
		}
	}
}

// Moving the folder moves no clips: after it changes, the sweep still deletes an old clip in the
// old folder and an older one in the blob store.
func TestPorchSweepDeletesClipsWhereverTheyWere(t *testing.T) {
	se := newSigEnv(t)
	ctx := context.Background()
	dev := porchCamera(t, se.env, "hh1")
	person := porch.Box{X0: 300, X1: 340, Y0: 200, Y1: 320, Class: "person", Score: 0.9}
	at := se.clock()
	var ids []int64
	for range 2 {
		id, err := se.m.logPorchVisit(ctx, "hh1", dev, porchVisit{Track: porchTrack(t, nil, person, person), W: 640, H: 480, Started: at, Ended: at})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	key := "porch/hh1/1.mp4"
	if _, err := se.m.deps.Blobs.Put(ctx, key, strings.NewReader("mp4"), "video/mp4"); err != nil {
		t.Fatal(err)
	}
	old := t.TempDir()
	se.set(settingRecordingsDir, old, "hh1")
	file, err := writeClipFile(old, "hh1", "clip.mp4", []byte("mp4"))
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range []string{key, file} {
		if _, err := se.d.Write.Exec(`UPDATE cc_porch_events SET clip = ? WHERE id = ?`, c, ids[i]); err != nil {
			t.Fatal(err)
		}
	}
	se.set(settingRecordingsDir, t.TempDir(), "hh1") // moved

	se.advance(31 * 24 * time.Hour)
	if err := se.m.sweepPorch(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := se.m.deps.Blobs.Get(ctx, key); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("the blob clip is still stored: %v", err)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the old folder's clip is still there: %v", err)
	}
	// A clip file someone already deleted is no error.
	if err := se.m.deletePorchMedia(ctx, file); err != nil {
		t.Fatal(err)
	}
}
