package cc

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// nodeToolsWait: how long GET /mobile/nodes/{id}/tools waits for the node's report (§5; a var
// for tests).
var nodeToolsWait = 10 * time.Second

// handleNodeTools asks a node for its tools, commands and installed packages (doc 12 §3.6).
// CC publishes report_tools on the node's commands topic (no `trusted`, D4; the node verifies
// it through /commands/{rid}/verify) and waits for the node's POST to
// /mobile/node-tool-reports/{rid}, which the shared result sink hands to this request's slot
// (node auth, rid bound to this node). A node that doesn't answer yields 200 with empty lists
// (D40 12.Q9), now logged.
func (m *Module) handleNodeTools(w http.ResponseWriter, r *http.Request, u authn.User) {
	ctx := r.Context()
	nodeID := r.PathValue("node_id")
	n, err := m.nodeByID(ctx, nodeID)
	if errors.Is(err, sql.ErrNoRows) {
		detail(w, http.StatusNotFound, "Node not found")
		return
	}
	if err != nil {
		m.internalError(w, err)
		return
	}
	// D40 12.Q5: a node with no household fails closed (legacy skipped the check).
	if !n.householdID.Valid || n.householdID.String == "" {
		detail(w, http.StatusForbidden, "Not authorized")
		return
	}
	if err := m.requireRole(ctx, u.ID, n.householdID.String, authn.RoleMember); err != nil {
		m.writeErr(w, err)
		return
	}

	out := map[string]any{"client_tools": []any{}, "available_commands": []any{}, "installed_packages": []any{}}
	report, ok := m.requestNodeTools(ctx, nodeID)
	if !ok {
		httpx.WriteJSON(w, http.StatusOK, out)
		return
	}
	// D8: a report missing a key degrades to an empty list (legacy raised a KeyError → 500).
	for k := range out {
		if v, ok := report[k]; ok && v != nil {
			out[k] = v
		}
	}
	if err := m.annotatePackageStores(ctx, nodeID, n.householdID.String, out["installed_packages"]); err != nil {
		m.internalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// annotatePackageStores adds, to each installed package whose store is recorded (decision 5),
// pantry_store_id and the store's pantry_store_name, or pantry_store_removed when the store is
// no longer in the household's list: the package runs, but has no updates. Additive keys; a
// package installed before stores were recorded is left as the node reported it.
func (m *Module) annotatePackageStores(ctx context.Context, nodeID, householdID string, pkgs any) error {
	list, _ := pkgs.([]any)
	if len(list) == 0 {
		return nil
	}
	rows, err := m.deps.DB.Read.QueryContext(ctx,
		`SELECT command_name, pantry_store_id FROM cc_node_package_stores WHERE node_id = ?`, nodeID)
	if err != nil {
		return err
	}
	defer rows.Close()
	recorded := map[string]string{}
	for rows.Next() {
		var name, id string
		if err := rows.Scan(&name, &id); err != nil {
			return err
		}
		recorded[name] = id
	}
	if err := rows.Err(); err != nil || len(recorded) == 0 {
		return err
	}
	names := map[string]string{}
	for _, s := range m.PantryStores(ctx, householdID) {
		names[s.ID] = s.Name
	}
	for _, e := range list {
		p, _ := e.(map[string]any)
		name, _ := p["name"].(string)
		id, ok := recorded[name]
		if !ok {
			continue
		}
		p["pantry_store_id"] = id
		if n, listed := names[id]; listed {
			p["pantry_store_name"] = n
		} else {
			p["pantry_store_removed"] = true
		}
	}
	return nil
}

func (m *Module) requestNodeTools(ctx context.Context, nodeID string) (map[string]any, bool) {
	if !m.bus.Available() {
		m.deps.Log.Warn("cc: node tools unavailable: MQTT not available", "node", nodeID)
		return nil, false
	}
	raw, err := m.reportTools(ctx, nodeID, nodeToolsWait)
	if err != nil {
		m.deps.Log.Warn("cc: node did not report its tools; answering empty", "node", nodeID, "err", err)
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // opaque pass-through: keep numbers as the node wrote them
	var report map[string]any
	if err := dec.Decode(&report); err != nil || len(report) == 0 {
		return nil, false
	}
	return report, true
}

// errNodeNeverSeen: the node was registered but has never connected.
var errNodeNeverSeen = errors.New("cc: the node has never connected")

// errNodeNotConnected: the node has no MQTT connection, so report_tools can't be answered.
var errNodeNotConnected = errors.New("cc: the node is not connected to MQTT")

// reportTools is the one report_tools round trip every caller shares (node tools view, mobile
// chat warmup, errand menus, signal reactions): publish with reply_request_id = the command's
// request id (no `trusted`, D4) and wait up to timeout for the node's POST to
// /mobile/node-tool-reports/{rid}. Callers decode the raw report their own way.
func (m *Module) reportTools(ctx context.Context, nodeID string, timeout time.Duration) (json.RawMessage, error) {
	if m.bus == nil || !m.bus.Available() {
		return nil, ErrNoBroker
	}
	// Registered but never connected: nothing will answer, so don't wait (A10 F19). Likewise
	// a node with no MQTT connection now, however recently it spoke HTTP.
	if row, err := m.nodeByID(ctx, nodeID); err == nil && !row.contacted {
		return nil, errNodeNeverSeen
	}
	if up, known := m.bus.NodeSession(nodeID); known && !up {
		return nil, errNodeNotConnected
	}
	rid := uuid4()
	m.bus.Expect(rid, nodeID)
	defer m.bus.Drop(rid)
	m.bus.CommandWithID(nodeID, "report_tools", map[string]any{"reply_request_id": rid}, rid)
	wctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	raw, err := m.bus.Await(wctx, rid)
	if err == nil {
		// Every report keeps the node's board tiles current (PACKAGE-TILES.md P4).
		m.recordTileReport(ctx, nodeID, raw)
	}
	return raw, err
}
