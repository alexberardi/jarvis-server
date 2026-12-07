-- "Keep the stream ready" (docs/decisions/2026-12-07-camera-stream-ready.md): while 1, jarvisd
-- keeps the camera's stream connected (not decoded) so a porch session or live view starts at
-- once. Off for every existing camera.
-- +goose Up
ALTER TABLE cc_porch_cameras ADD COLUMN ready INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE cc_porch_cameras DROP COLUMN ready;
