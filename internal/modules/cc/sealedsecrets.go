package cc

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// Sealed secret writes and the secrets status (docs/SETUP-PARITY.md, Q1 b, Q2, build item 2).
// The web and the phone seal a package's values with HPKE to the node's pinned key
// (nodekey.go); jarvisd relays the ciphertext as a settings:sealed config push (nudge, the
// node's authenticated pull, deleted on ack) and never reads it. It sees which node, package and
// key names were written, by whom and when, and the size. The node reports which secrets are
// set and the non-sensitive values; jarvisd shows each person their own per-person keys.
// The crypto and the node's checks are internal/agent/nodesettings/sealed.go.

const (
	sealedConfigType = "settings:sealed"
	// sealedPushTTL matches the node's SealedMaxAge: older, it would refuse the write anyway.
	sealedPushTTL   = 24 * time.Hour
	sealedMaxBody   = 256 << 10
	sealedMaxKeys   = 64
	sealedMaxName   = 128
	statusMaxBody   = 1 << 20
	statusMaxStored = 512
)

type sealedEnvelope struct {
	Package   string   `json:"package"`
	RequestID string   `json:"request_id"`
	Keys      []string `json:"keys"`
	Enc       string   `json:"enc"`
	UserID    *int64   `json:"user_id"` // the sender, attached here
	// Admin, attached here: the sender is a household admin or owner, or a superuser. The node lets
	// only them change a household-wide key (nodesettings.ApplySealed); a member sets their own.
	Admin bool `json:"admin"`
}

// decodeJSON reads r's JSON body (at most limit bytes) into v, unknown keys refused.
func decodeJSON(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil || dec.Decode(&struct{}{}) != io.EOF {
		detail(w, http.StatusUnprocessableEntity, "Body must be one JSON object of the documented shape")
		return false
	}
	return true
}

func okName(s string) bool { return s != "" && len(s) <= sealedMaxName }

// handleCreateSealedWrite is POST /nodes/{node_id}/secrets/sealed: a household member (or a
// superuser, for a node without one) relays a sealed write to the node. 409 when the node has no
// pinned key to seal to.
func (m *Module) handleCreateSealedWrite(w http.ResponseWriter, r *http.Request, u authn.User) {
	var in struct {
		Package    string   `json:"package"`
		RequestID  string   `json:"request_id"`
		Keys       []string `json:"keys"`
		Enc        string   `json:"enc"`
		Ciphertext string   `json:"ciphertext"`
	}
	if !decodeJSON(w, r, sealedMaxBody, &in) {
		return
	}
	enc, encErr := base64.StdEncoding.DecodeString(in.Enc)
	_, ctErr := base64.StdEncoding.DecodeString(in.Ciphertext)
	keysOK := len(in.Keys) > 0 && len(in.Keys) <= sealedMaxKeys
	for _, k := range in.Keys {
		keysOK = keysOK && okName(k)
	}
	if !okName(in.Package) || !okName(in.RequestID) || !keysOK || encErr != nil || len(enc) != 32 ||
		ctErr != nil || in.Ciphertext == "" {
		detail(w, http.StatusUnprocessableEntity, "package, request_id, keys (1-64 names), enc (base64, 32 bytes) and ciphertext (base64) are required")
		return
	}
	ctx := r.Context()
	id := r.PathValue("node_id")
	n, err := m.requireNodeAccess(ctx, u, id, authn.RoleMember, "Not authorized")
	if err != nil {
		m.writeErr(w, err)
		return
	}
	if !n.publicKey.Valid {
		detail(w, http.StatusConflict, "This node has no key to seal to yet; update it and bring it online")
		return
	}
	uid := u.ID
	admin := u.IsSuperuser
	if !admin && n.householdID.Valid {
		switch err := m.requireRole(ctx, u.ID, n.householdID.String, authn.RoleAdmin); {
		case err == nil:
			admin = true
		case !errors.As(err, new(*statusErr)):
			m.internalError(w, err)
			return
		}
	}
	env, err := json.Marshal(sealedEnvelope{Package: in.Package, RequestID: in.RequestID,
		Keys: slices.Sorted(slices.Values(in.Keys)), Enc: in.Enc, UserID: &uid, Admin: admin})
	if err != nil {
		m.internalError(w, err)
		return
	}
	now := m.now()
	pushID := uuid4()
	if _, err := m.deps.DB.Write.ExecContext(ctx, `INSERT INTO cc_config_pushes (id, node_id, config_type, ciphertext, nonce, tag,
		status, created_at, expires_at, sealed) VALUES (?, ?, ?, ?, '', '', 'pending', ?, ?, ?)`,
		pushID, id, sealedConfigType, in.Ciphertext, dbTime(now), dbTime(now.Add(sealedPushTTL)), string(env)); err != nil {
		m.internalError(w, err)
		return
	}
	m.deps.Log.Info("cc: sealed secret write relayed", "node", id, "package", in.Package, "keys", in.Keys,
		"user_id", u.ID, "admin", admin, "bytes", len(in.Ciphertext))
	if err := m.bus.Publish(id, "config/push", map[string]any{"push_id": pushID, "config_type": sealedConfigType, "node_id": id}); err != nil {
		m.deps.Log.Warn("cc: config push not published; node must poll", "node", id, "err", err)
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"id": pushID, "node_id": id, "config_type": sealedConfigType, "status": "pending", "created_at": pyNaive(now),
	})
}

