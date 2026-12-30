package cc

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// The add-on's Secrets page (docs/SETUP-PARITY.md, build item 3): what one package needs from the
// person asking, and a real check that it works for them. Both are answered by the node, live,
// because a package's fields and options can follow what that person already chose. Values are
// written with the sealed route (sealedsecrets.go); the node never answers a sensitive one.

// Vars for tests. The check reads one real event or email, so it gets longer.
var (
	addonSetupTimeout = 15 * time.Second
	addonCheckTimeout = 45 * time.Second
)

const (
	addonSetupMaxBody = 64 << 10
	addonMaxDraft     = 64
	addonMaxValue     = 4096
)

func (m *Module) registerAddonSetup(mux *http.ServeMux) {
	const p = "/api/v0/nodes/{node_id}/packages/{package}/"
	mux.HandleFunc("POST "+p+"setup", m.user(m.handleAddonSetup))
	mux.HandleFunc("POST "+p+"check", m.user(m.handleAddonCheck))
}

// handleAddonSetup is POST …/packages/{package}/setup {"draft"?}: the package's sign-ins, fields
// and choices for the caller. draft holds choices made on the page and not saved yet, so the
// fields that follow them show; it carries no secret (the page sends choices only).
func (m *Module) handleAddonSetup(w http.ResponseWriter, r *http.Request, u authn.User) {
	var in struct {
		Draft map[string]string `json:"draft"`
	}
	if !decodeJSON(w, r, addonSetupMaxBody, &in) {
		return
	}
	ok := len(in.Draft) <= addonMaxDraft
	for k, v := range in.Draft {
		ok = ok && okName(k) && len(v) <= addonMaxValue
	}
	if !ok {
		detail(w, http.StatusUnprocessableEntity, "draft is at most 64 choices of at most 4096 characters")
		return
	}
	if _, out := m.askAddon(w, r, u, "setup/describe", addonSetupTimeout, map[string]any{"draft": in.Draft}); out != nil {
		// An add-on's own sign-in (Spotify) returns through the relay's https bounce when there is one:
		// providers take only https or 127.0.0.1, and a LAN install is neither.
		if relay := m.oauthRelay(r.Context()); relay != "" && out["ok"] == true {
			out["sign_in_redirect"] = relay + "/oauth/bounce"
		}
		httpx.WriteJSON(w, http.StatusOK, out)
	}
}

// handleAddonCheck is POST …/packages/{package}/check {"request_id"?}: the node applies the sealed
// write with that request id first, then tries the package for the caller.
func (m *Module) handleAddonCheck(w http.ResponseWriter, r *http.Request, u authn.User) {
	var in struct {
		RequestID string `json:"request_id"`
	}
	if !decodeJSON(w, r, addonSetupMaxBody, &in) {
		return
	}
	if len(in.RequestID) > sealedMaxName {
		detail(w, http.StatusUnprocessableEntity, "request_id is too long")
		return
	}
	n, out := m.askAddon(w, r, u, "setup/check", addonCheckTimeout, map[string]any{"request_id": in.RequestID})
	if out == nil {
		return
	}
	if err := m.noteAddonCheck(r.Context(), n, r.PathValue("package"), u.ID, out["state"]); err != nil {
		m.internalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// askAddon sends one setup request to the node as the caller and returns its answer. A nil answer
// means the response is already written.
func (m *Module) askAddon(w http.ResponseWriter, r *http.Request, u authn.User, topic string, timeout time.Duration, body map[string]any) (*nodeRow, map[string]any) {
	ctx := r.Context()
	pkg := r.PathValue("package")
	if !okName(pkg) {
		detail(w, http.StatusUnprocessableEntity, "The package name is too long")
		return nil, nil
	}
	n, err := m.requireNodeAccess(ctx, u, r.PathValue("node_id"), authn.RoleMember, "Not authorized")
	if err != nil {
		m.writeErr(w, err)
		return nil, nil
	}
	if !m.bus.Available() {
		detail(w, http.StatusServiceUnavailable, "MQTT client not available")
		return nil, nil
	}
	noAnswer := map[string]any{"ok": false, "code": "no_answer", "error": "This device didn't answer. Is it on, and is its Jarvis up to date?"}
	if up, known := m.bus.NodeSession(n.nodeID); known && !up {
		return n, noAnswer // nobody is there to answer: don't wait it out
	}
	body["package"], body["user_id"] = pkg, u.ID
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	raw, err := m.bus.Request(rctx, n.nodeID, topic, body)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil
		}
		// An agent too old to know the topic never answers: the same as a computer that's off.
		return n, noAnswer
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		detail(w, http.StatusBadGateway, "Node returned invalid response")
		return nil, nil
	}
	return n, out
}

// noteAddonCheck keeps the last verdict that says anything: ready adds the row, failed removes it.
func (m *Module) noteAddonCheck(ctx context.Context, n *nodeRow, pkg string, userID int64, state any) error {
	var err error
	switch state {
	case "ready":
		_, err = m.deps.DB.Write.ExecContext(ctx, `INSERT INTO cc_addon_checks (node_id, package, user_id, passed_at) VALUES (?, ?, ?, ?)
			ON CONFLICT (node_id, package, user_id) DO UPDATE SET passed_at = excluded.passed_at`,
			n.nodeID, pkg, userID, dbTime(m.now()))
	case "failed":
		_, err = m.deps.DB.Write.ExecContext(ctx, `DELETE FROM cc_addon_checks WHERE node_id = ? AND package = ? AND user_id = ?`, n.nodeID, pkg, userID)
	}
	return err
}
