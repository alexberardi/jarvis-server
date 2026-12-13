# Boards API: Favorites by alias, refs unchecked, per-board owner/admin checks

- **Date:** 2026-12-13 (design choice while building [BOARDS.md](../BOARDS.md) step 1)

The API lives under `/api/v0/mobile/household/{household_id}`, open to any member of that
household (tier `user`), like the check-in:

- `GET /boards` lists the caller's Favorites first, then every board they can see, plus
  `last_board_id`. A last pick that was deleted or made private falls back to `favorites`.
- `POST /boards` creates a custom board. `PUT /boards/{board_id}` replaces its name,
  visibility and tiles. `DELETE /boards/{board_id}` removes it. `PUT /board-selection` stores
  the last pick.
- **Favorites is addressed as `favorites`**, never by its row id. A `PUT` creates it on the first
  star, so a member who never starred has no row and nothing is written on a read. It takes only
  small device, routine and scene tiles; its name and visibility are fixed, and it can't be
  deleted.
- **Who:** a board's owner, or for a Household board also a household admin, may change or delete
  it. A private board is invisible to everyone else, admins included, so a write to it is a 404,
  not a 403.
- **Tiles** are validated by type and size (Q6, Q6b), with a heading's text and every other
  tile's `ref` required. Refs are **not** checked against devices, routines or rooms: a tile
  whose target is gone shows as "Removed" in the app, and nothing cascades.
- Limits: 100 tiles per board, 50 custom boards per member per household, names up to 60
  characters.
- There is no batch star call. Starring reads Favorites and writes it back, so two phones
  starring at the same moment can lose one star. Add an append call if that shows up.
