package cc

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// N8: a member's "Send a report to whoever set up Jarvis" tells that household's admins only,
// once an hour per node and reporter; another household's member can't.
func TestProblemReportTellsHouseholdAdmins(t *testing.T) {
	notify := &fakeNotifier{}
	e := newEnv(t, envOpts{configure: func(m *Module) {
		m.Notify = notify
		m.Names = fakeNames{1: "Riley", 7: "Sam", 8: "Alex"}
		m.HouseholdAdmins = func(context.Context) (map[string][]int64, error) {
			return map[string][]int64{"hh1": {7, 8}, "hh2": {9}}, nil
		}
	}})
	member := e.auth.addUser(1, "hh1", authn.RoleMember)
	stranger := e.auth.addUser(2, "hh2", authn.RoleOwner)
	e.do("POST", "/api/v0/admin/nodes", map[string]any{"node_id": "pi", "household_id": "hh1", "room": "Kitchen"}, adminH()).want(200)
	e.advance(2 * time.Hour)
	path := "/api/v0/nodes/pi/problem-report"

	e.do("POST", path, map[string]any{"light_on": true}, bearer(stranger)).want(403)
	e.do("POST", path, nil, nil).want(401)
	e.do("POST", "/api/v0/nodes/nosuch/problem-report", nil, bearer(member)).want(404)
	e.do("POST", path, map[string]any{"light_on": "maybe"}, bearer(member)).want(400)

	got := e.do("POST", path, map[string]any{"light_on": true}, bearer(member)).want(200).json()
	if names, _ := got["sent_to"].([]any); len(names) != 2 || names[0] != "Sam" || names[1] != "Alex" {
		t.Fatalf("response %v", got)
	}
	notify.mu.Lock()
	pushes := notify.pushes
	notify.mu.Unlock()
	if len(pushes) != 2 {
		t.Fatalf("pushes %+v", pushes)
	}
	for i, p := range pushes {
		if p.TargetType != "user" || p.TargetID != []string{"7", "8"}[i] || p.Title != "Riley says the Kitchen speaker is offline" ||
			!strings.Contains(p.Body, "It stopped answering at 12:00 pm.") || !strings.Contains(p.Body, "Its light is on") ||
			p.Data["type"] != "device_problem" || p.Data["node_id"] != "pi" {
			t.Fatalf("push %+v", p)
		}
	}

	// A second report within the hour is refused, not sent; an hour later it goes again.
	e.do("POST", path, map[string]any{"light_on": false}, bearer(member)).want(429)
	e.advance(time.Hour)
	e.do("POST", path, map[string]any{"light_on": false}, bearer(member)).want(200)
	notify.mu.Lock()
	defer notify.mu.Unlock()
	if len(notify.pushes) != 4 || !strings.Contains(notify.pushes[3].Body, "Its light is off") {
		t.Fatalf("after the hour: %+v", notify.pushes)
	}
}
