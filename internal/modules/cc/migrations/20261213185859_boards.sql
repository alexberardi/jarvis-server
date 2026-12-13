-- Boards (docs/BOARDS.md): a member's Favorites board and custom boards, each an ordered list of
-- sized tiles (no x/y). A household board is read by every member; only its owner or a household
-- admin writes it (Q15). One Favorites board per member per household. The last board picked is
-- per member per household (Q8c).
-- +goose Up
CREATE TABLE cc_boards (
    id            TEXT    PRIMARY KEY,
    household_id  TEXT    NOT NULL,
    owner_user_id INTEGER NOT NULL,
    kind          TEXT    NOT NULL CHECK (kind IN ('favorites', 'custom')),
    name          TEXT    NOT NULL,
    visibility    TEXT    NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'household')),
    tiles         TEXT    NOT NULL DEFAULT '[]',
    created_at    TEXT    NOT NULL,
    updated_at    TEXT    NOT NULL
);
CREATE INDEX cc_boards_household ON cc_boards (household_id, owner_user_id);
CREATE UNIQUE INDEX cc_boards_one_favorites ON cc_boards (household_id, owner_user_id) WHERE kind = 'favorites';

CREATE TABLE cc_board_selection (
    household_id TEXT    NOT NULL,
    user_id      INTEGER NOT NULL,
    board_id     TEXT    NOT NULL,
    PRIMARY KEY (household_id, user_id)
);

-- +goose Down
DROP TABLE cc_board_selection;
DROP TABLE cc_boards;
