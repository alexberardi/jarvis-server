package serverbrowser

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/computeruse"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/computer"
)

// Taking a tab over is one viewer's at a time, and only they type into it.
func TestLiveTakeOver(t *testing.T) {
	e := &Executor{runs: map[string]*tab{"r": {session: "s"}}}
	owner, admin := Viewer{UserID: 3, Name: "Sam"}, Viewer{UserID: 9, Name: "Carl", Admin: true}
	if err := e.TakeOver("other", owner); !errors.Is(err, ErrNotLive) {
		t.Fatalf("no tab: %v", err)
	}
	if err := e.Input(context.Background(), "r", 3, Input{Op: "text", Text: "x"}); err == nil || err.Error() != "take it over first" {
		t.Fatalf("input before taking over: %v", err)
	}
	if err := e.TakeOver("r", owner); err != nil {
		t.Fatal(err)
	}
	if err := e.TakeOver("r", admin); err == nil || err.Error() != "Sam has taken it over" {
		t.Fatalf("second take-over: %v", err)
	}
	if err := e.Input(context.Background(), "r", 9, Input{Op: "text", Text: "x"}); err == nil {
		t.Fatal("input from someone who hasn't taken it over")
	}
	if open, st := e.Live("r"); !open || st.HeldBy == nil || st.HeldBy.UserID != 3 || len(st.Watchers) != 0 {
		t.Fatalf("live = %v %+v", open, st)
	}
	if !e.held("r") || !e.HandBack("r") || e.held("r") || e.HandBack("r") {
		t.Fatal("hand back")
	}
}

// TestLiveViewInRealChromium watches a run's tab, takes it over and types into the page, and
// the run pauses until it's handed back: JARVIS_TEST_CHROMIUM as for TestExecutorInRealChromium.
func TestLiveViewInRealChromium(t *testing.T) {
	bin := os.Getenv("JARVIS_TEST_CHROMIUM")
	if bin == "" {
		t.Skip("JARVIS_TEST_CHROMIUM is unset")
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, shopPage) }))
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
	if _, err := e.Watch(ctx, run.ID, Viewer{UserID: 3}); !errors.Is(err, ErrNotLive) {
		t.Fatalf("before the first look: %v", err)
	}
	if _, err := e.Observe(ctx, run, computer.Observe{RunID: run.ID, Target: tgt, StartURL: site.URL, Snapshot: true}); err != nil {
		t.Fatal(err)
	}

	sam, carl := Viewer{UserID: 3, Name: "Sam"}, Viewer{UserID: 9, Name: "Carl", Admin: true}
	w, err := e.Watch(ctx, run.ID, sam)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case f := <-w.Frames:
		if len(f.JPEG) == 0 || f.Width == 0 || f.Height == 0 {
			t.Fatalf("frame: %d bytes %dx%d", len(f.JPEG), f.Width, f.Height)
		}
	case <-ctx.Done():
		t.Fatal("no frame")
	}
	actx, stopCarl := context.WithCancel(ctx)
	if _, err := e.Watch(actx, run.ID, carl); err != nil {
		t.Fatal(err)
	}
	if st := waitState(t, ctx, w, func(s LiveState) bool { return len(s.Watchers) == 2 }); !st.Watchers[1].Admin {
		t.Fatalf("state: %+v", st)
	}
	stopCarl()
	waitState(t, ctx, w, func(s LiveState) bool { return len(s.Watchers) == 1 })

	if err := e.TakeOver(run.ID, sam); err != nil {
		t.Fatal(err)
	}
	waitState(t, ctx, w, func(s LiveState) bool { return s.HeldBy != nil && s.HeldBy.UserID == 3 })
	tb := e.tabFor(run.ID)
	var pos struct{ X, Y float64 }
	if err := e.eval(ctx, tb, `(() => { const r = document.getElementById('q').getBoundingClientRect(); return {X: r.x + r.width / 2, Y: r.y + r.height / 2} })()`, &pos); err != nil {
		t.Fatal(err)
	}
	for _, in := range []Input{{Op: "mouse_down", X: pos.X, Y: pos.Y}, {Op: "mouse_up", X: pos.X, Y: pos.Y}, {Op: "text", Text: "matcha"},
		{Op: "key", Key: "Backspace"}} {
		if err := e.Input(ctx, run.ID, 3, in); err != nil {
			t.Fatalf("%+v: %v", in, err)
		}
	}
	var typed string
	if err := e.eval(ctx, tb, `document.getElementById('q').value`, &typed); err != nil || typed != "match" {
		t.Fatalf("typed %q (%v)", typed, err)
	}

	press := computer.Batch{RunID: run.ID, Target: tgt, Actions: []computeruse.Action{{Kind: "wait", Intent: "wait", MS: 1}}}
	if res, err := e.Act(ctx, run, press); err != nil || !res.Paused || len(res.Results) != 0 {
		t.Fatalf("act while taken over: %+v %v", res, err)
	}
	press.Resume = true
	if res, err := e.Act(ctx, run, press); err != nil || res.Paused || len(res.Results) != 1 || !res.Results[0].OK {
		t.Fatalf("act on resume: %+v %v", res, err)
	}
	waitState(t, ctx, w, func(s LiveState) bool { return s.HeldBy == nil })

	e.Stop(ctx, run.ID)
	select {
	case <-w.Done:
	case <-ctx.Done():
		t.Fatal("the watch didn't end with the tab")
	}
	if open, _ := e.Live(run.ID); open {
		t.Fatal("still live after Stop")
	}
}

