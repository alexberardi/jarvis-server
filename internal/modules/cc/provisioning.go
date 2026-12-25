package cc

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"time"

	"crypto/rand"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
	"github.com/alexberardi/jarvis-server/internal/platform/netaddr"
)

// provisioningTTL: a provisioning token lives 30 minutes (legacy provisioning.py: 10). A user
// who power-cycles a node mid-setup could outlast 10 minutes; the token is still single-use and
// bound to one household.
const provisioningTTL = 30 * time.Minute

func hashToken(raw string) string {
	s := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(s[:])
}

// tokenURLSafe is Python's secrets.token_urlsafe(n).
func tokenURLSafe(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// handleProvisioningToken is POST /provisioning/token (admin key or JWT). D4/D5: a JWT caller
// must be a member of the TARGET household, among all of their memberships.
func (m *Module) handleProvisioningToken(w http.ResponseWriter, r *http.Request) {
	auth, ok := m.authProvisioning(w, r)
	if !ok {
		return
	}
	b, _, ok := readBody(w, r, false)
	if !ok {
		return
	}
	hh, _ := b.str("household_id", true)
	room, hasRoom := b.str("room", false)
	name, hasName := b.str("name", false)
	nodeID, _ := b.str("node_id", false)
	if !b.done(w) {
		return
	}
	ctx := r.Context()
	if !auth.admin {
		if err := m.requireRole(ctx, auth.user.ID, hh, authn.RoleMember); err != nil {
			m.writeErr(w, err)
			return
		}
	}
	var createdBy *int64
	if !auth.admin {
		createdBy = &auth.user.ID
	}
	shared, err := m.mintsShared(ctx, auth, hh)
	if err != nil {
		m.writeErr(w, err)
		return
	}
	opt := func(s string, has bool) *string {
		if !has {
			return nil
		}
		return &s
	}
	raw, nodeID, expires, err := m.mintProvisioningToken(ctx, hh, opt(room, hasRoom), opt(name, hasName), nodeID, createdBy, shared)
	if err != nil {
		m.writeErr(w, err)
		return
	}
	out := map[string]any{
		"token": raw, "node_id": nodeID, "expires_at": pyNaive(expires), "expires_in": int(provisioningTTL.Seconds()),
	}
	m.addNodeURLs(r, out)
	httpx.WriteJSON(w, http.StatusCreated, out)
}

// addNodeURLs adds the URLs to hand a node, which may differ from the ones the caller used
// (nodeurl.go).
func (m *Module) addNodeURLs(r *http.Request, out map[string]any) {
	ccURL, cfgURL := netaddr.ServerURLs(r, m.deps.Config, m.nodeLANAddr)
	if ccURL != "" {
		out["node_command_center_url"] = ccURL
	}
	if cfgURL != "" {
		out["node_config_service_url"] = cfgURL
	}
}

// mintsShared reports whether a node set up with a token auth mints for hh serves every member's
// sign-in: only when an admin (or the admin key) sets it up (loop item #125, decision
// 2026-12-24-shared-sign-in). A node a member set up uses only that member's sign-ins.
func (m *Module) mintsShared(ctx context.Context, auth provAuth, hh string) (bool, error) {
	if auth.admin {
		return true, nil
	}
	role, member, err := m.Auth.HouseholdRole(ctx, auth.user.ID, hh)
	return member && roleRank(role) >= roleRank(authn.RoleAdmin), err
}

// backfillShared decides shared for nodes registered before it existed (and legacy imports),
// which are NULL (owner-only) until then: a computer is not shared; a node with no owner (the
// admin key, legacy) is; any other is when its owner is a household admin, the way its token
// would have been minted. An owner who left the household: not shared.
func (m *Module) backfillShared(ctx context.Context) error {
	if _, err := m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_nodes SET shared = CASE
			WHEN COALESCE(node_kind, '') = 'desktop' OR COALESCE(install_mode, '') = 'desktop-agent' THEN 0
			WHEN owner_user_id IS NULL THEN 1 END
		WHERE shared IS NULL`); err != nil {
		return err
	}
	type pending struct {
		id, hh string
		owner  int64
	}
	var todo []pending
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT node_id, COALESCE(household_id, ''), owner_user_id
		FROM cc_nodes WHERE shared IS NULL`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.id, &p.hh, &p.owner); err != nil {
			rows.Close()
			return err
		}
		todo = append(todo, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, p := range todo {
		role, member, err := m.Auth.HouseholdRole(ctx, p.owner, p.hh)
		if err != nil {
			return err
		}
		shared := member && roleRank(role) >= roleRank(authn.RoleAdmin)
		if _, err := m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_nodes SET shared = ? WHERE node_id = ? AND shared IS NULL`, shared, p.id); err != nil {
			return err
		}
	}
	return nil
}

// mintProvisioningToken stores a single-use provisioning token for one household and returns
// it with its node id and expiry. A non-empty nodeID refreshes that id's token (any unconsumed one is
// replaced) unless the node already registered; empty mints a new id. room and name are nil
// when unset. createdBy is the minting user, nil for the admin key. shared goes to the node it
// registers (mintsShared); only this and register write it.
func (m *Module) mintProvisioningToken(ctx context.Context, hh string, room, name *string, nodeID string, createdBy *int64, shared bool) (string, string, time.Time, error) {
	now := m.now()
	raw := "prov_" + tokenURLSafe(32)
	expires := now.Add(provisioningTTL)
	var by any
	if createdBy != nil {
		by = *createdBy
	}
	str := func(p *string) any {
		if p == nil {
			return nil
		}
		return *p
	}
	err := m.deps.DB.Tx(ctx, func(tx *sql.Tx) error {
		if nodeID != "" {
			// Refresh: reuse the id, unless the node already registered.
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM cc_nodes WHERE node_id = ?`, nodeID).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				return fail(http.StatusBadRequest, "Node already registered")
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM cc_provisioning_tokens WHERE node_id = ? AND consumed_at IS NULL`, nodeID); err != nil {
				return err
			}
		} else {
			nodeID = uuid4()
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO cc_provisioning_tokens
			(id, token_hash, node_id, household_id, room, name, created_by_user_id, expires_at, created_at, shared)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			uuid4(), hashToken(raw), nodeID, hh, str(room), str(name), by, dbTime(expires), dbTime(now), shared)
		return err
	})
	if err != nil {
		return "", "", time.Time{}, err
	}
	return raw, nodeID, expires, nil
}

// handleRegister is POST /nodes/register: the node redeems its provisioning token.
func (m *Module) handleRegister(w http.ResponseWriter, r *http.Request) {
	b, _, ok := readBody(w, r, false)
	if !ok {
		return
	}
	nodeID, _ := b.str("node_id", true)
	tok, _ := b.str("provisioning_token", true)
	room, _ := b.str("room", false)
	// jarvisd additions (decision 2026-10-15-reenroll-replaces-node); the legacy stack ignored
	// unknown keys, and so does this when they are malformed.
	devRaw, _ := b.str("device_id", false)
	kindRaw, _ := b.str("node_kind", false)
	if !b.done(w) {
		return
	}
	deviceID, kind := deviceIDValue(devRaw), nodeKindValue(kindRaw)
	ctx := r.Context()
	var tokenID, hh string
	var tokRoom, tokName sql.NullString
	var tokBy sql.NullInt64
	var shared bool
	err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT id, household_id, room, name, created_by_user_id, shared FROM cc_provisioning_tokens
		WHERE node_id = ? AND token_hash = ? AND consumed_at IS NULL AND expires_at > ?`,
		nodeID, hashToken(tok), dbTime(m.now())).Scan(&tokenID, &hh, &tokRoom, &tokName, &tokBy, &shared)
	if errors.Is(err, sql.ErrNoRows) {
		detail(w, http.StatusUnauthorized, "Invalid or expired provisioning token")
		return
	}
	if err != nil {
		m.internalError(w, err)
		return
	}
	if _, err := m.nodeByID(ctx, nodeID); err == nil {
		detail(w, http.StatusBadRequest, "Node already registered")
		return
	} else if !errors.Is(err, sql.ErrNoRows) {
		m.internalError(w, err)
		return
	}
	name := nodeID
	if tokName.Valid && tokName.String != "" {
		name = tokName.String
	}
	key, err := m.registerWithAuth(ctx, nodeID, hh, name)
	if err != nil {
		m.writeErr(w, err)
		return
	}
	// Room precedence: body > token > "default" (§3.1).
	if room == "" {
		room = "default"
		if tokRoom.Valid && tokRoom.String != "" {
			room = tokRoom.String
		}
	}
	err = m.deps.DB.Tx(ctx, func(tx *sql.Tx) error {
		// The token's minter paired it: the pairing approver, or the member who signed in.
		var owner *int64
		if tokBy.Valid {
			owner = &tokBy.Int64
		}
		if err := m.insertNode(ctx, tx, nodeID, room, "default", "brief", hh, owner, shared); err != nil {
			return err
		}
		if err := setNodeIdentity(ctx, tx, nodeID, deviceID, kind); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE cc_provisioning_tokens SET consumed_at = ? WHERE id = ?`, dbTime(m.now()), tokenID)
		return err
	})
	if err != nil {
		_ = m.Nodes.DeactivateNode(ctx, nodeID)
		m.internalError(w, err)
		return
	}
	m.deps.Log.Info("cc: node registered via provisioning", "node", nodeID, "room", room)
	// The same computer enrolled again by the same member: its previous node goes.
	if tokBy.Valid && deviceID != nil && kind != nil && *kind == "desktop" {
		m.retirePreviousNodes(ctx, nodeID, hh, tokBy.Int64, *deviceID)
	}
	httpx.WriteJSON(w, http.StatusCreated, createdNode(nodeID, room, "default", "brief", key))
}
