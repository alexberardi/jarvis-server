package cc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
	"github.com/alexberardi/jarvis-server/internal/platform/mdns"
)

// Speaker setup from the web (docs/SIMPLE-SETUP.md, Speaker 1-2). A browser can't reach a Jarvis
// speaker's setup API itself (plain http on the LAN, no CORS), so jarvisd talks to it for the
// page. It only ever talks to an address:port its own mDNS browse heard announcing
// _jarvis-setup._tcp, never one the caller makes up. K2 is not sent: the admin never handles it
// (DESIGN.md §16); a speaker without one asks for it and the phone makes it later.

// speakerSeenTTL is how long a speaker heard on the LAN stays allowed: one provisioning token's
// life, so the page can poll its status while it changes networks.
const speakerSeenTTL = provisioningTTL

var speakerClient = &http.Client{
	Timeout: 10 * time.Second,
	// The speaker answers directly; following a redirect would leave the allowed address.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// noteSpeakers remembers the setup speakers a browse heard.
func (m *Module) noteSpeakers(found []mdns.Found) {
	m.smart.mu.Lock()
	defer m.smart.mu.Unlock()
	if m.smart.speakers == nil {
		m.smart.speakers = map[string]time.Time{}
	}
	for _, f := range found {
		if f.Service == mdns.SetupServiceType && len(f.Addrs) > 0 {
			m.smart.speakers[net.JoinHostPort(f.Addrs[0], strconv.Itoa(f.Port))] = m.now()
		}
	}
}

func (m *Module) speakerHeard(hostport string) bool {
	m.smart.mu.Lock()
	defer m.smart.mu.Unlock()
	seen, ok := m.smart.speakers[hostport]
	return ok && m.now().Sub(seen) < speakerSeenTTL
}

func (m *Module) lanBrowse(ctx context.Context) ([]mdns.Found, error) {
	browse := m.smart.browse
	if browse == nil {
		browse = defaultLANBrowse
	}
	found, err := browse(ctx)
	m.noteSpeakers(found)
	return found, err
}

// speakerBase checks household access and that address/port is a setup speaker jarvisd heard
// (browsing again when it isn't remembered), and returns its base URL.
func (m *Module) speakerBase(w http.ResponseWriter, r *http.Request, a provAuth, address string, port int) (string, bool) {
	if err := m.householdAccess(r.Context(), a, r.PathValue("household_id")); err != nil {
		m.writeErr(w, err)
		return "", false
	}
	hostport := net.JoinHostPort(address, strconv.Itoa(port))
	if address == "" || port <= 0 || port > 65535 {
		detail(w, http.StatusBadRequest, "address and port are required")
		return "", false
	}
	if !m.speakerHeard(hostport) {
		_, _ = m.lanBrowse(r.Context())
		if !m.speakerHeard(hostport) {
			detail(w, http.StatusNotFound, "That speaker isn't on your Wi-Fi any more. Look again.")
			return "", false
		}
	}
	return "http://" + hostport, true
}

func queryPort(r *http.Request) int {
	p, _ := strconv.Atoi(r.URL.Query().Get("port"))
	return p
}

// speakerCall does one request to the speaker and decodes its JSON answer into out.
func speakerCall(ctx context.Context, method, url string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := speakerClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("speaker answered %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 256<<10)).Decode(out)
}

func (m *Module) speakerUnreachable(w http.ResponseWriter, err error) {
	m.deps.Log.Warn("cc: speaker setup: speaker request failed", "err", err)
	detail(w, http.StatusBadGateway, "Jarvis couldn't reach the speaker. Check it is plugged in, then try again.")
}

// handleSpeakerInfo is GET .../lan-devices/speaker?address=&port=: the speaker's own info and
// the Wi-Fi networks it can see.
func (m *Module) handleSpeakerInfo(w http.ResponseWriter, r *http.Request, a provAuth) {
	base, ok := m.speakerBase(w, r, a, r.URL.Query().Get("address"), queryPort(r))
	if !ok {
		return
	}
	var info map[string]any
	var scan struct {
		Networks []map[string]any `json:"networks"`
	}
	if err := speakerCall(r.Context(), http.MethodGet, base+"/api/v1/info", nil, &info); err != nil {
		m.speakerUnreachable(w, err)
		return
	}
	if err := speakerCall(r.Context(), http.MethodGet, base+"/api/v1/scan-networks", nil, &scan); err != nil {
		m.speakerUnreachable(w, err)
		return
	}
	if scan.Networks == nil {
		scan.Networks = []map[string]any{}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"info": info, "networks": scan.Networks})
}

// handleSpeakerProvision is POST .../lan-devices/speaker/provision {address, port, wifi_ssid,
// wifi_password}: mints a provisioning token for this household and hands it to the speaker with
// jarvisd's address. The room is set afterwards (PATCH /nodes/{id}); returns {node_id}.
func (m *Module) handleSpeakerProvision(w http.ResponseWriter, r *http.Request, a provAuth) {
	b, _, ok := readBody(w, r, false)
	if !ok {
		return
	}
	address, _ := b.str("address", true)
	port, _ := b.integer("port", true)
	ssid, _ := b.str("wifi_ssid", true)
	password, _ := b.str("wifi_password", false)
	if !b.done(w) {
		return
	}
	base, ok := m.speakerBase(w, r, a, address, int(port))
	if !ok {
		return
	}
	hh := r.PathValue("household_id")
	var by *int64
	if !a.admin {
		by = &a.user.ID
	}
	shared, err := m.mintsShared(r.Context(), a, hh)
	if err != nil {
		m.writeErr(w, err)
		return
	}
	token, nodeID, _, err := m.mintProvisioningToken(r.Context(), hh, nil, nil, "", by, shared)
	if err != nil {
		m.writeErr(w, err)
		return
	}
	urls := map[string]any{}
	m.addNodeURLs(r, urls)
	ccURL, _ := urls["node_command_center_url"].(string)
	cfgURL, _ := urls["node_config_service_url"].(string)
	var res struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	err = speakerCall(r.Context(), http.MethodPost, base+"/api/v1/provision", map[string]string{
		"wifi_ssid": ssid, "wifi_password": password, "room": "", "command_center_url": ccURL,
		"config_service_url": cfgURL, "household_id": hh, "node_id": nodeID, "provisioning_token": token,
	}, &res)
	if err != nil {
		m.speakerUnreachable(w, err)
		return
	}
	if !res.Success {
		m.deps.Log.Info("cc: speaker setup: speaker refused", "message", res.Message)
		detail(w, http.StatusConflict, "The speaker is already setting itself up. Wait a minute, then try again.")
		return
	}
	m.deps.Log.Info("cc: speaker setup: credentials sent", "node", nodeID, "household", hh)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"node_id": nodeID})
}

// handleSpeakerStatus is GET .../lan-devices/speaker/status?address=&port=&node_id=: PROVISIONED
// once the node registered in this household (the speaker may have left the setup API by then),
// else the speaker's own status.
func (m *Module) handleSpeakerStatus(w http.ResponseWriter, r *http.Request, a provAuth) {
	q := r.URL.Query()
	if err := m.householdAccess(r.Context(), a, r.PathValue("household_id")); err != nil {
		m.writeErr(w, err)
		return
	}
	if id := q.Get("node_id"); id != "" {
		if n, err := m.nodeByID(r.Context(), id); err == nil && n.householdID.String == r.PathValue("household_id") {
			httpx.WriteJSON(w, http.StatusOK, map[string]any{"state": "PROVISIONED", "node_id": id})
			return
		}
	}
	base, ok := m.speakerBase(w, r, a, q.Get("address"), queryPort(r))
	if !ok {
		return
	}
	var st map[string]any
	if err := speakerCall(r.Context(), http.MethodGet, base+"/api/v1/status", nil, &st); err != nil {
		m.speakerUnreachable(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, st)
}
