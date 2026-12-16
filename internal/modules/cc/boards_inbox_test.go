package cc

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/notifications"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// fakeInbox answers UnreadInbox per viewer and keeps what it was asked.
type fakeInbox struct {
	mu        sync.Mutex
	asks      []string
	err       error
	doorbells map[string]*notifications.DoorbellItem // by camera device id
}

func (f *fakeInbox) LatestDoorbell(_ context.Context, hh string, uid int64, dev string) (*notifications.DoorbellItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asks = append(f.asks, fmt.Sprintf("doorbell %s/%d/%s", hh, uid, dev))
	return f.doorbells[dev], f.err
}

func (f *fakeInbox) UnreadInbox(_ context.Context, hh string, uid int64, high bool, limit int) ([]notifications.UnreadItem, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asks = append(f.asks, fmt.Sprintf("%s/%d/%v/%d", hh, uid, high, limit))
	if f.err != nil {
		return nil, 0, f.err
	}
	return []notifications.UnreadItem{{ID: fmt.Sprintf("i-%d", uid), Title: fmt.Sprintf("for %d", uid), CreatedAt: "2026-12-16T10:00:00.000Z", High: high}}, 4, nil
}

// An inbox tile (BOARDS.md Q23, Q24) is stored, checked and written as JSON like the other core
// tiles, and its data is each viewer's own unread inbox, read per request.
func TestBoardInboxTile(t *testing.T) {
	inbox := &fakeInbox{}
	e := newEnv(t, envOpts{configure: func(m *Module) { m.Inbox = inbox }})
	owner := e.auth.addUser(5, boardHH, authn.RoleMember)
	other := e.auth.addUser(6, boardHH, authn.RoleMember)
	seedBoardCatalog(t, e)

	// The JSON form: {"inbox": true}, optionally high priority only, wide or large, renamable.
	doc := map[string]any{"name": "Desk", "visibility": "household", "tiles": []any{
		map[string]any{"inbox": true},
		map[string]any{"inbox": true, "priority": "high", "size": "large", "title": "Alerts"},
	}}
	r := e.do("POST", boardsBase(boardHH)+"/check", doc, bearer(owner)).want(200).json()
	if r["ok"] != true {
		t.Fatalf("check: %v", r["errors"])
	}
	if got := asJSON(t, r["board"].(map[string]any)["tiles"]); got !=
		`[{"size":"wide","type":"inbox"},{"priority":"high","size":"large","title":"Alerts","type":"inbox"}]` {
		t.Fatalf("tiles %s", got)
	}
	id := e.do("POST", boardsBase(boardHH), r["board"], bearer(owner)).want(201).json()["id"].(string)
	if got := asJSON(t, e.do("GET", boardsBase(boardHH)+"/"+id+"/document", nil, bearer(owner)).want(200).json()["tiles"]); got !=
		`[{"inbox":true},{"inbox":true,"priority":"high","size":"large","title":"Alerts"}]` {
		t.Fatalf("document %s", got)
	}
	for _, c := range []struct {
		tile map[string]any
		want string
	}{
		{map[string]any{"inbox": "yes"}, `{"inbox": true}`},
		{map[string]any{"inbox": true, "priority": "low"}, `"priority" is "high"`},
		{map[string]any{"inbox": true, "size": "small"}, "inbox tiles are wide or large"},
		{map[string]any{"inbox": true, "removed": true}, `unknown key "removed"`},
	} {
		r := e.do("POST", boardsBase(boardHH)+"/check", map[string]any{"name": "x", "tiles": []any{c.tile}}, bearer(owner)).want(200).json()
		if r["ok"] != false || !strings.Contains(fmt.Sprint(r["errors"]), c.want) {
			t.Errorf("%v: %v, want %q", c.tile, r["errors"], c.want)
		}
	}
	// A stored tile is checked too.
	e.do("POST", boardsBase(boardHH), map[string]any{"name": "Bad", "tiles": []any{
		map[string]any{"type": "inbox", "size": "wide", "priority": "urgent"}}}, bearer(owner)).want(400)

	// Each viewer gets their own items: the owner and another member of a Household board.
	url := boardsBase(boardHH) + "/" + id + "/tile-data"
	for _, c := range []struct {
		tok  string
		uid  int
		want string
	}{{owner, 5, "for 5"}, {other, 6, "for 6"}} {
		tiles := e.do("GET", url, nil, bearer(c.tok)).want(200).json()["tiles"].([]any)
		if len(tiles) != 2 {
			t.Fatalf("tiles %v", tiles)
		}
		got := asJSON(t, tiles[0])
		if !strings.Contains(got, `"state":"ready"`) || !strings.Contains(got, `"shape":"inbox"`) || !strings.Contains(got, c.want) || !strings.Contains(got, `"total":4`) {
			t.Fatalf("viewer %d: %s", c.uid, got)
		}
	}
	if got := strings.Join(inbox.asks, " "); got != "hh-boards/5/false/3 hh-boards/5/true/6 hh-boards/6/false/3 hh-boards/6/true/6" {
		t.Fatalf("asks %s", got)
	}

	// A failed read is the tile's error, not the board's.
	inbox.err = fmt.Errorf("disk gone")
	tiles := e.do("GET", url, nil, bearer(owner)).want(200).json()["tiles"].([]any)
	if got := asJSON(t, tiles[0]); !strings.Contains(got, `"state":"error"`) || !strings.Contains(got, "couldn't be read") || strings.Contains(got, "disk gone") {
		t.Fatalf("error entry %s", got)
	}
}
