package cc

import (
	"testing"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// An uninstall that completes drops the node's settings snapshots (item 244): they are sealed
// whole-node copies jarvisd can't trim to one package, and they hold the removed package's
// values. The apps ask for a fresh one, which the agent builds from its cleaned store. A failed
// uninstall keeps them; another node's stay.
func TestUninstallDropsTheNodesSettingsSnapshots(t *testing.T) {
	e := newEnv(t, envOpts{noMQTT: true})
	member := e.auth.addUser(1, "hh1", authn.RoleMember)
	n := e.createNode("n1", "hh1")
	e.createNode("n2", "hh1")
	for _, node := range []string{"n1", "n2"} {
		if _, err := e.d.Write.Exec(`INSERT INTO cc_settings_requests (request_id, node_id, status, created_at, expires_at)
			VALUES (?, ?, 'fulfilled', '2026-12-28T17:00:00Z', '2026-12-28T17:05:00Z')`, "r-"+node, node); err != nil {
			t.Fatal(err)
		}
		if _, err := e.d.Write.Exec(`INSERT INTO cc_settings_snapshots (snapshot_id, node_id, request_id, ciphertext, nonce, tag,
			aad_node_id, aad_schema_version, aad_commands_schema_version, aad_revision, aad_request_id, created_at)
			VALUES (?, ?, ?, 'c', 'n', 't', ?, 1, 1, 1, ?, '2026-12-28T17:00:01Z')`, "s-"+node, node, "r-"+node, node, "r-"+node); err != nil {
			t.Fatal(err)
		}
	}
	count := func(table, node string) (c int) {
		t.Helper()
		if err := e.d.Read.QueryRow(`SELECT COUNT(*) FROM `+table+` WHERE node_id = ?`, node).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	const path = "/api/v0/nodes/n1/package-uninstall"
	uninstall := func(ok bool) {
		t.Helper()
		rid := e.do("POST", path, map[string]any{"command_name": "get_calendar_events", "component_type": "command"},
			bearer(member)).want(201).json()["id"].(string)
		e.do("POST", path+"/"+rid+"/results", map[string]any{"success": ok}, n.h()).want(200)
	}
	uninstall(false)
	if count("cc_settings_snapshots", "n1") != 1 {
		t.Fatal("a failed uninstall dropped the snapshots")
	}
	uninstall(true)
	if count("cc_settings_snapshots", "n1") != 0 || count("cc_settings_requests", "n1") != 0 {
		t.Fatal("the uninstalled package's values are still in n1's settings snapshots")
	}
	if count("cc_settings_snapshots", "n2") != 1 {
		t.Fatal("another node's snapshot went too")
	}
}
