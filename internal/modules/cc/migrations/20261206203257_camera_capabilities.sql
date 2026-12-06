-- +goose Up
-- What each camera can do (docs/cc/camera-link.md step 4; porch-feed D3), as its package reports
-- it in device-scan results: the SDK's CameraCapabilities as a JSON object. Keyed by entity, not
-- by device row, because a scan arrives before the app imports what it found; every scan
-- that reports a camera refreshes its row.
CREATE TABLE cc_camera_capabilities (
    household_id TEXT NOT NULL,
    entity_id    TEXT NOT NULL,
    capabilities TEXT NOT NULL,
    updated_at   TEXT NOT NULL,
    PRIMARY KEY (household_id, entity_id)
);

-- +goose Down
DROP TABLE cc_camera_capabilities;
