-- "Watch continuously" for a porch camera (docs/cc/porch-watch.md, Q1: per camera, off by
-- default). A new column rather than the unused `ready` (20261207182529): a dev install may
-- still have ready = 1 from the withdrawn "Keep the stream ready", which would turn the watch on
-- by itself.
-- +goose Up
ALTER TABLE cc_porch_cameras ADD COLUMN watch INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE cc_porch_cameras DROP COLUMN watch;
