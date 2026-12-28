package cc

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
	"github.com/alexberardi/jarvis-server/internal/platform/sysinfo"
)

// The Recordings folder (porch-feed D6, item 234): where the clips of "Record clips" areas are
// saved, as plain MP4 files, one folder per household. It is a path on the server, so only a
// superuser sets it (the superuser settings API; it is not in householdControllable) and picks
// it with the server folder browser below. Moving it moves no clips: each porch event keeps the
// path its clip was saved at, and the retention sweep deletes it there. Clips only: nothing
// records continuously.

const settingRecordingsDir = "cameras.recordings_dir"

func recordingsDirDefinition() settings.Definition {
	return settings.Definition{Key: settingRecordingsDir, Category: "cameras", Screen: settings.ScreenCameras, Type: settings.String,
		Default: "", Household: true,
		Description: "Folder on the server where camera clips are saved. Empty is the recordings folder in jarvisd's data " +
			"folder. Moving it doesn't move clips already saved; they stay where they are until they expire.",
		Normalize: func(v any) any {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return filepath.Clean(strings.TrimSpace(s))
			}
			return v
		},
		Validate: func(v any) error {
			s, _ := v.(string)
			if strings.TrimSpace(s) == "" {
				return nil // the default
			}
			return checkRecordingsDir(s)
		}}
}

// checkRecordingsDir is nil when dir is an absolute path to a folder jarvisd can write in.
func checkRecordingsDir(dir string) error {
	if !filepath.IsAbs(dir) {
		return errors.New("must be an absolute path, like /srv/recordings")
	}
	st, err := os.Stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return errors.New("no such folder on the server")
	case err != nil:
		return errors.New("jarvisd can't open that folder")
	case !st.IsDir():
		return errors.New("not a folder")
	}
	if !canWrite(dir) {
		return errors.New("jarvisd can't write in that folder (check its owner and permissions, and ReadWritePaths if jarvisd runs under systemd)")
	}
	return nil
}

// canWrite tries what saving a clip does: create a file in dir, then remove it.
func canWrite(dir string) bool {
	f, err := os.CreateTemp(dir, ".jarvis-write-check-*")
	if err != nil {
		return false
	}
	f.Close()
	return os.Remove(f.Name()) == nil
}

// defaultRecordingsDir is the folder in jarvisd's data folder; "" without one (tests).
func (m *Module) defaultRecordingsDir() string {
	if m.deps.Config.Home == "" {
		return ""
	}
	return filepath.Join(m.deps.Config.Home, "recordings")
}

// recordingsDir is household hh's Recordings folder; "" keeps clips in the blob store.
func (m *Module) recordingsDir(ctx context.Context, hh string) string {
	if m.settings != nil {
		if d := m.settings.String(ctx, settingRecordingsDir, settings.Scope{HouseholdID: hh}); d != "" {
			return d
		}
	}
	return m.defaultRecordingsDir()
}

// writeClipFile saves mp4 as <dir>/<hh>/<name> (a temp file, renamed, so a half-written clip is
// never there) and returns its path.
func writeClipFile(dir, hh, name string, mp4 []byte) (string, error) {
	sub := filepath.Join(dir, filepath.Base(hh))
	if err := os.MkdirAll(sub, 0o755); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(sub, ".clip-*")
	if err != nil {
		return "", err
	}
	_, werr := f.Write(mp4)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	path := filepath.Join(sub, name)
	if werr == nil {
		werr = os.Rename(f.Name(), path)
	}
	if werr != nil {
		_ = os.Remove(f.Name())
		return "", werr
	}
	return path, nil
}

// deletePorchMedia deletes a porch event's snapshot or clip: an absolute path is a clip file in a
// Recordings folder (wherever it was then), anything else a blob key. A missing one is no error.
func (m *Module) deletePorchMedia(ctx context.Context, key string) error {
	if key == "" {
		return nil
	}
	if filepath.IsAbs(key) {
		if err := os.Remove(key); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if m.deps.Blobs == nil {
		return nil
	}
	return m.deps.Blobs.Delete(ctx, key)
}

func (m *Module) registerRecordingsDir(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v0/recordings-folder", m.user(m.handleRecordingsFolder))
	mux.HandleFunc("GET /api/v0/server-folders", m.user(m.handleServerFolders))
}

// handleRecordingsFolder is household_id's Recordings folder, for the settings card.
func (m *Module) handleRecordingsFolder(w http.ResponseWriter, r *http.Request, u authn.User) {
	if !u.IsSuperuser {
		detail(w, http.StatusForbidden, "The Recordings folder is a superuser setting")
		return
	}
	dir := m.recordingsDir(r.Context(), r.URL.Query().Get("household_id"))
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"path": dir, "default": m.defaultRecordingsDir(), "free_bytes": sysinfo.DiskFree(nearestDir(dir)),
	})
}

// handleServerFolders lists the folders in ?path= on the server, never its files, for the folder
// picker. No path starts at ?household_id='s Recordings folder (or the nearest folder above it
// that exists: the default isn't made until a clip is saved).
// shortcut: on Windows it browses within one drive only; add drive roots if Windows hosts ask.
func (m *Module) handleServerFolders(w http.ResponseWriter, r *http.Request, u authn.User) {
	if !u.IsSuperuser {
		detail(w, http.StatusForbidden, "Browsing the server's folders requires a superuser")
		return
	}
	q := r.URL.Query()
	p := q.Get("path")
	if p == "" {
		p = nearestDir(m.recordingsDir(r.Context(), q.Get("household_id")))
	}
	if !filepath.IsAbs(p) {
		detail(w, http.StatusBadRequest, "path must be absolute")
		return
	}
	p, err := filepath.EvalSymlinks(filepath.Clean(p))
	if err == nil {
		var st os.FileInfo
		if st, err = os.Stat(p); err == nil && !st.IsDir() {
			err = errors.New("not a folder")
		}
	}
	var entries []os.DirEntry
	if err == nil {
		entries, err = os.ReadDir(p)
	}
	if err != nil {
		detail(w, http.StatusBadRequest, "jarvisd can't open that folder")
		return
	}
	dirs := []string{}
	for _, e := range entries {
		full := filepath.Join(p, e.Name())
		if e.Type()&fs.ModeSymlink != 0 { // a link to a folder is listed; one to a file is not
			if st, err := os.Stat(full); err != nil || !st.IsDir() {
				continue
			}
		} else if !e.IsDir() {
			continue
		}
		if f, err := os.Open(full); err == nil { // one jarvisd can't read can't be browsed: skip it
			f.Close()
			dirs = append(dirs, e.Name())
		}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"path": p, "parent": parentOf(p), "dirs": dirs, "writable": canWrite(p), "free_bytes": sysinfo.DiskFree(p),
	})
}

// parentOf is the folder above p, or "" at the root.
func parentOf(p string) string {
	if parent := filepath.Dir(p); parent != p {
		return parent
	}
	return ""
}

// nearestDir is dir, or the nearest folder above it that exists.
func nearestDir(dir string) string {
	if dir == "" {
		return string(filepath.Separator)
	}
	for {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir {
			return dir
		}
		dir = up
	}
}