func waitState(t *testing.T, ctx context.Context, w *Watch, ok func(LiveState) bool) LiveState {
	t.Helper()
	for {
		select {
		case s := <-w.States:
			if ok(s) {
				return s
			}
		case <-ctx.Done():
			t.Fatal("state never came")
		}
	}
}

// TestHandOffInRealChromium: a page with a robot check reads as one, a plain page doesn't, and a
// run waiting on its member outlives its idle browser: watching opens it again on the page.
func TestHandOffInRealChromium(t *testing.T) {
	bin := os.Getenv("JARVIS_TEST_CHROMIUM")
	if bin == "" {
		t.Skip("JARVIS_TEST_CHROMIUM is unset")
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/check" {
			fmt.Fprint(w, `<html><body><form><div class="g-recaptcha" data-sitekey="x"></div><button>Go</button></form></body></html>`)
			return
		}
		fmt.Fprint(w, shopPage)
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
	tgt := computeruse.Target{Kind: "browser"}

	plain := Run{ID: "plain", HouseholdID: "hh", UserID: 3}
	obs, err := e.Observe(ctx, plain, computer.Observe{RunID: plain.ID, Target: tgt, StartURL: site.URL, Snapshot: true})
	if err != nil || obs.HandOff != "" {
		t.Fatalf("plain page: %v, hand-off %q", err, obs.HandOff)
	}
	e.Stop(ctx, plain.ID)

	run := Run{ID: "check", HouseholdID: "hh", UserID: 3}
	obs, err = e.Observe(ctx, run, computer.Observe{RunID: run.ID, Target: tgt, StartURL: site.URL + "/check", Snapshot: true})
	if err != nil || obs.HandOff != computer.HandOffCaptcha {
		t.Fatalf("robot check: %v, hand-off %q", err, obs.HandOff)
	}

	p.now = func() time.Time { return time.Now().Add(time.Hour) }
	p.Reap()
	p.now = time.Now
	if len(p.open) != 0 {
		t.Fatal("the idle browser is still up")
	}
	w, err := e.Watch(ctx, run.ID, Viewer{UserID: 3, Name: "Sam"})
	if err != nil {
		t.Fatalf("watching after the browser stopped: %v", err)
	}
	select {
	case <-w.Frames:
	case <-ctx.Done():
		t.Fatal("no frame from the reopened page")
	}
	obs, err = e.Observe(ctx, run, computer.Observe{RunID: run.ID, Target: tgt, Snapshot: true})
	if err != nil || !strings.HasSuffix(obs.URL, "/check") {
		t.Fatalf("reopened on %q: %v", obs.URL, err)
	}
	e.Stop(ctx, run.ID)
}
