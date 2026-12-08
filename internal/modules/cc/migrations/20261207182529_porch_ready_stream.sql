-- "Keep the stream ready" (docs/decisions/2026-12-07-camera-stream-ready.md). Unused: the setting
-- was withdrawn the same day (docs/decisions/2026-12-07-doorbell-talk-rule.md), but a dev install
-- had already applied this, and jarvisd refuses a database with a migration it doesn't know.
-- +goose Up
ALTER TABLE cc_porch_cameras ADD COLUMN ready INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE cc_porch_cameras DROP COLUMN ready;
