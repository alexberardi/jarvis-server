package computer

import (
	"context"
	"strings"
	"testing"
)

func serverBrowserTask() Task {
	tk := task()
	tk.NodeID = ServerBrowserNode
	return tk
}

// In Jarvis's own browser, a model that needs a sign-in hands the page to the member instead of
// asking: the run pauses on the site, and after the member handed back it carries on, knowing
// they signed in. A second login_needed on the same site is the ordinary question.
func TestServerBrowserHandsOffSignIn(t *testing.T) {
	e := newEnv(t)
	e.script(`{"ask": "I need you to log in to shop.example.com.", "reason": "login_needed"}`,
		`{"ask": "Still signed out. Log in again?", "reason": "login_needed"}`)
	out := e.loop.Run(context.Background(), serverBrowserTask())
	if out.State != StatePaused || out.HandOff != HandOffSignIn || out.Site != "shop.example.com" {
		t.Fatalf("outcome %+v, want a sign-in hand-off on shop.example.com", out)
	}
	if !strings.Contains(out.Summary, "shop.example.com wants you to sign in") {
		t.Errorf("summary %q", out.Summary)
	}
	run := e.storedRun(out.RunID)
	if reason, site := HandOffOf(run); run.State != RunPaused || reason != HandOffSignIn || site != "shop.example.com" {
		t.Fatalf("run %s, hand-off %q on %q", run.State, reason, site)
	}

	tk := serverBrowserTask()
	tk.RunID = out.RunID
	out = e.loop.Run(context.Background(), tk)
	if out.State != StateAsk || out.Reason != ReasonLoginNeeded {
		t.Fatalf("second login_needed on the same site: %+v, want the ordinary question", out)
	}
	txt := userText(e.llm.reqs[len(e.llm.reqs)-1])
	if !strings.Contains(txt, `handoff_sign_in shop.example.com "the user signs in": handed to the user, who handed the page back`) {
		t.Errorf("resumed prompt doesn't say the member signed in:\n%s", txt)
	}
	if run := e.storedRun(out.RunID); run.State != RunWaiting {
		t.Errorf("run %s, want waiting", run.State)
	}
}

// On a computer the model's login_needed stays a question: only Jarvis's own browser has a live
// view to hand the page over in.
func TestDesktopNodeLoginNeededAsks(t *testing.T) {
	e := newEnv(t)
	e.script(`{"ask": "I need you to log in.", "reason": "login_needed"}`)
	if out := e.run(); out.State != StateAsk || out.HandOff != "" {
		t.Fatalf("outcome %+v, want a question", out)
	}
}

// A robot check the browser sees pauses the run before the model is asked; once the member did
// it and handed back, the same site's check (a solved box stays on the page) doesn't again.
func TestServerBrowserHandsOffCaptcha(t *testing.T) {
	check := shopPage()
	check.HandOff = HandOffCaptcha
	e := newEnv(t, check)
	e.script(doneAnswer)
	out := e.loop.Run(context.Background(), serverBrowserTask())
	if out.State != StatePaused || out.HandOff != HandOffCaptcha || len(e.llm.reqs) != 0 {
		t.Fatalf("outcome %+v after %d model calls, want a robot-check hand-off before any", out, len(e.llm.reqs))
	}
	if !strings.Contains(out.Summary, "wants to check you're not a robot") {
		t.Errorf("summary %q", out.Summary)
	}
	tk := serverBrowserTask()
	tk.RunID = out.RunID
	if out = e.loop.Run(context.Background(), tk); out.State != StateDone {
		t.Fatalf("after the member's check: %+v", out)
	}
	if reason, _ := HandOffOf(e.storedRun(out.RunID)); reason != "" {
		t.Errorf("a done run still reads as handed off (%s)", reason)
	}
}
