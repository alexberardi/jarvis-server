//go:build contract

package contract

import (
	"net/http"
	"testing"
)

// Boards (docs/BOARDS.md) are the Home screen's tiles: each member's Favorites plus private or
// household boards, per household; jarvisd-only.
func TestCCBoards(t *testing.T) {
	if !Jarvisd() {
		t.Skip("contract: boards are jarvisd-only (no legacy equivalent); set " + EnvImpl + "=jarvisd")
	}
	tg := T(t)
	u := SharedUser(t)
	base := "/api/v0/mobile/household/" + u.HouseholdID
	tile := Obj{"type": String, "size": String, "ref": Optional(String), "text": Optional(String),
		"title": Optional(String)} // BOARDS.md Q22: a tile renamed on its board
	board := Obj{"id": String, "kind": String, "name": String, "visibility": String, "owner_user_id": Int,
		"can_edit": Bool, "tiles": ArrayOf(tile), "updated_at": String}

	tg.Get(t, CommandCenter, base+"/boards", u.H()).
		Expect(http.StatusOK, Obj{"boards": ArrayOf(board), "last_board_id": String})

	tiles := []any{
		map[string]any{"type": "heading", "size": "full", "text": "Kitchen"},
		map[string]any{"type": "camera", "size": "large", "ref": "cam-1", "title": "Front door"},
	}
	id := tg.Post(t, CommandCenter, base+"/boards", map[string]any{"name": "Contract board", "tiles": tiles}, u.H()).
		Expect(http.StatusCreated, board).Object()["id"].(string)
	t.Cleanup(func() { tg.do(CommandCenter, http.MethodDelete, base+"/boards/"+id, nil, u.H()) })

	tg.Do(t, CommandCenter, http.MethodPut, base+"/boards/"+id,
		map[string]any{"name": "Contract board", "visibility": "household", "tiles": tiles}, u.H()).
		Expect(http.StatusOK, board)
	tg.Do(t, CommandCenter, http.MethodPut, base+"/boards/"+id,
		map[string]any{"name": "Contract board", "tiles": []any{map[string]any{"type": "camera", "size": "small", "ref": "c"}}}, u.H()).
		ExpectStatus(http.StatusBadRequest)
	tg.Do(t, CommandCenter, http.MethodPut, base+"/board-selection", map[string]any{"board_id": id}, u.H()).
		Expect(http.StatusOK, Obj{"last_board_id": Eq(id)})
	tg.Do(t, CommandCenter, http.MethodPut, base+"/board-selection", map[string]any{"board_id": "favorites"}, u.H()).
		Expect(http.StatusOK, Obj{"last_board_id": Eq("favorites")})
	tg.Do(t, CommandCenter, http.MethodDelete, base+"/boards/favorites", nil, u.H()).ExpectStatus(http.StatusBadRequest)
	tg.Do(t, CommandCenter, http.MethodDelete, base+"/boards/"+id, nil, u.H()).ExpectStatus(http.StatusNoContent)
}
