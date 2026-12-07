-- +goose Up
-- Facial recognition (docs/cc/faces.md). A household's switch, set only with the D4 warning
-- accepted (who, when, where the admin said the household is); People you may know can be off
-- while members and guests are still recognised; unreviewed strangers' faces are deleted after
-- unreviewed_days (door D9).
CREATE TABLE cc_faces_households (
    household_id     TEXT PRIMARY KEY,
    enabled          INTEGER NOT NULL DEFAULT 0,
    strangers        INTEGER NOT NULL DEFAULT 1,
    unreviewed_days  INTEGER NOT NULL DEFAULT 30,
    accepted_by      INTEGER,
    accepted_at      TEXT,
    accepted_region  TEXT NOT NULL DEFAULT '',
    updated_at       TEXT NOT NULL
);

-- Named guests (door D4/D5: admins manage them).
CREATE TABLE cc_faces_people (
    id           TEXT PRIMARY KEY,
    household_id TEXT NOT NULL,
    name         TEXT NOT NULL,
    created_by   INTEGER NOT NULL,
    created_at   TEXT NOT NULL
);
CREATE INDEX cc_faces_people_household ON cc_faces_people (household_id);

-- Every face the household knows or has seen: kind member (person_id: the user's id), guest
-- (a cc_faces_people id) or unknown (person_id: the stranger's group). embedding is 128
-- little-endian float32s from model; crop is a blob key (none for members: their enrolment
-- photos are discarded, door D4).
CREATE TABLE cc_face_embeddings (
    id           INTEGER PRIMARY KEY,
    household_id TEXT NOT NULL,
    kind         TEXT NOT NULL CHECK (kind IN ('member', 'guest', 'unknown')),
    person_id    TEXT NOT NULL,
    model        TEXT NOT NULL,
    embedding    BLOB NOT NULL,
    crop         TEXT NOT NULL DEFAULT '',
    created_at   TEXT NOT NULL
);
CREATE INDEX cc_face_embeddings_person ON cc_face_embeddings (household_id, kind, person_id);

-- A face seen on a porch visit, and who it was (kind unknown: a stranger's group).
CREATE TABLE cc_face_sightings (
    id           INTEGER PRIMARY KEY,
    household_id TEXT NOT NULL,
    event_id     INTEGER NOT NULL REFERENCES cc_porch_events(id) ON DELETE CASCADE,
    kind         TEXT NOT NULL,
    person_id    TEXT NOT NULL,
    similarity   REAL NOT NULL,
    crop         TEXT NOT NULL DEFAULT '',
    seen_at      TEXT NOT NULL
);
CREATE INDEX cc_face_sightings_person ON cc_face_sightings (household_id, kind, person_id, seen_at);
CREATE INDEX cc_face_sightings_event ON cc_face_sightings (event_id);

-- "Recognise faces" on each camera (off by default).
ALTER TABLE cc_porch_cameras ADD COLUMN faces INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE cc_porch_cameras DROP COLUMN faces;
DROP TABLE cc_face_sightings;
DROP TABLE cc_face_embeddings;
DROP TABLE cc_faces_people;
DROP TABLE cc_faces_households;
