-- +goose Up
-- The stranger's face a sighting added (docs/cc/faces.md step 3): splitting a wrong merge moves
-- the face and its sightings to a new group. 0 for a member's or guest's sighting.
ALTER TABLE cc_face_sightings ADD COLUMN embedding_id INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE cc_face_sightings DROP COLUMN embedding_id;
