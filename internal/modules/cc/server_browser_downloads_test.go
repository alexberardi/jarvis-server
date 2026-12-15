package cc

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/serverbrowser"
)

// What an errand downloaded in Jarvis's browser goes to its result: the document types, each
// deleted from the server once attached; the rest stay out, and the note says which.
func TestKeepDownloads(t *testing.T) {
	n := &fakeNotifier{}
	e := newEnv(t, envOpts{configure: func(m *Module) { m.Notify = n }})
	if e.m.browserExec == nil {
		t.Fatal("no executor")
	}
	e.m.browsers = serverbrowser.NewPool(serverbrowser.Config{Dir: t.TempDir()}) // the test env has no home
	e.m.browserExec.Pool = e.m.browsers
	dir := e.m.browsers.Downloads(5)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"statement.pdf": "%PDF-1.7", "setup.exe": "MZ"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ids, note := e.m.keepDownloads(context.Background(), "hh1", 5, []string{"statement.pdf", "setup.exe", "gone.pdf"})
	if len(ids) != 1 || len(n.uploads) != 1 || n.uploads[0].body != "%PDF-1.7" || n.uploads[0].owner != "server:errands" {
		t.Fatalf("ids %v, uploads %+v", ids, n.uploads)
	}
	for _, want := range []string{"Jarvis downloaded it in its own browser, not on your computer: the file is attached here and kept for 30 days.",
		"Left out setup.exe: not a document type Jarvis keeps.", "Couldn't attach gone.pdf."} {
		if !strings.Contains(note, want) {
			t.Errorf("note %q lacks %q", note, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "statement.pdf")); !os.IsNotExist(err) {
		t.Errorf("the attached download is still on the server: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "setup.exe")); err != nil {
		t.Errorf("the left-out file: %v", err)
	}
	if _, _, err := e.m.browserExec.Download(5, "../5/x"); err == nil {
		t.Error("opened a path outside the downloads folder")
	}
}
