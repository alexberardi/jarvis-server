package cc

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

func TestSealedWriteRelay(t *testing.T) {
	e := newEnv(t)
	owner := e.auth.addUser(1, "hh1", authn.RoleMember)
	stranger := e.auth.addUser(2, "hh2", authn.RoleMember)
	n := e.createNode("n1", "hh1")
	other := e.createNode("n2", "hh1")
	c := e.dialNode(n)
	c.subscribe("jarvis/nodes/n1/#")
	enc := base64.StdEncoding.EncodeToString(make([]byte, 32))
	body := map[string]any{"package": "weather", "request_id": "r1", "keys": []string{"WEATHER_API_KEY", "UNITS"},
		"enc": enc, "ciphertext": "Y2lwaGVydGV4dC1ub3QtcGxhaW4="}

	// No pinned key yet: nothing to seal to.
	e.do("POST", "/api/v0/nodes/n1/secrets/sealed", body, bearer(owner)).want(409)
	k, _ := ecdh.X25519().GenerateKey(rand.Reader)
	e.do("PUT", "/api/v0/node/public-key", map[string]any{"public_key": base64.StdEncoding.EncodeToString(k.PublicKey().Bytes())}, n.h()).want(200)

	e.do("POST", "/api/v0/nodes/n1/secrets/sealed", body, nil).want(401)
	e.do("POST", "/api/v0/nodes/n1/secrets/sealed", body, bearer(stranger)).want(403)
	for name, bad := range map[string]map[string]any{
		"no keys":     {"package": "weather", "request_id": "r1", "keys": []string{}, "enc": enc, "ciphertext": "eA=="},
		"short enc":   {"package": "weather", "request_id": "r1", "keys": []string{"A"}, "enc": "eA==", "ciphertext": "eA=="},
		"extra field": {"package": "weather", "request_id": "r1", "keys": []string{"A"}, "enc": enc, "ciphertext": "eA==", "value": "x"},
	} {
		if got := e.do("POST", "/api/v0/nodes/n1/secrets/sealed", bad, bearer(owner)); got.status != 422 {
			t.Errorf("%s: %d", name, got.status)
		}
	}
	p := e.do("POST", "/api/v0/nodes/n1/secrets/sealed", body, bearer(owner)).want(201).json()
	if m := payload(t, c.next()); m["push_id"] != p["id"] || m["config_type"] != "settings:sealed" {
		t.Fatal(m)
	}
	e.do("GET", "/api/v0/nodes/n1/config/pending", nil, other.h()).want(403)
	l := e.do("GET", "/api/v0/nodes/n1/config/pending", nil, n.h()).want(200).list()
	if len(l) != 1 {
		t.Fatal(l)
	}
	item := l[0].(map[string]any)
	sealed, _ := item["sealed"].(map[string]any)
	if item["ciphertext"] != body["ciphertext"] || sealed["package"] != "weather" || sealed["request_id"] != "r1" ||
		sealed["enc"] != enc || sealed["user_id"] != float64(1) || len(sealed["keys"].([]any)) != 2 || sealed["admin"] != false {
		t.Fatalf("pending item: %v", item)
	}
	// Gone once the node acks it, as an auth push.
	if r := e.do("POST", "/api/v0/nodes/n1/config/"+p["id"].(string)+"/ack", nil, n.h()).want(200).json(); r["status"] != "consumed_and_deleted" {
		t.Fatal(r)
	}
	var left int
	e.d.Read.QueryRow(`SELECT COUNT(*) FROM cc_config_pushes`).Scan(&left)
	if left != 0 {
		t.Fatalf("%d pushes kept", left)
	}
}

