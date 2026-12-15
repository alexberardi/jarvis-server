package serverbrowser

import (
	"context"
	"encoding/json"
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

const shopPage = `<!doctype html><title>Shop</title>
<main><h1>Tea shop</h1><p>Search our teas.</p>
<input aria-label="Search" id="q"><button onclick="document.getElementById('out').textContent='Results for '+document.getElementById('q').value">Search</button>
<p id="out"></p>
<input type="password" aria-label="Password">
<button>Place order</button>
<a href="/next">Next page</a></main>`

// TestExecutorInRealChromium runs a browser task's observe and acts in a real Chromium:
// JARVIS_TEST_CHROMIUM names the binary (JARVIS_TEST_CHROMIUM_NO_SANDBOX=1 as in TestRealChromium).
func TestExecutorInRealChromium(t *testing.T) {
	bin := os.Getenv("JARVIS_TEST_CHROMIUM")
	if bin == "" {
		t.Skip("JARVIS_TEST_CHROMIUM is unset")
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/next" {
			fmt.Fprint(w, "<title>Next</title><p>Second page</p>")
			return
		}
		fmt.Fprint(w, shopPage)
	}))
	defer site.Close()
	p := NewPool(Config{
		Chromium:  func() (string, bool) { return bin, true },
		Dir:       t.TempDir(),
		NoSandbox: func() bool { return os.Getenv("JARVIS_TEST_CHROMIUM_NO_SANDBOX") == "1" },
		Dial:      (&net.Dialer{}).DialContext, // the test site is on loopback
	})
	defer p.Close()
	var verified []string
	e := &Executor{Pool: p, Verify: func(_ context.Context, hh, token, digest string) bool {
		verified = append(verified, token)
		return hh == "hh" && token == "good"
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	run := Run{ID: "run1", HouseholdID: "hh", UserID: 3}
	tgt := computeruse.Target{Kind: "browser"}

	obs, err := e.Observe(ctx, run, computer.Observe{RunID: run.ID, Target: tgt, StartURL: site.URL, Snapshot: true, Screenshot: true})
	if err != nil {
		t.Fatal(err)
	}
	ref := func(name string) string {
		for _, el := range obs.Elements {
			if el.Name == name {
				return el.Ref
			}
		}
		t.Fatalf("no %q in %+v", name, obs.Elements)
		return ""
	}
	if obs.Title != "Shop" || !strings.Contains(obs.Text, "Tea shop") || obs.Image == nil || obs.Image.Width == 0 {
		t.Fatalf("observation: title %q text %q image %v", obs.Title, obs.Text, obs.Image != nil)
	}
	act := func(a ...computeruse.Action) computer.StepResult {
		t.Helper()
		res, err := e.Act(ctx, run, computer.Batch{RunID: run.ID, Target: tgt, Actions: a})
		if err != nil {
			t.Fatal(err)
		}
		return res.Results[len(res.Results)-1]
	}

	if r := act(computeruse.Action{Kind: "set_value", Intent: "search", Ref: ref("Search"), Text: "oolong"},
		computeruse.Action{Kind: "press", Intent: "search", Ref: ref("Search") + "x"}); r.Code != "stale_ref" {
		t.Fatalf("an unknown ref: %+v", r)
	}
	searchBtn := ""
	for _, el := range obs.Elements {
		if el.Name == "Search" && el.Role == "button" {
			searchBtn = el.Ref
		}
	}
	if r := act(computeruse.Action{Kind: "set_value", Intent: "search", Ref: ref("Search"), Text: "oolong"},
		computeruse.Action{Kind: "press", Intent: "search", Ref: searchBtn}); !r.OK {
		t.Fatalf("search: %+v", r)
	}
	if obs, err = e.Observe(ctx, run, computer.Observe{RunID: run.ID, Target: tgt, Snapshot: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(obs.Text, "Results for oolong") {
		t.Fatalf("after the search: %q", obs.Text)
	}

	if r := act(computeruse.Action{Kind: "set_value", Intent: "sign in", Ref: ref("Password"), Text: "x"}); r.Code != "password_field" {
		t.Fatalf("password: %+v", r)
	}
	order := computeruse.Action{Kind: "press", Intent: "buy", Ref: ref("Place order")}
	if r := act(order); r.Code != "needs_approval" {
		t.Fatalf("checkout without approval: %+v", r)
	}
	order.Approval = "bad"
	if r := act(order); r.Code != "bad_approval" {
		t.Fatalf("checkout with a bad token: %+v", r)
	}
	order.Approval = "good"
	if r := act(order); !r.OK {
		t.Fatalf("approved checkout: %+v", r)
	}

	// A ref from the page before a navigation is stale on the next page.
	next := ref("Next page")
	if r := act(computeruse.Action{Kind: "press", Intent: "next", Ref: next}); !r.OK {
		t.Fatalf("next: %+v", r)
	}
	if r := act(computeruse.Action{Kind: "press", Intent: "again", Ref: next}); r.Code != "stale_ref" {
		t.Fatalf("a ref from the old page: %+v", r)
	}
	if r := act(computeruse.Action{Kind: "scroll", Intent: "down", DY: 3}); r.Code != "browser_window" {
		t.Fatalf("scroll: %+v", r)
	}

	// Stop closes the task's tab (Chromium reports it destroyed).
	b, _ := p.Get(ctx, run.UserID)
	gone := make(chan string, 8)
	b.OnEvent(func(ev Event) {
		if ev.Method == "Target.targetDestroyed" {
			var d struct {
				TargetID string `json:"targetId"`
			}
			_ = json.Unmarshal(ev.Params, &d)
			select {
			case gone <- d.TargetID:
			default:
			}
		}
	})
	if err := b.Call(ctx, "", "Target.setDiscoverTargets", map[string]any{"discover": true}, nil); err != nil {
		t.Fatal(err)
	}
	tabID := e.runs[run.ID].target
	e.Stop(ctx, run.ID)
	for {
		select {
		case id := <-gone:
			if id == tabID {
				return
			}
		case <-ctx.Done():
			t.Fatal("Stop left the task's tab open")
		}
	}
}
