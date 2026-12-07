-- +goose Up
-- Which cameras porch-feed watches (docs/cc/porch-feed.md): off unless a row says enabled; and
-- the areas drawn on each (a JSON array of porch.Area, replaced whole by the area editor).
CREATE TABLE cc_porch_cameras (
    device_id    TEXT PRIMARY KEY REFERENCES cc_devices(id) ON DELETE CASCADE,
    household_id TEXT NOT NULL,
    enabled      INTEGER NOT NULL DEFAULT 0,
    areas        TEXT NOT NULL DEFAULT '[]',
    updated_at   TEXT NOT NULL
);

-- +goose Down
DROP TABLE cc_porch_cameras;
