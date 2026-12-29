package cc

import (
	"context"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/auth"
	"github.com/alexberardi/jarvis-server/internal/modules/notifications"
	"github.com/alexberardi/jarvis-server/internal/platform/db"
)

// checklistStates is GET …/setup-checklist as id -> state, plus the whole body.
func checklistStates(t *testing.T, e *env, tok string) (map[string]string, map[string]any) {
	t.Helper()
	b := e.do("GET", "/api/v0/mobile/household/hh-1/setup-checklist", nil, bearer(tok)).want(200).json()
	out := map[string]string{}
	for _, it := range b["items"].([]any) {
		m := it.(map[string]any)
		out[m["id"].(string)] = m["state"].(string)
	}
	return out, b
}

// A node that has only registered counts as online (last_seen), but nothing would answer yet:
// connected says so, and setup waits on it.
func TestNodeConnected(t *testing.T) {
	e := newEnv(t)
	member := e.auth.addUser(7, "hh1", "member")
	n := e.createNode("n1", "hh1")
	row := func() map[string]any {
		t.Helper()
		return e.do("GET", "/api/v0/admin/nodes?household_id=hh1", nil, bearer(member)).want(200).list()[0].(map[string]any)
	}
	if r := row(); r["connected"] != false {
		t.Fatalf("only registered: %v", r)
	}
	e.dialNode(n)
	if r := row(); r["connected"] != true {
		t.Fatalf("on MQTT: %v", r)
	}
}

// The checklist is jarvisd's: each step's state from what it knows of the household and the caller.
func TestSetupChecklist(t *testing.T) {
	e := newEnv(t, envOpts{noMQTT: true})
	ctx := context.Background()
	// Members and phones live in auth's and notifications' tables, in the same database.
	if err := db.Migrate(ctx, e.d, "auth", auth.Migrations()); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, e.d, "notifications", notifications.Migrations()); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := e.d.Write.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	e.auth.addUser(7, "hh-1", "member")
	e.auth.addUser(8, "hh-1", "member")
	exec(`INSERT INTO auth_households (id, name) VALUES ('hh-1', 'Home'), ('hh-2', 'Other')`)
	exec(`INSERT INTO auth_users (id, email, username, password_hash) VALUES (7, 'a@x', 'a', 'x'), (8, 'b@x', 'b', 'x'), (9, 'c@x', 'c', 'x')`)
	exec(`INSERT INTO auth_household_memberships (household_id, user_id, role) VALUES ('hh-1', 7, 'member'), ('hh-2', 9, 'member')`)

	got, b := checklistStates(t, e, "tok-7")
	want := map[string]string{"phone": "todo", "family": "todo", "inbox": "todo", "speaker": "todo", "computer": "todo", "voice": "locked"}
	for id, s := range want {
		if got[id] != s {
			t.Fatalf("fresh household: %s = %q, want %q (%v)", id, got[id], s, got)
		}
	}
	if b["done"] != float64(0) || b["total"] != float64(6) {
		t.Fatalf("counts = %v of %v", b["done"], b["total"])
	}

	// A computer registered but not online yet: waiting, with its name.
	exec(`INSERT INTO cc_nodes (node_id, room, household_id, node_kind) VALUES ('desk-1', 'study', 'hh-1', 'desktop')`)
	got, b = checklistStates(t, e, "tok-7")
	if got["computer"] != "waiting" || got["voice"] != "todo" || got["speaker"] != "todo" {
		t.Fatalf("offline computer: %v", got)
	}
	for _, it := range b["items"].([]any) {
		if m := it.(map[string]any); m["id"] == "computer" && m["name"] != "desk-1" {
			t.Fatalf("waiting computer's name = %v", m["name"])
		}
	}

	// Online, a second member, a Google sign-in, a phone and a speaker: those are done.
	exec(`UPDATE cc_nodes SET last_seen = ?, contacted = 1 WHERE node_id = 'desk-1'`, dbTime(e.clock()))
	exec(`INSERT INTO cc_nodes (node_id, room, household_id) VALUES ('pi-1', 'kitchen', 'hh-1')`)
	exec(`INSERT INTO auth_household_memberships (household_id, user_id, role) VALUES ('hh-1', 8, 'member')`)
	exec(`INSERT INTO cc_account_signins (household_id, user_id, provider, email, scopes, secret_enc, created_at, updated_at)
		VALUES ('hh-1', 7, 'google', 'a@x', '', 'x', '', '')`)
	exec(`INSERT INTO notifications_device_tokens (id, user_id, household_id, push_token, device_type) VALUES ('t1', 7, 'hh-1', 'ExponentPushToken[a]', 'ios')`)
	got, b = checklistStates(t, e, "tok-7")
	for _, id := range []string{"phone", "family", "inbox", "speaker", "computer"} {
		if got[id] != "done" {
			t.Fatalf("%s = %q, want done (%v)", id, got[id], got)
		}
	}
	if b["done"] != float64(5) {
		t.Fatalf("done = %v", b["done"])
	}
	for _, it := range b["items"].([]any) {
		if m := it.(map[string]any); m["id"] == "family" && m["count"] != float64(2) {
			t.Fatalf("family count = %v", m["count"])
		}
	}

	// Per person: the other member has no phone and no sign-in of their own.
	got, _ = checklistStates(t, e, "tok-8")
	if got["phone"] != "todo" || got["inbox"] != "todo" || got["family"] != "done" {
		t.Fatalf("member 8: %v", got)
	}
	// A phone that stopped getting pushes doesn't count; neither does Spotify as an inbox.
	exec(`UPDATE notifications_device_tokens SET is_active = 0`)
	exec(`DELETE FROM cc_account_signins`)
	exec(`INSERT INTO cc_account_signins (household_id, user_id, provider, email, scopes, secret_enc, created_at, updated_at)
		VALUES ('hh-1', 7, 'spotify', 'a@x', '', 'x', '', '')`)
	got, _ = checklistStates(t, e, "tok-7")
	if got["phone"] != "todo" || got["inbox"] != "todo" {
		t.Fatalf("inactive phone / spotify: %v", got)
	}

	// An inbox with an app password leaves no sign-in: its add-on's passed check counts, for that person.
	exec(`INSERT INTO cc_addon_checks (node_id, package, user_id, passed_at) VALUES ('desk-1', 'get_weather', 7, ''), ('desk-1', 'email', 7, '')`)
	if got, _ = checklistStates(t, e, "tok-7"); got["inbox"] != "done" {
		t.Fatalf("a passed email check: %v", got)
	}
	if got, _ = checklistStates(t, e, "tok-8"); got["inbox"] != "todo" {
		t.Fatalf("someone else's check: %v", got)
	}

	// Another household's member is refused.
	e.auth.addUser(9, "hh-2", "member")
	e.do("GET", "/api/v0/mobile/household/hh-1/setup-checklist", nil, bearer("tok-9")).want(403)
}
