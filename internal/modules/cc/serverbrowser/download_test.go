package serverbrowser

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/computeruse"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/computer"
)

// TestDownloadInRealChromium: a file the page downloads lands in the member's downloads folder,
// which Files lists as Downloads and Download opens: JARVIS_TEST_CHROMIUM as for
// TestExecutorInRealChromium.
func TestDownloadInRealChromium(t *testing.T) {
	bin := os.Getenv("JARVIS_TEST_CHROMIUM")
	if bin == "" {
		t.Skip("JARVIS_TEST_CHROMIUM is unset")
	}
	const pdf = "%PDF-1.7\n%%EOF\n"
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/statement" {
			w.Header().Set("Content-Type", "application/pdf")
			w.Header().Set("Content-Disposition", `attachment; filename="statement-2026-11.pdf"`)
			_, _ = io.WriteString(w, pdf)
			return
		}
		fmt.Fprint(w, `<!doctype html><title>Bank</title><main><a href="/statement">Download statement</a></main>`)
	}))
	defer site.Close()
	p := NewPool(Config{
		Chromium:  func() (string, bool) { return bin, true },
		Dir:       t.TempDir(),
		NoSandbox: func() bool { return os.Getenv("JARVIS_TEST_CHROMIUM_NO_SANDBOX") == "1" },
		Dial:      (&net.Dialer{}).DialContext,
	})
	defer p.Close()
	e := &Executor{Pool: p}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	run := Run{ID: "run1", HouseholdID: "hh", UserID: 3}
	tgt := computeruse.Target{Kind: "browser"}
	obs, err := e.Observe(ctx, run, computer.Observe{RunID: run.ID, Target: tgt, StartURL: site.URL, Snapshot: true})
	if err != nil {
		t.Fatal(err)
	}
	ref := ""
	for _, el := range obs.Elements {
		if el.Name == "Download statement" {
			ref = el.Ref
		}
	}
	if ref == "" {
		t.Fatalf("no link in %+v", obs.Elements)
	}
	if _, err := e.Act(ctx, run, computer.Batch{RunID: run.ID, Target: tgt,
		Actions: []computeruse.Action{{Kind: "press", Ref: ref, Intent: "Download the statement"}}}); err != nil {
		t.Fatal(err)
	}
	var names []string
	for ctx.Err() == nil {
		info, err := e.Files(ctx, run, computer.Files{RunID: run.ID, Op: "list", Path: computer.DownloadsDir})
		if err != nil {
			t.Fatal(err)
		}
		names = nil
		for _, en := range info.Entries {
			names = append(names, en.Name)
		}
		if len(names) == 1 && names[0] == "statement-2026-11.pdf" {
			break
		}
		time.Sleep(50 * time.Millisecond) // polling the real browser's download, not a test clock
	}
	f, remove, err := e.Download(run.UserID, "statement-2026-11.pdf")
	if err != nil {
		t.Fatalf("download %v: %v", names, err)
	}
	b, _ := io.ReadAll(f)
	f.Close()
	if string(b) != pdf {
		t.Fatalf("content %q", b)
	}
	remove()
	if info, _ := e.Files(ctx, run, computer.Files{RunID: run.ID, Op: "list", Path: computer.DownloadsDir}); len(info.Entries) != 0 {
		t.Fatalf("still there: %+v", info.Entries)
	}
	e.Stop(ctx, run.ID)

	// A task that starts on the file itself: the look sees a blank page (not "didn't load"),
	// the file is in Downloads, and the next look doesn't download it again.
	direct := Run{ID: "run2", HouseholdID: "hh", UserID: 3}
	for range 2 {
		if obs, err := e.Observe(ctx, direct, computer.Observe{RunID: direct.ID, Target: tgt, StartURL: site.URL + "/statement", Snapshot: true}); err != nil {
			t.Fatalf("starting on a file: %v (%+v)", err, obs)
		}
	}
	for ctx.Err() == nil {
		info, _ := e.Files(ctx, direct, computer.Files{RunID: direct.ID, Op: "list", Path: computer.DownloadsDir})
		if len(info.Entries) > 0 {
			if len(info.Entries) != 1 || info.Entries[0].Name != "statement-2026-11.pdf" {
				t.Fatalf("downloads %+v", info.Entries)
			}
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	e.Stop(ctx, direct.ID)
}
