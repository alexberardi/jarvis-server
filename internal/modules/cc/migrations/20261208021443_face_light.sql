-- +goose Up
-- Light-aware faces (decision 2026-12-07-light-aware-faces): every face is tagged with the light
-- it was seen in, day or night (the doorbell's infrared), and a person is only named at the door
-- from faces in the visit's light. Faces without a crop (members' faces, enrolment) are day;
-- guests' and strangers' faces with a crop stay NULL here and jarvisd tags them from the crop
-- when it starts (backfillFaceLight). Readers treat NULL as day until then.
ALTER TABLE cc_face_embeddings ADD COLUMN light TEXT;
UPDATE cc_face_embeddings SET light = 'day' WHERE crop = '';

-- An unsure visit's closest named guesses, for People you may know's "Who was this?":
-- comma-separated kind:person_id (member:5,guest:<id>), best first; '' for any other sighting.
ALTER TABLE cc_face_sightings ADD COLUMN candidates TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE cc_face_sightings DROP COLUMN candidates;
ALTER TABLE cc_face_embeddings DROP COLUMN light;