// secretStatus is one declared secret in a node's report (nodesettings.LocalSecret).
type secretStatus struct {
	Key          string                       `json:"key"`
	Scope        string                       `json:"scope"`
	Description  string                       `json:"description"`
	ValueType    string                       `json:"value_type"`
	Required     bool                         `json:"required"`
	IsSensitive  bool                         `json:"is_sensitive"`
	FriendlyName string                       `json:"friendly_name,omitempty"`
	EnumValues   []string                     `json:"enum_values,omitempty"`
	Presets      map[string]map[string]string `json:"presets,omitempty"`
	ShowWhen     map[string][]string          `json:"show_when,omitempty"`
	IsSet        bool                         `json:"is_set"`
	Value        *string                      `json:"value,omitempty"`
	UsersSet     []int64                      `json:"users_set,omitempty"`
}

type packageStatus struct {
	Name       string          `json:"name"`
	SetupGuide json.RawMessage `json:"setup_guide,omitempty"`
	Secrets    []secretStatus  `json:"secrets"`
	Personal   int             `json:"personal,omitempty"`
}

// handlePutSecretsStatus is PUT /nodes/{node_id}/secrets/status, the node's own report. A value
// of a sensitive or per-person key is dropped here too, should a node send one.
func (m *Module) handlePutSecretsStatus(w http.ResponseWriter, r *http.Request, nc *nodeCtx) {
	id := r.PathValue("node_id")
	if nc.ID != id {
		detail(w, http.StatusForbidden, "Cannot report another node's status")
		return
	}
	var in struct {
		Packages []packageStatus `json:"packages"`
	}
	if !decodeJSON(w, r, statusMaxBody, &in) {
		return
	}
	if in.Packages == nil || len(in.Packages) > statusMaxStored {
		detail(w, http.StatusUnprocessableEntity, "packages is required (at most 512)")
		return
	}
	for i := range in.Packages {
		for j := range in.Packages[i].Secrets {
			if s := &in.Packages[i].Secrets[j]; s.IsSensitive || s.Scope == "user" {
				s.Value = nil
			}
		}
	}
	b, err := json.Marshal(in.Packages)
	if err != nil {
		m.internalError(w, err)
		return
	}
	if _, err := m.deps.DB.Write.ExecContext(r.Context(), `INSERT INTO cc_node_secrets_status (node_id, packages, updated_at)
		VALUES (?, ?, ?) ON CONFLICT (node_id) DO UPDATE SET packages = excluded.packages, updated_at = excluded.updated_at`,
		id, string(b), dbTime(m.now())); err != nil {
		m.internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleGetSecretsStatus is GET /nodes/{node_id}/secrets/status for a household member: the
// node's last report, a per-person key set only when it is set for the caller. updated_at null
// and no packages: the node hasn't reported yet.
func (m *Module) handleGetSecretsStatus(w http.ResponseWriter, r *http.Request, u authn.User) {
	ctx := r.Context()
	id := r.PathValue("node_id")
	n, err := m.requireNodeAccess(ctx, u, id, authn.RoleMember, "Not authorized")
	if err != nil {
		m.writeErr(w, err)
		return
	}
	out := map[string]any{"node_id": id, "has_key": n.publicKey.Valid, "updated_at": nil, "packages": []packageStatus{}}
	var raw, at string
	err = m.deps.DB.Read.QueryRowContext(ctx, `SELECT packages, updated_at FROM cc_node_secrets_status WHERE node_id = ?`, id).Scan(&raw, &at)
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteJSON(w, http.StatusOK, out)
		return
	}
	if err != nil {
		m.internalError(w, err)
		return
	}
	var pkgs []packageStatus
	if err := json.Unmarshal([]byte(raw), &pkgs); err != nil {
		m.internalError(w, err)
		return
	}
	for i := range pkgs {
		for j := range pkgs[i].Secrets {
			if s := &pkgs[i].Secrets[j]; s.Scope == "user" {
				s.IsSet = slices.Contains(s.UsersSet, u.ID)
			}
			pkgs[i].Secrets[j].UsersSet = nil // who else has set theirs isn't the caller's to see
		}
	}
	out["packages"], out["updated_at"] = pkgs, pyNaive(parseTS(at))
	httpx.WriteJSON(w, http.StatusOK, out)
}
