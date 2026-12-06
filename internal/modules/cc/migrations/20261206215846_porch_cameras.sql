-- +goose Up
-- Which cameras porch-feed watches (docs/cc/porch-feed.md): off unless a row says enabled. The
-- areas drawn on each camera come with the area editor (porch-feed build step 3).
CREATE TABLE cc_porch_cameras (
    device_id    TEXT PRIMARY KEY REFERENCES cc_devices(id) ON DELETE CASCADE,
    household_id TEXT NOT NULL,
    enabled      INTEGER NOT NULL DEFAULT 0,
    updated_at   TEXT NOT NULL
);

-- +goose Down
DROP TABLE cc_porch_cameras;
