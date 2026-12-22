# Spec: faces

Module of [porch-map.md](porch-map.md) (approved 2026-11-30). Status: **approved by the user 2026-12-06** (D1–D4 decided the same day; the web app added). Depends on [porch-feed](porch-feed.md). The rules for who is known and what happens
to strangers' faces were decided with the door screener ([door-screener.md](door-screener.md)
D4–D9) and are not reopened here.

## Objective

Recognise faces at the household's cameras: household members and named guests by name, everyone
else as "a stranger", and list strangers for the household to name or forget ("People you may
know"). The door screener greets and routes by it, arrivals turns a member's face into presence,
porch-ask answers "who's been by today?".

**Where it lives, in the mobile app and the web app alike (the user, 2026-12-06):**
- **Household settings → Facial Recognition:** the household switch, People you may know, the
  guest list, members' enrolment, and how long unreviewed faces are kept.
- **Each camera's details:** "Recognise faces" for that camera, next to porch-feed's areas.

**Done means:** with the user's doorbell, a household member walking up is named within a few
seconds; an enrolled guest is named as a guest; a stranger appears once in People you may know
(grouped across the day's visits), and saving them as a guest makes their next visit named.
A returning guest whose new faces didn't match is saved to the guest who already exists, not as
a second one: `POST /faces/strangers/{group}/guest` takes `{"name"}` for a new guest or
`{"guest_id"}` for an existing guest of the household (404 otherwise), exactly one of the two.

## Assumptions (correct any of these)

1. **Recognition runs on porch-feed's person tracks**, on the camera's full-resolution frames
   around each person, only on cameras with "Recognise faces" on, only while the household
   switch is on. No other module looks at faces.
2. **Models: YuNet (face detection, MIT) and SFace (128-d face embeddings, Apache-2.0)** from the
   OpenCV Zoo, run through the embedded onnxruntime. InsightFace's popular models are excluded:
   their weights are non-commercial only. Embeddings are tagged with the model id (door D4), so a
   later model change re-enrols from kept face crops or asks again.
3. **Embeddings and face crops only, never video.** Enrolment photos are discarded once embedded
   (door D4, like voiceprints).
4. **Known = members + guests (door D4); only admins manage guests (D5);** members see the list.
   A member manages their own enrolment.
5. **Strangers follow D7–D9:** every unknown face is listed, grouped by similarity; ignore deletes
   it; unreviewed faces are deleted after the household setting (default 30 days).
6. **Off by default** for the household and for each camera.

## Tech stack

- Go in jarvisd (`internal/modules/cc/faces/`): face detect, quality gate, embed, match, group.
- YuNet + SFace ONNX on `internal/voice/ort`; models fetched and pinned like the voice models.
- SQLite: `cc_faces_people` (guests), `cc_face_embeddings` (member/guest/unknown, model id),
  `cc_face_sightings` (porch event ↔ face, crop in the blob store).
- Mobile and web: Facial Recognition in household settings; "Recognise faces" in camera details.

## Commands

```
mise exec go@1.27 -- go test ./internal/modules/cc/faces/...
scripts/check --all
scripts/sandbox up --name faces --llm scripted --ui
cd ../jarvis-node-mobile && npm test -- --ci && npx tsc --noEmit
```

## Project structure

```
internal/modules/cc/faces/          detect, quality gate, embed, match, group (no HTTP)
internal/modules/cc/faces_*.go      wiring to porch-feed, routes, settings, retention sweep, signals
internal/modules/cc/migrations/     the three tables above (UTC-timestamped names)
fixtures/faces/                     test faces from a public, permissively licensed set (never household photos)
jarvis-node-mobile/src/screens/Household/   Facial Recognition, People you may know, guests
jarvis-node-mobile/src/screens/Devices/     "Recognise faces" in camera details
web/admin/src/                     the same two places in the web app
```

## Code style

As porch-feed. Matching is a pure function over embeddings, so it is tested without models:

```go
// match is the best known person for e above threshold, or ok=false (a stranger).
func match(e Embedding, known []Enrolled, threshold float32) (Enrolled, float32, bool)
```

## Testing strategy

- Unit: match/threshold, grouping (same face across visits; a wrong merge can be split), quality
  gate (too small, too blurred, profile; enrolment photos may turn further than faces matched at
  the door, `MaxEnrolTurn` vs `MaxTurn`), retention sweep, delete-on-ignore and delete-on-guest-removal.
- Models: golden embeddings on fixture faces (same person close, different people far), skipped
  without the models.
- Access: guest routes admin-only (D5) and cross-household refused, in the tier tests (held PR).
- Real: the user (a member) and one consenting guest at the doorbell, by day and by night.

## Boundaries

- **Always:** household switch and camera switch both on before any face is detected; embeddings
  tagged with model id; deletes are hard deletes (embeddings and crops).
- **Ask first:** any change to D4–D9; keeping face crops of members beyond enrolment; any use of a
  face to unlock or grant anything physical beyond the `doorbell.face` signal routines may act on ([2026-12-07 decision](../decisions/2026-12-07-door-face-signal.md)); a guest is never granted it by default (door D5).
- **Never:** send faces off the server; recognise people at cameras or in photos other than the
  household's cameras; name a stranger from outside data.

## Success criteria

1. A member enrolled from a few phone photos is named at the doorbell in ≥ 9 of 10 daytime
   walk-ups, within 3 s of the face being visible; no false name in 50 stranger walk-ups (from
   recorded clips with consent, or public test faces).
2. A stranger appears once in People you may know per day, however many trips; saving them as a
   guest names their next visit.
3. Ignore deletes the group's embeddings and crops at once (checked in the database and blob store).
4. Turning the household switch off stops recognition at once and the cameras' switches no longer apply.
5. Recognition can't be turned on without the D4 warning being accepted; the acceptance is stored;
   People you may know can be off while members and guests are still recognised.

## Decisions

From door-screener (not reopened): D4 (who is known), D5 (admins manage guests), D7 (every
stranger listed; who may view it widened by D3 below), D8 (ignore deletes; grouping), D9 (30-day default for unreviewed faces).

- **D1 (2026-12-06, the user): members enrol with a few photos in the app (Q1 option a).** Three
  guided shots (front, slightly left, slightly right) from Facial Recognition in household settings,
  each member for themselves; photos are embedded and discarded (door D4). The app already ships
  `expo-camera`/`expo-image-picker` (used by ImportKeyScreen), so no native change. Claiming
  yourself in People you may know ("that's me") is also offered, as a second way in.
- **D2 (2026-12-06, the user): only household admins turn Facial Recognition on or off (Q2 option
  a),** for the household and for each camera. The server enforces it (admin tier), as for guests
  (door D5). Each member controls their own enrolment (add, retake, delete) whatever the switch.
- **D3 (2026-12-06, the user): every member sees People you may know, read-only (Q3 option b).**
  Members see the faces and their visit times; only admins save (name as a guest) or ignore
  (delete), as guests are admin-managed (door D5). A member may still claim a face as themselves
  ("that's me", D1). This widens door D7's "listed for admins" to viewing by every member.
- **D4 (2026-12-06, the user): ship recognition and People you may know together, off by default,
  behind a warning (Q4 option a).** Turning Facial Recognition on (admin, D2) first shows a warning
  the admin must accept: Jarvis will store face data of visitors who haven't agreed to it; some
  places (e.g. Illinois' BIPA, the EU/UK) restrict or require consent for this; the household is
  responsible for checking its local law; members and guests can be recognised without the
  strangers list. The acceptance is recorded (who, when, the household's state/country as the
  admin gives it). The admin can turn People you may know off while keeping member/guest
  recognition. This replaces the "legal check before shipping" blocker (door D7, Not yet known)
  with the household's informed choice; it is not legal advice.

- **"This is [member]" (2026-12-07, the user; [decision](../decisions/2026-12-07-door-face-signal.md) point 4).**
  In People you may know a household admin may save a stranger's group to **any member** of the
  household; each member may still save one only as themselves (D1). Guests stay admin-only
  (door D5). A wrong save makes that face the member from then on, so the member is told (an
  inbox item and a push to them, sent straight, not through the attention budget) and can remove
  it: their faces and sightings keep the group they came from (`added_group`, with `added_by`
  and `added_at` on the faces), `GET /faces` lists them as `added_faces`, and
  `DELETE /faces/me/added/{group}` (member tier, the caller's own faces only) hard-deletes them
  without touching the rest of their enrolment. Faces a member claimed themselves aren't listed
  there. API: `POST /faces/strangers/{group}/claim` takes an optional `{"user_id": N}`; another
  member than the caller needs a household admin (403), and the target must be a member of that
  household (404).

- **Learning members' faces at the door (2026-12-07, the user; [decision](../decisions/2026-12-07-learn-faces-at-door.md)).**
  A member matched at a porch camera with similarity ≥ 0.55 (`learnFaceFrom`; 0.45 until 2026-12-10) adds that visit's
  best-matching face to their faces as an embedding only (`learned = 1` on
  `cc_face_embeddings`, cc migration 20261207221635; no crop), at most 12 per member and model,
  the oldest learned one replaced. Guests and strangers are never learned; nothing is learned
  with the household's switch off. Each member's switch, per household, lives in
  `cc_faces_members` (no row: on). `GET /faces` gives the caller's `learned_faces` (apart from
  `my_faces`) and `learn`; `PUT /faces/me` `{"learn": bool}` sets the switch and keeps learned
  faces; `DELETE /faces/me/learned` (member tier, the caller's own) deletes only learned faces.

- **Light-aware matching (2026-12-07, the user; [decision](../decisions/2026-12-07-light-aware-faces.md)).**
  Every face carries its light, `day` or `night` (infrared: a grey crop, `faces.Light`), in
  `cc_face_embeddings.light` (cc migration 20261208021443; NULL until jarvisd tags it at start,
  read as day). A member or guest is named only with a face in the visit's light, no other
  member or guest within 0.08 (`faceMargin`; a runner-up counts even under the cutoff), and a
  match of 0.50 or more in any light (`nameFloor`;
  [decision](../decisions/2026-12-10-one-naming-floor.md)). Otherwise the visit is unsure: a greeting without a name, no `doorbell.face`, no learning, and the face joins People you may
  know with its guesses (`cc_face_sightings.candidates`, `kind:id` best first); `GET
  /faces/strangers` gives each entry `guesses` (`[{kind, id, name}]`, empty unless unsure), shown
  as "Who was this?". Resolving it keeps the face's light. Each match logs `porch: face match`
  with the verdict, light, winner and runner-up. At the door an unsure match is not final
  (2026-12-22): the track keeps being matched, and the nameless greeting waits until it has
  `faceSamples` (3) faces or 2 s (`unsureWait`) have passed since its first, whichever comes
  first. Named by then, or at any point later in the session, it takes the named path
  (`doorbell.face`, the greeting by name); one already greeted without a name is not greeted again.

## Open questions (asked one at a time, with a recommendation)

- ~~Q1 — How members enrol~~ → D1.
- ~~Q2 — Who can turn the household switch on~~ → D2.
- ~~Q3 — What the app shows a member about strangers~~ → D3.
- ~~Q4 — Biometric law~~ → D4.

None open. Q1–Q4 were asked one at a time on 2026-12-06.
## Build plan (after approval, after porch-feed step 4)

| Step | What | Verify |
| --- | --- | --- |
| 1 | Models + detect/embed/quality gate on porch-feed's tracks | fixture goldens |
| 2 | Members and guests: enrolment, matching, sightings on porch events, signals for door/arrivals | unit + sandbox |
| 3 | People you may know: unknown faces, grouping, save/ignore, retention sweep | unit + sandbox |
| 4 | Routes + tiers (held for review) | tier tests |
| 5 | Mobile and web: Facial Recognition section, People you may know, guests, member enrolment, camera switch | jest, Vitest, emulator and web screenshots |
| 6 | The user's doorbell by day and night | success criteria 1–4 |
