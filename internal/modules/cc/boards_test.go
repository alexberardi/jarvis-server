package cc

import (
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

const boardHH = "hh-boards"

func boardsBase(hh string) string { return "/api/v0/mobile/household/" + hh + "/boards" }

func boardsByID(t *testing.T, r map[string]any) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, b := range r["boards"].([]any) {
		bm := b.(map[string]any)
		out[bm["id"].(string)] = bm
	}
	return out
}

func TestBoardsFavoritesAlwaysListedAndStarred(t *testing.T) {
	e := newEnv(t)
	tok := e.auth.addUser(5, boardHH, authn.RoleMember)
	r := e.do("GET", boardsBase(boardHH), nil, bearer(tok)).want(200).json()
	bs := r["boards"].([]any)
	if len(bs) != 1 || r["last_board_id"] != "favorites" {
		t.Fatalf("fresh member: %v", r)
	}
	fav := bs[0].(map[string]any)
	if fav["id"] != "favorites" || fav["kind"] != "favorites" || fav["name"] != "Favorites" ||
		fav["visibility"] != "private" || fav["can_edit"] != true || len(fav["tiles"].([]any)) != 0 {
		t.Fatalf("favorites: %v", fav)
	}
	// Starring is a PUT of Favorites' tiles; its name and visibility stay fixed.
	tiles := []any{
		map[string]any{"type": "device", "size": "small", "ref": "dev-1"},
		map[string]any{"type": "routine", "size": "small", "ref": "rt-1"},
	}
	e.do("PUT", boardsBase(boardHH)+"/favorites", map[string]any{"name": "Mine", "visibility": "household", "tiles": tiles}, bearer(tok)).want(200)
	fav = boardsByID(t, e.do("GET", boardsBase(boardHH), nil, bearer(tok)).want(200).json())["favorites"]
	if fav["name"] != "Favorites" || fav["visibility"] != "private" || len(fav["tiles"].([]any)) != 2 {
		t.Fatalf("after star: %v", fav)
	}
	// Favorites holds devices, routines and scenes only, as small tiles.
	e.do("PUT", boardsBase(boardHH)+"/favorites", map[string]any{"tiles": []any{map[string]any{"type": "camera", "size": "large", "ref": "cam"}}}, bearer(tok)).want(400)
	e.do("PUT", boardsBase(boardHH)+"/favorites", map[string]any{"tiles": []any{map[string]any{"type": "device", "size": "wide", "ref": "d"}}}, bearer(tok)).want(400)
	e.do("DELETE", boardsBase(boardHH)+"/favorites", nil, bearer(tok)).want(400)
}