// The envelope says whether the sender may change a household-wide key: a household admin or owner,
// or a superuser (the node refuses anyone else's, nodesettings.ApplySealed).
func TestSealedWriteSaysWhetherTheSenderIsAnAdmin(t *testing.T) {
	e := newEnv(t)
	member := e.auth.addUser(1, "hh1", authn.RoleMember)
	admin := e.auth.addUser(2, "hh1", authn.RoleAdmin)
	owner := e.auth.addUser(3, "hh1", authn.RoleOwner)
	super := e.auth.addUser(4, "", authn.RoleMember)
	e.auth.mu.Lock()
	su := e.auth.users[super]
	su.IsSuperuser = true
	e.auth.users[super] = su
	e.auth.mu.Unlock()
	n := e.createNode("n1", "hh1")
	ln := e.createNode("lonely", "")
	k, _ := ecdh.X25519().GenerateKey(rand.Reader)
	pub := map[string]any{"public_key": base64.StdEncoding.EncodeToString(k.PublicKey().Bytes())}
	e.do("PUT", "/api/v0/node/public-key", pub, n.h()).want(200)
	e.do("PUT", "/api/v0/node/public-key", pub, ln.h()).want(200)
	body := map[string]any{"package": "spotify", "request_id": "r1", "keys": []string{"SPOTIFY_CLIENT_ID"},
		"enc": base64.StdEncoding.EncodeToString(make([]byte, 32)), "ciphertext": "eA=="}
	for who, want := range map[string]bool{member: false, admin: true, owner: true} {
		e.d.Write.Exec(`DELETE FROM cc_config_pushes`)
		e.do("POST", "/api/v0/nodes/n1/secrets/sealed", body, bearer(who)).want(201)
		l := e.do("GET", "/api/v0/nodes/n1/config/pending", nil, n.h()).want(200).list()
		if got := l[0].(map[string]any)["sealed"].(map[string]any)["admin"]; got != want {
			t.Errorf("%s: admin = %v, want %v", who, got, want)
		}
	}
	// A superuser outside the home (a node with no household).
	e.do("POST", "/api/v0/nodes/lonely/secrets/sealed", body, bearer(super)).want(201)
	l := e.do("GET", "/api/v0/nodes/lonely/config/pending", nil, ln.h()).want(200).list()
	if got := l[0].(map[string]any)["sealed"].(map[string]any)["admin"]; got != true {
		t.Errorf("superuser: admin = %v", got)
	}
}

func TestSecretsStatus(t *testing.T) {
	e := newEnv(t)
	one := e.auth.addUser(1, "hh1", authn.RoleMember)
	two := e.auth.addUser(3, "hh1", authn.RoleMember)
	stranger := e.auth.addUser(2, "hh2", authn.RoleMember)
	n := e.createNode("n1", "hh1")
	other := e.createNode("n2", "hh1")

	r := e.do("GET", "/api/v0/nodes/n1/secrets/status", nil, bearer(one)).want(200).json()
	if r["updated_at"] != nil || len(r["packages"].([]any)) != 0 || r["has_key"] != false {
		t.Fatalf("before a report: %v", r)
	}
	report := map[string]any{"packages": []any{map[string]any{"name": "weather", "personal": 1, "secrets": []any{
		map[string]any{"key": "WEATHER_API_KEY", "scope": "integration", "description": "", "value_type": "string",
			"required": true, "is_sensitive": true, "is_set": true, "value": "leaked-by-a-bad-node"},
		map[string]any{"key": "UNITS", "scope": "integration", "description": "", "value_type": "string",
			"required": false, "is_sensitive": false, "is_set": true, "value": "metric"},
		map[string]any{"key": "CALENDAR_PASSWORD", "scope": "user", "description": "", "value_type": "string",
			"required": false, "is_sensitive": true, "is_set": true, "users_set": []int{1}},
	}}}}
	e.do("PUT", "/api/v0/nodes/n1/secrets/status", report, other.h()).want(403)
	e.do("PUT", "/api/v0/nodes/n1/secrets/status", report, n.h()).want(204)
	e.do("GET", "/api/v0/nodes/n1/secrets/status", nil, bearer(stranger)).want(403)

	var stored string
	e.d.Read.QueryRow(`SELECT packages FROM cc_node_secrets_status WHERE node_id = 'n1'`).Scan(&stored)
	if strings.Contains(stored, "leaked") {
		t.Fatalf("a sensitive value was stored: %s", stored)
	}
	set := func(u string) map[string]any {
		r := e.do("GET", "/api/v0/nodes/n1/secrets/status", nil, bearer(u)).want(200).json()
		b, _ := json.Marshal(r)
		if strings.Contains(string(b), "users_set") || strings.Contains(string(b), "leaked") || r["updated_at"] == nil {
			t.Fatalf("status: %s", b)
		}
		out := map[string]any{}
		for _, s := range r["packages"].([]any)[0].(map[string]any)["secrets"].([]any) {
			s := s.(map[string]any)
			out[s["key"].(string)] = s["is_set"]
			if s["key"] == "UNITS" && s["value"] != "metric" {
				t.Errorf("a choice's value isn't shown: %v", s)
			}
		}
		return out
	}
	if s := set(one); s["CALENDAR_PASSWORD"] != true || s["WEATHER_API_KEY"] != true {
		t.Errorf("user 1: %v", s)
	}
	if s := set(two); s["CALENDAR_PASSWORD"] != false {
		t.Errorf("user 3 sees user 1's personal key as theirs: %v", s)
	}
}
