-- +goose Up
-- A stranger's group an admin saved to another member ("This is [member]", decision
-- 2026-12-07-door-face-signal point 4): the member's faces and sightings keep the group they
-- came from, so the member can remove them without resetting their own enrolment. '' for faces
-- the member added themselves. Who saved them and when is on the faces (0 / NULL otherwise).
ALTER TABLE cc_face_embeddings ADD COLUMN added_group TEXT NOT NULL DEFAULT '';
ALTER TABLE cc_face_embeddings ADD COLUMN added_by INTEGER NOT NULL DEFAULT 0;
ALTER TABLE cc_face_embeddings ADD COLUMN added_at TEXT;
ALTER TABLE cc_face_sightings ADD COLUMN added_group TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE cc_face_sightings DROP COLUMN added_group;
ALTER TABLE cc_face_embeddings DROP COLUMN added_at;
ALTER TABLE cc_face_embeddings DROP COLUMN added_by;
ALTER TABLE cc_face_embeddings DROP COLUMN added_group;
