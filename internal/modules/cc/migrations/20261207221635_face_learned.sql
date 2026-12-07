-- +goose Up
-- Faces learned at the door (decision 2026-12-07-learn-faces-at-door): a member matched well
-- clear of the cutoff adds that visit's embedding to their faces, marked learned = 1, at most 12
-- per member and model (the oldest learned one is replaced). Enrolled, claimed and admin-added
-- faces (added_group, 20261207151830) are learned = 0 and never replaced or forgotten by it.
ALTER TABLE cc_face_embeddings ADD COLUMN learned INTEGER NOT NULL DEFAULT 0;

-- Each member's own switch for learning, per household; no row means on (the default).
CREATE TABLE cc_faces_members (
    household_id TEXT NOT NULL,
    user_id      INTEGER NOT NULL,
    learn        INTEGER NOT NULL DEFAULT 1,
    updated_at   TEXT NOT NULL,
    PRIMARY KEY (household_id, user_id)
);

-- +goose Down
DROP TABLE cc_faces_members;
ALTER TABLE cc_face_embeddings DROP COLUMN learned;