func TestBoardsVisibilityAndWhoEdits(t *testing.T) {
	e := newEnv(t)
	owner := e.auth.addUser(5, boardHH, authn.RoleMember)
	other := e.auth.addUser(6, boardHH, authn.RoleMember)
	admin := e.auth.addUser(7, boardHH, authn.RoleAdmin)
	outsider := e.auth.addUser(8, "hh-other", authn.RoleOwner)

	tiles := []any{
		map[string]any{"type": "heading", "size": "full", "text": "Kitchen"},
		map[string]any{"type": "room", "size": "wide", "ref": "room-1"},
		map[string]any{"type": "camera", "size": "large", "ref": "cam-1"},
		map[string]any{"type": "now_playing", "size": "wide"},
	}
	b := e.do("POST", boardsBase(boardHH), map[string]any{"name": " Downstairs ", "tiles": tiles}, bearer(owner)).want(201).json()
	id := b["id"].(string)
	if b["name"] != "Downstairs" || b["visibility"] != "private" || b["kind"] != "custom" || b["can_edit"] != true || len(b["tiles"].([]any)) != 4 {
		t.Fatalf("created: %v", b)
	}
	// Private: nobody else sees it, an admin included, and it can't be changed by them (404, not 403).
	for _, tok := range []string{other, admin} {
		if _, ok := boardsByID(t, e.do("GET", boardsBase(boardHH), nil, bearer(tok)).want(200).json())[id]; ok {
			t.Fatal("private board listed for another member")
		}
		e.do("PUT", boardsBase(boardHH)+"/"+id, map[string]any{"name": "x", "tiles": []any{}}, bearer(tok)).want(404)
		e.do("DELETE", boardsBase(boardHH)+"/"+id, nil, bearer(tok)).want(404)
	}
	// Household: every member sees it; only the owner or an admin edits.
	e.do("PUT", boardsBase(boardHH)+"/"+id, map[string]any{"name": "Downstairs", "visibility": "household", "tiles": tiles}, bearer(owner)).want(200)
	seen := boardsByID(t, e.do("GET", boardsBase(boardHH), nil, bearer(other)).want(200).json())[id]
	if seen == nil || seen["can_edit"] != false || seen["owner_user_id"] != float64(5) {
		t.Fatalf("household board for a member: %v", seen)
	}
	e.do("PUT", boardsBase(boardHH)+"/"+id, map[string]any{"name": "Mine now", "visibility": "household", "tiles": []any{}}, bearer(other)).want(403)
	e.do("DELETE", boardsBase(boardHH)+"/"+id, nil, bearer(other)).want(403)
	if a := boardsByID(t, e.do("GET", boardsBase(boardHH), nil, bearer(admin)).want(200).json())[id]; a["can_edit"] != true {
		t.Fatalf("admin can_edit: %v", a)
	}
	e.do("PUT", boardsBase(boardHH)+"/"+id, map[string]any{"name": "Main floor", "visibility": "household", "tiles": tiles}, bearer(admin)).want(200)
	// Another household's member never reaches it.
	e.do("GET", boardsBase(boardHH), nil, bearer(outsider)).want(403)
	e.do("PUT", boardsBase(boardHH)+"/"+id, map[string]any{"name": "x", "tiles": []any{}}, bearer(outsider)).want(403)
	e.do("PUT", boardsBase("hh-other")+"/"+id, map[string]any{"name": "x", "tiles": []any{}}, bearer(outsider)).want(404)
	// The admin deletes it; it's gone for everyone.
	e.do("DELETE", boardsBase(boardHH)+"/"+id, nil, bearer(admin)).want(204)
	if _, ok := boardsByID(t, e.do("GET", boardsBase(boardHH), nil, bearer(owner)).want(200).json())[id]; ok {
		t.Fatal("deleted board still listed")
	}
}

func TestBoardsValidateTiles(t *testing.T) {
	e := newEnv(t)
	tok := e.auth.addUser(5, boardHH, authn.RoleMember)
	bad := []map[string]any{
		{"name": "", "tiles": []any{}},
		{"name": strings.Repeat("x", 61), "tiles": []any{}},
		{"name": "B", "visibility": "public", "tiles": []any{}},
		{"name": "B", "tiles": []any{map[string]any{"type": "sensor", "size": "small", "ref": "s"}}},
		{"name": "B", "tiles": []any{map[string]any{"type": "camera", "size": "small", "ref": "c"}}},
		{"name": "B", "tiles": []any{map[string]any{"type": "device", "size": "small"}}},
		{"name": "B", "tiles": []any{map[string]any{"type": "heading", "size": "full"}}},
	}
	for _, body := range bad {
		e.do("POST", boardsBase(boardHH), body, bearer(tok)).want(400)
	}
	many := make([]any, boardMaxTiles+1)
	for i := range many {
		many[i] = map[string]any{"type": "now_playing", "size": "wide"}
	}
	e.do("POST", boardsBase(boardHH), map[string]any{"name": "B", "tiles": many}, bearer(tok)).want(400)
}

func TestBoardsLastPicked(t *testing.T) {
	e := newEnv(t)
	tok := e.auth.addUser(5, boardHH, authn.RoleMember)
	other := e.auth.addUser(6, boardHH, authn.RoleMember)
	id := e.do("POST", boardsBase(boardHH), map[string]any{"name": "Security"}, bearer(tok)).want(201).json()["id"].(string)
	sel := "/api/v0/mobile/household/" + boardHH + "/board-selection"
	e.do("PUT", sel, map[string]any{"board_id": id}, bearer(tok)).want(200)
	if r := e.do("GET", boardsBase(boardHH), nil, bearer(tok)).want(200).json(); r["last_board_id"] != id {
		t.Fatalf("last picked: %v", r["last_board_id"])
	}
	// Another member can't pick a board they can't see; a deleted board falls back to Favorites.
	e.do("PUT", sel, map[string]any{"board_id": id}, bearer(other)).want(404)
	e.do("DELETE", boardsBase(boardHH)+"/"+id, nil, bearer(tok)).want(204)
	if r := e.do("GET", boardsBase(boardHH), nil, bearer(tok)).want(200).json(); r["last_board_id"] != "favorites" {
		t.Fatalf("after delete: %v", r["last_board_id"])
	}
	e.do("PUT", sel, map[string]any{"board_id": "favorites"}, bearer(tok)).want(200)
}
