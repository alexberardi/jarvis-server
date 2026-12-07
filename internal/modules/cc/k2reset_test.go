package cc

import (
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// TestK2Reset: a household admin resets a node's key (decision 2026-12-06-k2-reset). The node
// confirms the nudge before forgetting its key, and cc marks needs_k2 on success.
func TestK2Reset(t *testing.T) {
	k2Wait = time.Minute // the node's answers below come long before; only the offline case waits it out
	defer func() { k2Wait = 15 * time.Second }()
	e := newEnv(t)
	admin := e.auth.addUser(1, "hh1", authn.RoleAdmin)
	power := e.auth.addUser(2, "hh1", authn.RolePowerUser)
	foreign := e.auth.addUser(3, "hh2", authn.RoleAdmin)
	n := e.createNode("n1", "hh1")
	other := e.createNode("n2", "hh1")
	e.do("POST", "/api/v0/admin/nodes/heartbeat", map[string]any{"needs_k2": false}, n.h()).want(200)
	c := e.dialNode(n)
	c.subscribe("jarvis/nodes/n1/#")
	path := "/api/v0/nodes/n1/k2/reset"
	mismatch := "The name typed doesn't match this node's name"

	// Who may, and the typed name (the room here: the node has no registered name).
	e.do("POST", path, map[string]any{}, bearer(admin)).want(400) // validation_error
	e.do("POST", path, map[string]any{"node_name": "kitchen"}, bearer(power)).detail(403, "User has power_user role, requires admin or higher")
	e.do("POST", path, map[string]any{"node_name": "kitchen"}, bearer(foreign)).detail(403, "User is not a member of this household")
	e.do("POST", path, map[string]any{"node_name": "garage"}, bearer(admin)).detail(400, mismatch)
	e.auth.mu.Lock()
	e.auth.nodes["n1"].name = "Office PC"
	e.auth.mu.Unlock()
	e.do("POST", path, map[string]any{"node_name": "kitchen"}, bearer(admin)).detail(400, mismatch)
	// A node with no household: the superuser only.
	e.createNode("lonely", "")
	super := e.auth.addUser(4, "", authn.RoleMember)
	e.auth.mu.Lock()
	su := e.auth.users[super]
	su.IsSuperuser = true
	e.auth.users[super] = su
	e.auth.mu.Unlock()
	e.do("POST", "/api/v0/nodes/lonely/k2/reset", map[string]any{"node_name": "kitchen"}, bearer(admin)).detail(403, "Not authorized")
	e.do("POST", "/api/v0/nodes/lonely/k2/reset", map[string]any{"node_name": "garage"}, bearer(super)).detail(400, mismatch)

	run := func() chan *resp {
		ch := make(chan *resp, 1)
		go func() { ch <- e.do("POST", path, map[string]any{"node_name": " office pc "}, bearer(admin)) }()
		return ch
	}
	needsK2 := func() bool {
		var v bool
		if err := e.d.Read.QueryRow(`SELECT needs_k2 FROM cc_nodes WHERE node_id = 'n1'`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}

	// The node refuses (or fails): nothing changes at cc.
	ch := run()
	p := payload(t, c.next())
	if len(p) != 1 {
		t.Fatalf("nudge carries more than request_id: %v", p)
	}
	rid := p["request_id"].(string)
	e.do("GET", "/api/v0/nodes/n1/k2/reset/"+rid, nil, other.h()).detail(403, "Node mismatch")
	e.do("GET", "/api/v0/nodes/n2/k2/reset/"+rid, nil, other.h()).detail(404, "No pending reset for this request")
	e.do("POST", "/api/v0/nodes/n1/k2/ack/"+rid, map[string]any{"success": false, "error": "disk full"}, n.h()).want(200)
	(<-ch).detail(502, "disk full")
	if needsK2() {
		t.Fatal("needs_k2 set after a failed reset")
	}

	// Success: confirmed once, acked, needs_k2 set at once.
	ch = run()
	rid = payload(t, c.next())["request_id"].(string)
	// A reset id is not a key to fetch.
	e.do("GET", "/api/v0/nodes/n1/k2/provision/"+rid, nil, n.h()).want(404)
	if r := e.do("GET", "/api/v0/nodes/n1/k2/reset/"+rid, nil, n.h()).want(200).json(); r["reset"] != true {
		t.Fatal(r)
	}
	e.do("GET", "/api/v0/nodes/n1/k2/reset/"+rid, nil, n.h()).detail(404, "No pending reset for this request")
	e.do("POST", "/api/v0/nodes/n1/k2/ack/"+rid, map[string]any{"success": true}, n.h()).want(200)
	if r := (<-ch).want(200).json(); r["ok"] != true || r["node_id"] != "n1" || r["needs_k2"] != true {
		t.Fatal(r)
	}
	if !needsK2() {
		t.Fatal("needs_k2 not set after the reset")
	}

	// Offline: a timeout that says nothing changed, and the pending reset goes with the call.
	k2Wait = time.Millisecond
	ch = run()
	rid = payload(t, c.next())["request_id"].(string)
	(<-ch).detail(504, "Node did not acknowledge the reset; it may be offline. Its key was not changed.")
	e.do("GET", "/api/v0/nodes/n1/k2/reset/"+rid, nil, n.h()).want(404)
}
