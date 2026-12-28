-- +goose Up
-- Clips of the areas marked "Record clips" (docs/cc/porch-feed.md D6): the blob key of a visit's
-- clip (MP4), '' without one or once the retention sweep deleted it.
ALTER TABLE cc_porch_events ADD COLUMN clip TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE cc_porch_events DROP COLUMN clip;
