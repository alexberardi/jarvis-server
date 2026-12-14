-- Package board tiles (docs/PACKAGE-TILES.md P4): each node's last report of the board tiles its
-- commands offer, so the board catalog, the check and the builder work while the node is
-- offline. One row per node, replaced on every report_tools answer; tiles is a JSON list of
-- {command_name, id, title, description, shape, sizes, scope, params, refresh_seconds}.
-- +goose Up
CREATE TABLE cc_node_board_tiles (
    node_id     TEXT PRIMARY KEY,
    tiles       TEXT NOT NULL DEFAULT '[]',
    reported_at TEXT NOT NULL
);

-- +goose Down
DROP TABLE cc_node_board_tiles;
