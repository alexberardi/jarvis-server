-- +goose Up
-- Package tile data (docs/PACKAGE-TILES.md P5): the last answer for each tile, its params and,
-- for a personal tile, its member, so a restart never blanks a board.
CREATE TABLE cc_tile_data (
    household_id TEXT NOT NULL,
    cache_key    TEXT NOT NULL,
    data         TEXT,
    code         TEXT,
    error        TEXT,
    node_id      TEXT,
    fetched_at   TEXT NOT NULL,
    PRIMARY KEY (household_id, cache_key)
);

-- +goose Down
DROP TABLE cc_tile_data;
