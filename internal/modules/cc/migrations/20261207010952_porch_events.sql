-- +goose Up
-- Porch-feed's event log (docs/cc/porch-feed.md step 4): one row per visit a camera's session
-- followed (a person, vehicle or animal in the household's areas). After the household's
-- retention window (D4) the sweep deletes the snapshot and detail and keeps the one-line row.
CREATE TABLE cc_porch_events (
    id           INTEGER PRIMARY KEY,
    household_id TEXT NOT NULL,
    device_id    TEXT NOT NULL REFERENCES cc_devices(id) ON DELETE CASCADE,
    kind         TEXT NOT NULL,             -- person | vehicle | animal
    class        TEXT NOT NULL,             -- the detector's class seen most (car, truck, dog, ...)
    areas        TEXT NOT NULL DEFAULT '[]', -- the area ids visited, in order (JSON)
    started_at   TEXT NOT NULL,
    ended_at     TEXT NOT NULL,
    still        INTEGER NOT NULL DEFAULT 0, -- still there, unmoved, when the session closed
    snapshot     TEXT NOT NULL DEFAULT '',  -- blob key of the visit's best frame; '' once swept
    detail       TEXT,                      -- JSON (box, frames seen, score); NULL once swept
    created_at   TEXT NOT NULL
);
CREATE INDEX cc_porch_events_household ON cc_porch_events (household_id, started_at);
CREATE INDEX cc_porch_events_device ON cc_porch_events (device_id, ended_at);

-- +goose Down
DROP TABLE cc_porch_events;
