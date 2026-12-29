package cc

import (
	"context"
	"net/http"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// The setup checklist (Get more out of Jarvis, docs/SETUP-PARITY.md build item 5) is kept here so
// the web and the phone show the same steps and states. Words and buttons stay in each client.
const (
	stepDone    = "done"
	stepTodo    = "todo"
	stepLocked  = "locked"  // not open yet (voice, until something can hear the room)
	stepWaiting = "waiting" // a computer is registered but not online yet
)

func (m *Module) registerSetupChecklistRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v0/mobile/household/{household_id}/setup-checklist", m.user(m.handleSetupChecklist))
}

// GET …/setup-checklist: {"items": [{"id", "state", "count"?, "name"?}], "done", "total"} for the
// caller in this household. family carries the member count; a waiting computer its name.
func (m *Module) handleSetupChecklist(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, ok := m.threadCaller(w, r, u)
	if !ok {
		return
	}
	ctx := r.Context()
	var members int
	var phone, inbox bool
	now := dbTime(m.now())
	// Members and phones are auth's and notifications' tables, in the same database (as auth_users in userContacts).
	err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM auth_household_memberships m WHERE m.household_id = ?
			AND NOT (m.role = 'guest' AND (m.expires_at IS NULL OR m.expires_at <= ?))),
		EXISTS (SELECT 1 FROM notifications_device_tokens WHERE household_id = ? AND user_id = ? AND is_active = 1),
		EXISTS (SELECT 1 FROM cc_account_signins WHERE household_id = ? AND user_id = ? AND provider IN ('google', 'microsoft'))
		OR EXISTS (SELECT 1 FROM cc_addon_checks c JOIN cc_nodes n USING (node_id)
			WHERE n.household_id = ? AND c.user_id = ? AND c.package IN ('email', 'get_calendar_events'))`,
		hh, now, hh, u.ID, hh, u.ID, hh, u.ID).Scan(&members, &phone, &inbox)
	if err != nil {
		m.internalError(w, err)
		return
	}
	speaker, computer, waitingOn, hears, err := m.checklistNodes(ctx, hh)
	if err != nil {
		m.internalError(w, err)
		return
	}
	state := func(done bool) string {
		if done {
			return stepDone
		}
		return stepTodo
	}
	comp := map[string]any{"id": "computer", "state": state(computer)}
	if !computer && waitingOn != "" {
		comp["state"], comp["name"] = stepWaiting, waitingOn
	}
	voice := stepLocked
	if hears {
		voice = stepTodo
	}
	items := []map[string]any{
		{"id": "phone", "state": state(phone)},
		{"id": "family", "state": state(members > 1), "count": members},
		{"id": "inbox", "state": state(inbox)},
		{"id": "speaker", "state": state(speaker)},
		comp,
		{"id": "voice", "state": voice},
	}
	done := 0
	for _, it := range items {
		if it["state"] == stepDone {
			done++
		}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items, "done": done, "total": len(items)})
}

// checklistNodes reads the household's active nodes: a speaker (any non-desktop node), a computer
// that is online, else the name of one registered but offline, and whether anything can hear.
func (m *Module) checklistNodes(ctx context.Context, hh string) (speaker, computer bool, waitingOn string, hears bool, err error) {
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT `+nodeCols+` FROM cc_nodes WHERE household_id = ? AND is_active ORDER BY node_id`, hh)
	if err != nil {
		return
	}
	var offline *nodeRow
	for rows.Next() {
		n, e := scanNode(rows)
		if e != nil {
			rows.Close()
			return false, false, "", false, e
		}
		hears = true
		switch {
		case !n.desktop():
			speaker = true
		case m.nodeReachable(n):
			computer = true
		case offline == nil:
			offline = n
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil || computer || offline == nil {
		return
	}
	if waitingOn = m.nodeNames(ctx, offline)[offline.nodeID]; waitingOn == "" {
		waitingOn = offline.nodeID
	}
	return
}
