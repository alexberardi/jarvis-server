package cc

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/notifications"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// Help me fix it (docs/SIMPLE-SETUP.md N8): the last step of an offline device's check sends a
// report to whoever set up Jarvis, which is the node's household admins (user decision).

// reportEvery is how often one member may report one node, so admins can't be spammed.
const reportEvery = time.Hour

// handleProblemReport is POST /nodes/{node_id}/problem-report (user JWT), body
// {"light_on": bool|null}: any member of the node's household may; its admins are pushed.
func (m *Module) handleProblemReport(w http.ResponseWriter, r *http.Request, u authn.User) {
	b, _, ok := readBody(w, r, true)
	if !ok {
		return
	}
	lightOn, answered := b.boolean("light_on")
	if !b.done(w) {
		return
	}
	ctx := r.Context()
	n, err := m.requireNodeAccess(ctx, u, r.PathValue("node_id"), authn.RoleMember, "Not authorized")
	if err != nil {
		m.writeErr(w, err)
		return
	}
	hh := n.householdID.String
	var admins []int64
	if m.Notify != nil && m.HouseholdAdmins != nil {
		all, err := m.HouseholdAdmins(ctx)
		if err != nil {
			m.internalError(w, err)
			return
		}
		admins = all[hh]
	}
	if len(admins) == 0 {
		detail(w, http.StatusConflict, "Nobody in this home can be told: it has no admin")
		return
	}

	// shortcut: in memory, so a restart forgets who reported; persist it if that is ever abused.
	key := n.nodeID + "\x00" + strconv.FormatInt(u.ID, 10)
	now := m.now()
	m.reportMu.Lock()
	if last, seen := m.reportSent[key]; seen && now.Sub(last) < reportEvery {
		m.reportMu.Unlock()
		detail(w, http.StatusTooManyRequests, "You already sent a report about this device in the last hour")
		return
	}
	if m.reportSent == nil {
		m.reportSent = map[string]time.Time{}
	}
	m.reportSent[key] = now
	m.reportMu.Unlock()

	device := "the " + n.room + " speaker"
	if s, isName := nodeName(n.nodeID, m.nodeNames(ctx, n)[n.nodeID]).(string); isName {
		device = s
	}
	ids := append([]int64{u.ID}, admins...)
	names := map[int64]string{}
	if m.Names != nil {
		if got, err := m.Names.UserNames(ctx, ids); err == nil {
			names = got
		}
	}
	reporter := names[u.ID]
	if reporter == "" {
		reporter = "Someone"
	}
	body := "It isn't answering."
	if n.lastSeen.Valid {
		seen := parseTS(n.lastSeen.String).In(m.householdLocation(ctx, hh))
		layout := "3:04 pm"
		if seen.Format(time.DateOnly) != now.In(seen.Location()).Format(time.DateOnly) {
			layout = "Jan 2, 3:04 pm"
		}
		body = "It stopped answering at " + seen.Format(layout) + "."
	}
	if answered && lightOn {
		body += " Its light is on, and unplugging it for 10 seconds didn't help."
	} else if answered {
		body += " Its light is off."
	}

	sent := []string{}
	for _, id := range admins {
		if _, err := m.Notify.Notify(ctx, nil, sourceService, notifications.Notification{
			TargetType: "user", TargetID: strconv.FormatInt(id, 10),
			Title: fmt.Sprintf("%s says %s is offline", reporter, device), Body: body, Priority: "high",
			Data: map[string]any{"type": "device_problem", "node_id": n.nodeID},
		}); err != nil {
			m.deps.Log.Warn("cc: problem report: push failed", "user_id", id, "err", err)
			continue
		}
		name := names[id]
		if name == "" {
			name = "an admin"
		}
		sent = append(sent, name)
	}
	if len(sent) == 0 {
		m.reportMu.Lock()
		delete(m.reportSent, key) // nothing went out: let them try again
		m.reportMu.Unlock()
		detail(w, http.StatusBadGateway, "The report couldn't be sent. Try again in a minute.")
		return
	}
	m.deps.Log.Info("cc: problem report sent", "node", n.nodeID, "by", u.ID, "admins", len(sent))
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"sent_to": sent})
}
