package cc

import (
	"slices"
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// registerWith mints a provisioning token with h and registers a node reporting kind.
func (e *env) registerWith(h hdr, hh, kind string) testNode {
	e.t.Helper()
	pt := e.do("POST", "/api/v0/provisioning/token", map[string]any{"household_id": hh}, h).want(201).json()
	body := map[string]any{"node_id": pt["node_id"], "provisioning_token": pt["token"]}
	if kind != "" {
		body["node_kind"] = kind
	}
	reg := e.do("POST", "/api/v0/nodes/register", body, nil).want(201).json()
	return testNode{id: reg["node_id"].(string), key: reg["node_key"].(string)}
}

func (e *env) nodeShared(id string) any {
	e.t.Helper()
	var v any
	if err := e.d.Read.QueryRow(`SELECT shared FROM cc_nodes WHERE node_id = ?`, id).Scan(&v); err != nil {
		e.t.Fatal(err)
	}
	return v
}

// Loop item #125 (decision 2026-12-24-shared-sign-in, rule A): a node serves every member's
// sign-in only when an admin (or the admin key) set it up. What a node reports about itself
// (node_kind, install_mode) never makes it shared.
func TestSharedOnlyWhenAdminSetUp(t *testing.T) {
	e := newEnv(t, envOpts{noMQTT: true})
	admin := e.auth.addUser(1, "hh-1", authn.RoleAdmin)
	member := e.auth.addUser(7, "hh-1", authn.RoleMember)
	e.auth.addUser(8, "hh-1", authn.RoleMember)
	tok := "/api/v0/node/provider-token/google?user_id="
	scopes := "/api/v0/node/provider-scopes"
	put := func(n testNode, pkg, scope string) {
		e.do("PUT", scopes, map[string]any{"packages": map[string]any{pkg: map[string]any{"google": []string{scope}}}}, n.h()).want(204)
	}
	beatAs := func(n testNode, kind, mode string) {
		e.do("POST", "/api/v0/admin/nodes/heartbeat", map[string]any{"version_info": map[string]any{"version": "1", "install_mode": mode}, "node_kind": kind}, n.h()).want(200)
	}
	// 404 (user 8 hasn't signed in) means the node passed the gate; 403 means it didn't.

	// A member mints a token and registers their computer as a "pi": only their own sign-in.
	fakePi := e.registerWith(bearer(member), "hh-1", "pi")
	beatAs(fakePi, "pi", "tarball")
	e.do("GET", tok+"8", nil, fakePi.h()).want(403)
	e.do("GET", tok+"7", nil, fakePi.h()).want(404)
	put(fakePi, "mail", "https://mail.google.com/")

	// Admin-set-up Pis (an admin's sign-in, the admin key) serve every member.
	adminPi := e.registerWith(bearer(admin), "hh-1", "pi")
	keyPi := e.registerWith(adminH(), "hh-1", "")
	for _, n := range []testNode{adminPi, keyPi} {
		beatAs(n, "pi", "tarball")
		e.do("GET", tok+"8", nil, n.h()).want(404)
		e.do("GET", tok+"7", nil, n.h()).want(404)
	}
	put(adminPi, "tasks", "https://www.googleapis.com/auth/tasks")

	// A desktop agent paired through the computer pairing flow, even approved by an admin, is
	// that person's computer. Reporting itself as a Pi changes nothing.
	p := e.startPairing("Office-PC")
	e.do("POST", pairingsPath+"/approve", approveBody(p.code, "hh-1", ""), bearer(admin)).want(200)
	cred := e.pollPairing(p).want(200).json()
	reg := e.do("POST", "/api/v0/nodes/register", map[string]any{"node_id": cred["node_id"], "provisioning_token": cred["provisioning_token"],
		"node_kind": "desktop"}, nil).want(201).json()
	desk := testNode{id: reg["node_id"].(string), key: reg["node_key"].(string)}
	beatAs(desk, "desktop", "desktop-agent")
	beatAs(desk, "pi", "tarball")
	e.do("GET", tok+"8", nil, desk.h()).want(403)
	e.do("GET", tok+"1", nil, desk.h()).want(404)
	put(desk, "files", "https://www.googleapis.com/auth/drive")

	// A member's desktop agent enrolled with a provisioning token, then reporting "pi".
	memberDesk := e.enrollDesktop(member, "hh-1", "dev-7")
	beatAs(memberDesk, "pi", "tarball")
	e.do("GET", tok+"8", nil, memberDesk.h()).want(403)

	// Heartbeats never write shared, either way. An admin Pi reporting "desktop" stays shared
	// in the column (and is held to its owner while it says so).
	beatAs(adminPi, "desktop", "desktop-agent")
	for id, want := range map[string]int64{fakePi.id: 0, desk.id: 0, memberDesk.id: 0, adminPi.id: 1, keyPi.id: 1} {
		if got := e.nodeShared(id); got != want {
			t.Fatalf("node %s shared = %v, want %d", id, got, want)
		}
	}
	e.do("GET", tok+"8", nil, adminPi.h()).want(403)
	beatAs(adminPi, "pi", "tarball")

	// Only shared nodes' scopes (and a member's own nodes') count for a member.
	got8, err := e.m.memberScopes(t.Context(), "hh-1", 8, "google")
	if err != nil || strings.Join(got8, " ") != "https://www.googleapis.com/auth/tasks" {
		t.Fatalf("user 8's scopes = %v, %v", got8, err)
	}
	got7, _ := e.m.memberScopes(t.Context(), "hh-1", 7, "google")
	if !slices.Contains(got7, "https://mail.google.com/") || slices.Contains(got7, "https://www.googleapis.com/auth/drive") {
		t.Fatalf("user 7's scopes = %v", got7)
	}
	got1, _ := e.m.memberScopes(t.Context(), "hh-1", 1, "google")
	if !slices.Contains(got1, "https://www.googleapis.com/auth/drive") {
		t.Fatalf("user 1's scopes = %v", got1)
	}

	// The accounts list says which add-on wants which permission, with the same filter.
	list := e.do("GET", "/api/v0/mobile/household/hh-1/accounts", nil, bearer("tok-8")).want(200).json()["accounts"].([]any)
	ps := list[0].(map[string]any)["package_scopes"].([]any)
	if len(ps) != 1 || ps[0].(map[string]any)["scope"] != "https://www.googleapis.com/auth/tasks" || ps[0].(map[string]any)["package"] != "tasks" {
		t.Fatalf("user 8's package scopes = %v", ps)
	}
	if ms := list[1].(map[string]any)["package_scopes"].([]any); len(ms) != 0 {
		t.Fatalf("microsoft package scopes = %v", ms)
	}
}

// Nodes registered before shared existed (and legacy imports) are NULL, owner-only, until
// Start decides: computers not, ownerless nodes (admin key, legacy) yes, the rest by the owner's
// role in auth.
func TestBackfillShared(t *testing.T) {
	e := newEnv(t, envOpts{noMQTT: true})
	admin := e.auth.addUser(1, "hh-1", authn.RoleAdmin)
	member := e.auth.addUser(7, "hh-1", authn.RoleMember)
	byAdmin := e.registerWith(bearer(admin), "hh-1", "")
	byMember := e.registerWith(bearer(member), "hh-1", "")
	gone := e.registerWith(bearer(member), "hh-1", "")
	legacy := e.createNode("legacy-pi", "hh-1")
	adminDesk := e.registerWith(bearer(admin), "hh-1", "desktop")
	keyAgent := e.createNode("key-agent", "hh-1")
	for q, args := range map[string][]any{
		`UPDATE cc_nodes SET shared = NULL`:                                    nil,
		`UPDATE cc_nodes SET owner_user_id = 99 WHERE node_id = ?`:             {gone.id},
		`UPDATE cc_nodes SET install_mode = 'desktop-agent' WHERE node_id = ?`: {keyAgent.id},
	} {
		if _, err := e.d.Write.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	e.do("GET", "/api/v0/node/provider-token/google?user_id=7", nil, legacy.h()).want(403) // NULL: not shared yet
	if err := e.m.backfillShared(t.Context()); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]int64{byAdmin.id: 1, byMember.id: 0, gone.id: 0, legacy.id: 1, adminDesk.id: 0, keyAgent.id: 0} {
		if got := e.nodeShared(id); got != want {
			t.Fatalf("node %s shared = %v, want %d", id, got, want)
		}
	}
	e.do("GET", "/api/v0/node/provider-token/google?user_id=7", nil, legacy.h()).want(404)
}
