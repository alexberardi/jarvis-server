# Street speed watch

Status: question round done 2026-11-30 (D1–D12); next: build plan, after the doorbell arrives. Sibling of [door-screener.md](door-screener.md); it reuses
that camera and its stream. Decisions are recorded here as they are made.

## Goal

Detect cars driving far too fast on the street in front of the house.

## Setup (from the user)

- The front-door camera faces the street almost exactly perpendicular, about 40 ft away.
- Camera: the door screener's Reolink Video Doorbell PoE (D1 there): 2560×1920 at 20 fps,
  180° diagonal lens; the sub-stream is lower resolution (exact size to check on the device).

## Feasibility notes (not yet tested)

- **Perpendicular is the right angle for a camera** (the car crosses the frame) and the
  wrong one for radar (a Doppler radar measures ~0 at 90°; it would need its own unit aimed along
  the street).
- **Method:** track each vehicle across the frame and convert pixels to feet with a one-time
  calibration (two marks on the far curb a known distance apart, e.g. driveway edges, or a
  car of known length). Speed = distance / time between frames.
- **Numbers:** at 40 mph a car covers ~59 ft/s, about 3 ft per frame at 20 fps. A 15 ft car
  at 40 ft fills roughly 20° of view, so it is many pixels wide even on the sub-stream.
  A 60–100 ft stretch of visible street gives 20–35 frames per pass, enough for an estimate.
- **Error sources:** the 180° lens bends straight lines (needs dewarping or a curve-fitted
  calibration), cars in the near vs far lane are at different distances (a ±10–15 % error if
  not handled), frame timing jitter, and night: headlights, motion blur and IR.
- **Expected accuracy (guess, to measure):** within a few mph by day once calibrated; worse
  at night. Good enough for "who's doing 45 in a 25"; not evidence-grade.
- **Compute:** continuous decode plus vehicle detection and tracking of the sub-stream on the
  server, all day. The camera's own vehicle event could gate it, but it may arrive after a
  fast car has already passed.
- **Not evidence:** a homemade camera speed is not a calibrated, certified device. Its value is
  in patterns (counts, typical speeds, times of day), not in individual tickets.

## Decisions

- **D1 (2026-11-30): the goal is a case for traffic calming, with live alerts built in (Q1: b + c).**
  The main output is a report for the town / a council meeting: speeding counts per day,
  typical and high speeds, peak hours. The same data drives an awareness page. Live alerts
  ("a car just went past at ~48") are built in too. Eventually **clips** of the worst passes are
  kept to show at the meeting alongside the numbers. Consequences: video is recorded for this
  feature (unlike the door's first pass, door D26), which needs a short pre-roll buffer because
  a car crosses the view in 1–2 s; the stream can be stored as it arrives (H.264 segments, no
  re-encode). Clips show passing cars and people, so plates, faces and retention are real
  questions (Q4, Q5). Numbers stay estimates, not certified measurements, and the report says so.
- **D2 (2026-11-30): the doorbell camera only; no new hardware (Q2).** The Arlo over the garage
  is not used: no official local stream (encrypted, cloud-routed; only beta community
  workarounds), and battery Arlos sleep between motion events, which rules out continuous
  tracking. The design must cope with the doorbell's 180° fisheye (curved calibration,
  dewarped clips). A dedicated camera stays possible later but is not planned.
- **D3 (2026-11-30): "far too fast" = the posted limit plus a margin (Q3 option a).** Both are
  household settings; margin default +10 mph; the limit has no default (setup asks for it,
  nothing is flagged until it is set). Over the threshold → a live alert and a saved clip.
  Every car's estimate is still recorded for the report (share over the limit, 85th percentile).
- **D4 (2026-11-30): designed as a general household feature, behind beta.** The user may be
  its only real user, but nothing is specific to one street: setup (camera, calibration,
  limit, direction names) is per household and goes through settings. Like the door (door D30) it
  is off by default and labelled Beta.
- **D5 (2026-11-30): no licence-plate reading (Q4 option a).** Not needed, unreliable from a
  side-on view, and regulated in some places. Clips show whatever the camera sees. Blurring plates and
  faces when a clip is exported is a possible later nice-to-have, not planned.
- **D6 (2026-11-30): cars under the threshold are kept as numbers only (Q4b option a).** Time,
  estimated speed, direction, lane; no image. Over-threshold cars get a clip (D3). For accuracy
  checks, a time-limited debug mode may save snapshots (Q8).
- **D7 (2026-11-30): clips have their own retention setting (Q5 option b).** The user doesn't
  know yet how long data collection will take. Assumed, not asked: default 90 days, and
  "never delete" is allowed. Numbers (D6) are kept indefinitely (assumed, not objected to).
- **D8 (2026-11-30): every household member can see the speed page, report and clips (Q5b
  option a).** Settings (limit, margin, calibration, retention) are admin-only, as with the door.
- **D9 (2026-11-30): live alerts are opt-in per member (Q5c option b).** A toggle in each
  member's own settings; the admin who turns the feature on starts opted in, everyone else
  starts off.
- **D10 (2026-11-30): night is measured but kept separate (Q6 option b).** Night readings are
  labelled; the report shows day and night apart; night numbers count only once they have
  passed their own accuracy check (Q8). Night clips are expected to show headlights more than
  cars.
- **D11 (2026-11-30): calibrate by marking a snapshot; drive-by is the fallback (Q7: a, then b).**
  Drive-by passes are annoying and need someone at a computer and in the car at once. If it is
  built, it belongs in the mobile app (a "calibration drive" that logs GPS speed and time during the
  pass). Design consequence for snapshot marks: one distance only gives the scale at one spot,
  so the admin also clicks a few points along a curb (straight in reality) so the lens curve
  can be fitted, and enters the street width (from a satellite map) so near and far lanes get
  their own scale. Open: whether a lens profile for the doorbell model can be shipped as a
  preset, which would reduce this to two clicks and a distance.
- **D12 (2026-11-30): accuracy is checked by verification drives, and the report runs unverified
  until then (Q8: a with c).** A few passes at known GPS speeds via the mobile app's calibration drive,
  by day and at night; the page and report then show the measured error ("checked 2026-12-xx:
  within ±N mph day / ±M mph night"). Before that, the report runs and says the speeds are
  unverified estimates, with the clips as supporting evidence. Night numbers count in the
  report only after a night verification (D10).

## Question queue

Asked one at a time, in this order.

- ~~Q1 — What the result is for~~ → D1
- ~~Q2 — Camera~~ → D2. Was: the doorbell alone, or a dedicated street camera later.
- ~~Q3 — What triggers an alert and a clip~~ → D3. Was: what "far too fast" means: the posted limit plus a margin, a fixed threshold, a setting.
- ~~Q4 — Licence plates~~ → D5
- ~~Q4b — What is kept~~ → D6. Was: for cars under the threshold (numbers only, or a snapshot).
- ~~Q5 — How long clips are kept~~ → D7
- ~~Q5b — Who can see~~ → D8. Was: the speed page, alerts and clips (members, admins).
- ~~Q5c — Who gets live alerts~~ → D9. Was: opt-in per member, or everyone.
- ~~Q6 — Night~~ → D10. Was: in scope for v1 or daytime only.
- ~~Q7 — Calibration~~ → D11. Was: how the household marks the reference distance.
- ~~Q8 — Accuracy check~~ → D12. Was: how we verify (drive past at a known speed, GPS logger, a radar gun).
