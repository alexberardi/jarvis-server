package cc

import (
	"context"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

func TestAddonSetupAndCheck(t *testing.T) {
	e := newEnv(t, envOpts{})
	member := e.auth.addUser(7, "hh1", authn.RoleMember)
	stranger := e.auth.addUser(9, "hh2", authn.RoleAdmin)
	f := e.respondingNode(e.createNode("pc1", "hh1"), "setup")
	f.set(func(op string, _ map[string]any) any {
		if op == "check" {
			return map[string]any{"ok": true, "state": "ready", "message": ""}
		}
		return map[string]any{"ok": true, "name": "email", "fields": []any{}}
	})
	const base = "/api/v0/nodes/pc1/packages/email/"
	checks := func() (n int) {
		t.Helper()
		if err := e.d.Read.QueryRow(`SELECT COUNT(*) FROM cc_addon_checks WHERE node_id = 'pc1' AND package = 'email' AND user_id = 7`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return
	}

	for _, p := range []string{"setup", "check"} {
		e.do("POST", base+p, map[string]any{}, nil).want(401)
		e.do("POST", base+p, map[string]any{}, bearer(stranger)).want(403)
		// The person is the signed-in one; a body can't name another.
		e.do("POST", base+p, map[string]any{"user_id": 8}, bearer(member)).want(422)
	}
	if f.count() != 0 {
		t.Fatalf("refused requests reached the node %d times", f.count())
	}

	got := e.do("POST", base+"setup", map[string]any{"draft": map[string]string{"EMAIL_PROVIDER": "imap"}}, bearer(member)).want(200).json()
	op, p := f.last()
	draft, _ := p["draft"].(map[string]any)
	if got["name"] != "email" || op != "describe" || p["package"] != "email" || p["user_id"] != float64(7) || draft["EMAIL_PROVIDER"] != "imap" {
		t.Fatalf("setup: %v; node got %s %v", got, op, p)
	}

	if _, ok := got["sign_in_redirect"]; ok {
		t.Fatalf("no relay set, yet setup names one: %v", got)
	}
	if err := e.m.Settings().Set(context.Background(), settingOAuthRelayURL, "https://relay.example/", settings.Scope{}); err != nil {
		t.Fatal(err)
	}
	if got := e.do("POST", base+"setup", map[string]any{}, bearer(member)).want(200).json(); got["sign_in_redirect"] != "https://relay.example/oauth/bounce" {
		t.Fatalf("an add-on's own sign-in doesn't return through the relay: %v", got)
	}

	if got := e.do("POST", base+"check", map[string]any{"request_id": "r1"}, bearer(member)).want(200).json(); got["state"] != "ready" || checks() != 1 {
		t.Fatalf("check: %v, %d rows", got, checks())
	}
	if _, p := f.last(); p["request_id"] != "r1" || p["user_id"] != float64(7) {
		t.Fatalf("node got %v", p)
	}
	// Couldn't tell: the last verdict stands. Failed: it doesn't.
	for state, want := range map[string]int{"unchecked": 1, "waiting": 1} {
		f.set(func(string, map[string]any) any { return map[string]any{"ok": true, "state": state} })
		if e.do("POST", base+"check", map[string]any{}, bearer(member)).want(200); checks() != want {
			t.Fatalf("%s left %d rows", state, checks())
		}
	}
	f.set(func(string, map[string]any) any {
		return map[string]any{"ok": true, "state": "failed", "message": "Wrong password"}
	})
	if e.do("POST", base+"check", map[string]any{}, bearer(member)).want(200); checks() != 0 {
		t.Fatal("a failed check still counts")
	}
}

func TestAddonSetupWhenTheNodeDoesNotAnswer(t *testing.T) {
	e := newEnv(t, envOpts{})
	member := e.auth.addUser(7, "hh1", authn.RoleMember)
	n := e.createNode("pc1", "hh1")
	ask := func(op string) time.Duration {
		t.Helper()
		start := time.Now()
		if got := e.do("POST", "/api/v0/nodes/pc1/packages/email/"+op, map[string]any{}, bearer(member)).want(200).json(); got["ok"] != false || got["code"] != "no_answer" {
			t.Fatalf("%s: %v", op, got)
		}
		return time.Since(start)
	}
	// Off: the broker knows, so nobody waits out the timeout.
	for _, op := range []string{"setup", "check"} {
		if took := ask(op); took > 5*time.Second {
			t.Fatalf("%s waited %v for a node that isn't connected", op, took)
		}
	}
	// Connected, but its agent is from before this and never answers.
	old := addonSetupTimeout
	addonSetupTimeout = 200 * time.Millisecond
	t.Cleanup(func() { addonSetupTimeout = old })
	e.dialNode(n)
	if took := ask("setup"); took < addonSetupTimeout {
		t.Fatalf("answered after %v without waiting for the node", took)
	}
}
