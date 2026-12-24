package cc

import "testing"

// The token response carries the node URLs (additive: the legacy fields are unchanged).
func TestProvisioningTokenNodeURLs(t *testing.T) {
	lan := "192.168.1.50"
	e := newEnv(t, envOpts{configure: func(m *Module) { m.lanAddr = func() string { return lan } }})
	member := e.auth.addUser(1, "hh1", "member")

	// The test server is reached as 127.0.0.1 — the loopback case.
	tok := e.do("POST", "/api/v0/provisioning/token", map[string]any{"household_id": "hh1"}, bearer(member)).want(201).json()
	if tok["node_command_center_url"] != "http://192.168.1.50:7703" || tok["node_config_service_url"] != "http://192.168.1.50:7700" {
		t.Fatalf("node URLs: %v", tok)
	}
	for _, k := range []string{"token", "node_id", "expires_at", "expires_in"} {
		if _, ok := tok[k]; !ok {
			t.Fatalf("legacy field %q missing: %v", k, tok)
		}
	}

	// No LAN address: the fields are omitted rather than handing the node a loopback URL.
	lan = ""
	tok = e.do("POST", "/api/v0/provisioning/token", map[string]any{"household_id": "hh1"}, bearer(member)).want(201).json()
	if _, ok := tok["node_command_center_url"]; ok {
		t.Fatalf("node_command_center_url present without a LAN address: %v", tok)
	}
	if _, ok := tok["node_config_service_url"]; ok {
		t.Fatalf("node_config_service_url present without a LAN address: %v", tok)
	}
}
