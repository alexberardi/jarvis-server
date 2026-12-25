package cc

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/mdns"
)

func TestSpeakerSetup(t *testing.T) {
	var mu sync.Mutex
	var sent map[string]string
	status := map[string]any{"state": "CONNECTING", "message": "Connecting to MapleHome...", "progress_percent": 35}
	speaker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/info":
			json.NewEncoder(w).Encode(map[string]any{"node_id": "pi-abc", "firmware_version": "1.2.3", "setup_mode": "lan"})
		case "GET /api/v1/scan-networks":
			json.NewEncoder(w).Encode(map[string]any{"networks": []map[string]any{{"ssid": "MapleHome", "signal_strength": -40, "security": "WPA2"}}})
		case "POST /api/v1/provision":
			json.NewDecoder(r.Body).Decode(&sent)
			json.NewEncoder(w).Encode(map[string]any{"success": true, "message": "Credentials received."})
		case "GET /api/v1/status":
			json.NewEncoder(w).Encode(status)
		default:
			http.NotFound(w, r)
		}
	}))
	defer speaker.Close()
	host, portS, _ := net.SplitHostPort(speaker.Listener.Addr().String())
	port, _ := strconv.Atoi(portS)

	browses := 0
	found := []mdns.Found{{Service: mdns.SetupServiceType, Instance: "Jarvis setup", Addrs: []string{host}, Port: port}}
	e := newEnv(t, envOpts{configure: func(m *Module) {
		m.lanAddr = func() string { return "192.168.1.5" }
		m.smart = &smartHome{browse: func(context.Context) ([]mdns.Found, error) { browses++; return found, nil }}
	}})
	tok := e.auth.addUser(1, "hh1", authn.RoleMember)
	stranger := e.auth.addUser(2, "hh2", authn.RoleOwner)
	q := hhPath + "/lan-devices/speaker?address=" + host + "&port=" + portS

	// Info and networks come from the speaker; a speaker jarvisd heard isn't browsed for again.
	e.do("GET", hhPath+"/lan-devices", nil, bearer(tok)).want(200)
	got := e.do("GET", q, nil, bearer(tok)).want(200).json()
	if got["info"].(map[string]any)["node_id"] != "pi-abc" || got["networks"].([]any)[0].(map[string]any)["ssid"] != "MapleHome" {
		t.Fatalf("info: %v", got)
	}
	if browses != 1 {
		t.Fatalf("browsed %d times, want 1", browses)
	}

	// SSRF guard: only what the browse heard as a setup speaker, and only for members.
	e.do("GET", hhPath+"/lan-devices/speaker?address=10.0.0.9&port="+portS, nil, bearer(tok)).want(404)
	e.do("GET", hhPath+"/lan-devices/speaker?address="+host+"&port=1", nil, bearer(tok)).want(404)
	found = append(found, mdns.Found{Service: "_hue._tcp", Addrs: []string{"10.0.0.7"}, Port: 80})
	e.do("GET", hhPath+"/lan-devices/speaker?address=10.0.0.7&port=80", nil, bearer(tok)).want(404)
	e.do("GET", q, nil, bearer(stranger)).want(403)
	e.do("POST", hhPath+"/lan-devices/speaker/provision", map[string]any{"address": "10.0.0.9", "port": 80, "wifi_ssid": "x"}, bearer(tok)).want(404)

	// Provision hands the speaker a fresh token for this household and jarvisd's LAN address.
	p := e.do("POST", hhPath+"/lan-devices/speaker/provision", map[string]any{
		"address": host, "port": port, "wifi_ssid": "MapleHome", "wifi_password": "hunter22"}, bearer(tok)).want(200).json()
	nodeID, _ := p["node_id"].(string)
	mu.Lock()
	if nodeID == "" || sent["node_id"] != nodeID || sent["household_id"] != "hh1" || sent["wifi_ssid"] != "MapleHome" ||
		sent["wifi_password"] != "hunter22" || sent["command_center_url"] != "http://192.168.1.5:7703" || sent["provisioning_token"] == "" {
		t.Fatalf("provision: %v sent %v", p, sent)
	}
	mu.Unlock()

	// #127: from the web app the request comes through the admin gateway with the admin
	// listener's Host; the speaker still gets cc's listener, not the admin port (which 401s).
	gw := bearer(tok)
	gw["Host"], gw["X-Jarvis-Gateway-Prefix"] = "192.168.1.5:17710", "/api/cc"
	p = e.do("POST", hhPath+"/lan-devices/speaker/provision", map[string]any{
		"address": host, "port": port, "wifi_ssid": "MapleHome", "wifi_password": "hunter22"}, gw).want(200).json()
	nodeID, _ = p["node_id"].(string)
	mu.Lock()
	if sent["command_center_url"] != "http://192.168.1.5:7703" {
		t.Fatalf("through the gateway the speaker got command_center_url %q, want cc's listener", sent["command_center_url"])
	}
	mu.Unlock()

	// Status is the speaker's until the node registers, then PROVISIONED from jarvisd's own records.
	st := q[len(hhPath+"/lan-devices/speaker"):]
	statusPath := hhPath + "/lan-devices/speaker/status" + st + "&node_id=" + nodeID
	if s := e.do("GET", statusPath, nil, bearer(tok)).want(200).json(); s["state"] != "CONNECTING" {
		t.Fatalf("status: %v", s)
	}
	e.do("POST", "/api/v0/nodes/register", map[string]any{"node_id": nodeID, "provisioning_token": sent["provisioning_token"]}, nil).want(201)
	speaker.Close()
	if s := e.do("GET", statusPath, nil, bearer(tok)).want(200).json(); s["state"] != "PROVISIONED" {
		t.Fatalf("status after register: %v", s)
	}
	// Another household's member can't read it.
	e.do("GET", statusPath, nil, bearer(stranger)).want(403)
}
