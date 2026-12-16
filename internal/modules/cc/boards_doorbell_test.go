package cc

import (
	"fmt"
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/notifications"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// A doorbell tile (BOARDS.md Q25) names one camera, is checked and written as JSON like a camera
// tile, and shows that camera's latest doorbell card with the visitor's name when one face was
// recognised there then; never a name when two were.
func TestBoardDoorbellTile(t *testing.T) {
	inbox := &fakeInbox{doorbells: map[string]*notifications.DoorbellItem{
		"d-cam": {ID: "card-1", Title: "Someone's at the door", Summary: "Nursery rang.", CreatedAt: "2026-12-16T17:05:00.000000", SnapshotID: "att-1"},
	}}
	e := newEnv(t, envOpts{configure: func(m *Module) { m.Inbox = inbox }})
	tok := e.auth.addUser(5, boardHH, authn.RoleMember)
	seedBoardCatalog(t, e)

	r := e.do("POST", boardsBase(boardHH)+"/check", map[string]any{"name": "Door", "tiles": []any{
		map[string]any{"doorbell": "Nursery", "size": "large"}}}, bearer(tok)).want(200).json()
	if r["ok"] != true {
		t.Fatalf("check: %v", r["errors"])
	}
	if got := asJSON(t, r["board"].(map[string]any)["tiles"]); got != `[{"ref":"d-cam","size":"large","type":"doorbell"}]` {
		t.Fatalf("tiles %s", got)
	}
	for _, c := range []struct {
		tile map[string]any
		want string
	}{
		{map[string]any{"doorbell": "Lamp"}, "Lamp"}, // not a camera
		{map[string]any{"doorbell": "Nursery", "size": "small"}, "doorbell tiles are wide or large"},
	} {
		r := e.do("POST", boardsBase(boardHH)+"/check", map[string]any{"name": "x", "tiles": []any{c.tile}}, bearer(tok)).want(200).json()
		if r["ok"] != false || !strings.Contains(fmt.Sprint(r["errors"]), c.want) {
			t.Errorf("%v: %v, want %q", c.tile, r["errors"], c.want)
		}
	}
	id := e.do("POST", boardsBase(boardHH), r["board"], bearer(tok)).want(201).json()["id"].(string)
	if got := asJSON(t, e.do("GET", boardsBase(boardHH)+"/"+id+"/document", nil, bearer(tok)).want(200).json()["tiles"]); got !=
		`[{"doorbell":"Nursery","size":"large"}]` {
		t.Fatalf("document %s", got)
	}

	// A guest recognised during the visit names the card's visitor.
	for _, q := range []string{
		`INSERT INTO cc_faces_people (id, household_id, name, created_by, created_at) VALUES
			('g-ana', 'hh-boards', 'Ana', 5, '2026-12-01T00:00:00.000Z'), ('g-bo', 'hh-boards', 'Bo', 5, '2026-12-01T00:00:00.000Z')`,
		`INSERT INTO cc_porch_events (id, household_id, device_id, kind, class, started_at, ended_at, created_at) VALUES
			(1, 'hh-boards', 'd-cam', 'person', 'person', '2026-12-16T17:03:00.000Z', '2026-12-16T17:06:00.000Z', '2026-12-16T17:06:00.000Z'),
			(2, 'hh-boards', 'd-cam', 'person', 'person', '2026-12-16T09:00:00.000Z', '2026-12-16T09:01:00.000Z', '2026-12-16T09:01:00.000Z')`,
		`INSERT INTO cc_face_sightings (household_id, event_id, kind, person_id, similarity, seen_at) VALUES
			('hh-boards', 1, 'guest', 'g-ana', 0.8, '2026-12-16T17:04:00.000Z'),
			('hh-boards', 2, 'guest', 'g-bo', 0.8, '2026-12-16T09:00:30.000Z')`,
	} {
		if _, err := e.d.Write.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	url := boardsBase(boardHH) + "/" + id + "/tile-data"
	got := asJSON(t, e.do("GET", url, nil, bearer(tok)).want(200).json()["tiles"])
	if got != `[{"data":{"event":{"created_at":"2026-12-16T17:05:00.000000","id":"card-1","name":"Ana","snapshot_id":"att-1","summary":"Nursery rang.","title":"Someone's at the door"},"shape":"doorbell"},"index":0,"ref":"d-cam","state":"ready"}]` {
		t.Fatalf("tile data %s", got)
	}
	if !strings.Contains(strings.Join(inbox.asks, " "), "doorbell hh-boards/5/d-cam") {
		t.Fatalf("asks %v", inbox.asks)
	}

	// Bo recognised then too: two people, so no name.
	if _, err := e.d.Write.Exec(`INSERT INTO cc_face_sightings (household_id, event_id, kind, person_id, similarity, seen_at)
		VALUES ('hh-boards', 1, 'guest', 'g-bo', 0.8, '2026-12-16T17:05:00.000Z')`); err != nil {
		t.Fatal(err)
	}
	if got := asJSON(t, e.do("GET", url, nil, bearer(tok)).want(200).json()["tiles"]); strings.Contains(got, `"name"`) {
		t.Fatalf("named one of two: %s", got)
	}

	// No card yet: a ready tile with no event.
	inbox.doorbells = nil
	if got := asJSON(t, e.do("GET", url, nil, bearer(tok)).want(200).json()["tiles"]); !strings.Contains(got, `"event":null`) || !strings.Contains(got, `"state":"ready"`) {
		t.Fatalf("no card: %s", got)
	}
}
