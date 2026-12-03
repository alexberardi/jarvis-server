package cc

import (
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// The node's registered name (the computer's hostname for a desktop agent) reaches the node
// list and the single-node view, so the apps can tell several computers in one room apart.
// A node registered without one (auth falls back to its id) answers null.
func TestNodeListCarriesRegisteredName(t *testing.T) {
	e := newEnv(t)
	owner := e.auth.addUser(1, "hh1", authn.RoleOwner)

	e.do("POST", "/api/v0/admin/nodes", map[string]any{"node_id": "desk", "household_id": "hh1", "room": "desktop", "name": "omarchy"}, adminH()).want(200)
	e.createNode("pi", "hh1") // no name: auth stores the node id

	// The provisioning-token path (the agent's sign-in enrolment and the pairing approval).
	tok := e.do("POST", "/api/v0/provisioning/token", map[string]any{"household_id": "hh1", "room": "desktop", "name": "laptop"}, bearer(owner)).want(201).json()
	e.do("POST", "/api/v0/nodes/register", map[string]any{"node_id": tok["node_id"], "provisioning_token": tok["token"]}, nil).want(201)

	want := map[string]any{"desk": "omarchy", "pi": nil, tok["node_id"].(string): "laptop"}
	l := e.do("GET", "/api/v0/admin/nodes", nil, bearer(owner)).want(200).list()
	if len(l) != len(want) {
		t.Fatalf("list: %v", l)
	}
	for _, row := range l {
		r := row.(map[string]any)
		name, ok := r["name"]
		if !ok || name != want[r["node_id"].(string)] {
			t.Fatalf("%v: name %v (present %v), want %v", r["node_id"], name, ok, want[r["node_id"].(string)])
		}
	}
	for id, w := range want {
		if got := e.do("GET", "/api/v0/admin/nodes/"+id, nil, bearer(owner)).want(200).json(); got["name"] != w {
			t.Fatalf("get %s: name %v, want %v", id, got["name"], w)
		}
	}
	// PATCH answers the same shape.
	if p := e.do("PATCH", "/api/v0/admin/nodes/desk", map[string]any{"room": "office"}, adminH()).want(200).json(); p["name"] != "omarchy" {
		t.Fatalf("patch: %v", p)
	}
}

// The primary-node picker's options carry the same name, so the picker can name computers.
func TestSmartHomeConfigNodeName(t *testing.T) {
	e := newEnv(t)
	tok := e.auth.addUser(1, "hh1", authn.RoleMember)
	e.createNode("pi", "hh1")
	e.do("POST", "/api/v0/admin/nodes", map[string]any{"node_id": "desk", "household_id": "hh1", "room": "desktop", "name": "omarchy"}, adminH()).want(200)

	r := e.do("GET", hhPath+"/smart-home/config", nil, bearer(tok)).want(200).json()
	want := map[string]any{"pi": nil, "desk": "omarchy"}
	nodes := r["nodes"].([]any)
	if len(nodes) != len(want) {
		t.Fatal(r)
	}
	for _, x := range nodes {
		o := x.(map[string]any)
		if n, ok := o["name"]; !ok || n != want[o["node_id"].(string)] {
			t.Fatalf("%v: name = %v (present %v)", o["node_id"], n, ok)
		}
	}
}

// #62: a heartbeat's name names a node that has none yet (a token-enrolled computer). It never
// renames a named one: the name a member gave it in the apps wins. A legacy beat without one, or
// an empty or overlong one, leaves it alone and still answers 200; one node's beat never names
// another.
func TestHeartbeatNamesUnnamedNode(t *testing.T) {
	e := newEnv(t)
	owner := e.auth.addUser(1, "hh1", authn.RoleOwner)
	desk := e.createNode("desk", "hh1") // unnamed: auth stores the node id
	pi := e.createNode("pi", "hh1")
	e.auth.mu.Lock()
	e.auth.nodes["pi"].name = "kitchen pi"
	e.auth.mu.Unlock()
	name := func(id string) any {
		t.Helper()
		return e.do("GET", "/api/v0/admin/nodes/"+id, nil, bearer(owner)).want(200).json()["name"]
	}
	beat := func(n testNode, body map[string]any) {
		t.Helper()
		e.do("POST", "/api/v0/admin/nodes/heartbeat", body, n.h()).want(200)
	}

	for _, body := range []map[string]any{
		{"is_busy": false}, // legacy: no name
		nil,
		{"name": ""},
		{"name": "   "},
		{"name": strings.Repeat("é", maxNodeNameLen+1)},
	} {
		beat(desk, body)
		if got := name("desk"); got != nil {
			t.Fatalf("beat %v named it: %v", body, got)
		}
	}
	beat(desk, map[string]any{"is_busy": false, "name": "  studio  "})
	if got := name("desk"); got != "studio" {
		t.Fatalf("named: %v", got)
	}
	beat(desk, map[string]any{"name": "omarchy"})
	beat(pi, map[string]any{"name": "raspberrypi"})
	if got := name("desk"); got != "studio" {
		t.Fatalf("a named node was renamed: %v", got)
	}
	if got := name("pi"); got != "kitchen pi" {
		t.Fatalf("a named node was renamed: %v", got)
	}
	// A non-string name is a validation error, like any other mistyped heartbeat key.
	e.do("POST", "/api/v0/admin/nodes/heartbeat", map[string]any{"name": 3}, desk.h()).want(400)
}

// A member moves a computer out of "desktop" into one of the household's rooms and renames it.
// A known room (any case) takes its own spelling and is linked, so the room's node count sees it;
// any other label is kept as typed. The next heartbeat keeps the member's name. Another
// household's member can't touch it, and bad values change nothing.
func TestUpdateNodeRoomAndName(t *testing.T) {
	e := newEnv(t)
	member := e.auth.addUser(1, "hh1", authn.RoleMember)
	stranger := e.auth.addUser(2, "hh2", authn.RoleOwner)
	office := e.createRoom(member, "Office", nil)
	e.do("POST", "/api/v0/admin/nodes", map[string]any{"node_id": "desk", "household_id": "hh1", "room": "desktop", "name": "omarchy"}, adminH()).want(200)
	path := "/api/v0/nodes/desk"

	got := e.do("PATCH", path, map[string]any{"room": " office ", "name": "Work laptop"}, bearer(member)).want(200).json()
	if got["room"] != "Office" || got["name"] != "Work laptop" {
		t.Fatalf("update: %v", got)
	}
	var roomID string
	if err := e.d.Read.QueryRow(`SELECT room_id FROM cc_nodes WHERE node_id = 'desk'`).Scan(&roomID); err != nil || roomID != office["id"] {
		t.Fatalf("room_id %q (%v), want %v", roomID, err, office["id"])
	}

	// The computer's own name in its next heartbeat doesn't undo the member's.
	e.auth.mu.Lock()
	key := e.auth.nodes["desk"].key
	e.auth.mu.Unlock()
	e.do("POST", "/api/v0/admin/nodes/heartbeat", map[string]any{"name": "omarchy"}, testNode{id: "desk", key: key}.h()).want(200)

	// Name alone; a free label unlinks the room.
	got = e.do("PATCH", path, map[string]any{"room": "Garage bench"}, bearer(member)).want(200).json()
	if got["room"] != "Garage bench" || got["name"] != "Work laptop" {
		t.Fatalf("room only: %v", got)
	}
	var linked *string
	if err := e.d.Read.QueryRow(`SELECT room_id FROM cc_nodes WHERE node_id = 'desk'`).Scan(&linked); err != nil || linked != nil {
		t.Fatalf("room_id %v (%v), want null", linked, err)
	}

	for _, body := range []map[string]any{{"room": "  "}, {"name": ""}, {"name": strings.Repeat("x", maxNodeNameLen+1)}, {"other": 1}} {
		e.do("PATCH", path, body, bearer(member)).want(400)
	}
	e.do("PATCH", path, map[string]any{"room": "Office"}, bearer(stranger)).want(403)
	e.do("PATCH", path, map[string]any{"room": "Office"}, nil).want(401)
	e.do("PATCH", "/api/v0/nodes/nosuch", map[string]any{"room": "Office"}, bearer(member)).want(404)
	if got = e.do("GET", "/api/v0/admin/nodes/desk", nil, bearer(member)).want(200).json(); got["room"] != "Garage bench" || got["name"] != "Work laptop" {
		t.Fatalf("after rejected updates: %v", got)
	}
}
