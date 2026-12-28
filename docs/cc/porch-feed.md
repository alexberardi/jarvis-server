# Spec: porch-feed

Module of [porch-map.md](porch-map.md) (approved 2026-11-30). Status: **D1–D4 decided by the user 2026-12-06; awaiting approval of the spec as a whole.** Depends on [camera-link](camera-link.md); [faces](faces.md) and every feature after
it read what this module writes.

## Objective

Watch a camera's video while something is happening out front, find and follow the people and
vehicles in it, and write a short-lived **porch event log**: what was there, which of the
household's areas it was in, from when to when, and its best snapshot. Features (faces, the door
screener, "who's been by today?", packages, loitering) read the log; none of them decodes video.

**Who it is for:** a household admin turns it on per camera and draws the camera's **areas**
(porch, path, driveway, curb, street, bin) on a still in the camera's device details in the app.
Members see the results through features, not through this module.

**Done means:** with the user's Reolink doorbell, someone walking up the path to the porch becomes
one log entry (person, path → porch, times, a sharp snapshot) within a few seconds of arriving;
a car passing on the street becomes a vehicle entry in the street area; nothing is decoded while
nothing happens; a camera with the feature off is never decoded.

## Assumptions (correct any of these)

1. **jarvisd does the watching.** It already opens a camera's RTSP stream for live view (the URL
   comes from the camera's package through its node, camera-link D10). Detection needs the
   server's CPU/GPU, not a Pi's.
2. **Watching starts on the camera's own events** (camera-link: motion, person, vehicle, ring) and
   stops after a quiet period. The camera's events are the trigger; our detector decides what is
   really there (porch-map assumption 1: the camera's AI is a hint, not the only source).
3. **Areas are polygons on the camera's picture**, stored per camera, each with a type. Detection
   results are reported per area; things outside every area (the neighbour's lawn) are ignored.
4. **Video only, no audio** (porch-map assumption 6).
5. **The log is short-lived** and follows the door's retention window (D4).
6. **Models are permissively licensed and run locally** through the onnxruntime jarvisd already
   embeds (`internal/voice/ort`): YOLOX (Apache-2.0, COCO: person, bicycle, car, motorcycle, bus,
   truck, and dog/cat as animals). No cloud vision.
7. **The app's camera details page** (mobile `DeviceEditScreen`, with live view in
   `CameraViewScreen`) gets a "Porch feed" section; the web member app follows later.

## Tech stack

- Go in jarvisd (`internal/modules/cc/porch/`): stream session, frame sampling, tracker, areas, log.
- Video decoding: a pinned LGPL ffmpeg build jarvisd downloads and supervises like its other
  engines (D1), decoding the RTSP stream to frames at a few per second.
- Detection: YOLOX-tiny/S ONNX on `internal/voice/ort` (CPU; ~30–40 ms a frame by the vendor's
  figures, to be measured on the server).
- Tracking: a small IoU/ByteTrack-style tracker in Go (no dependency).
- Storage: SQLite tables in the cc module; snapshots in the blob store (as inbox attachments are).
- Mobile: the Porch feed section and an area editor (draw on a snapshot) in the camera's details.

## Commands

```
CGO_ENABLED=0 mise exec go@1.27 -- go build ./cmd/jarvisd
mise exec go@1.27 -- go test ./internal/modules/cc/porch/...
scripts/check --all
scripts/sandbox up --name porch --llm scripted --ui        # with a fake camera (cameratest) or the real doorbell
cd ../jarvis-node-mobile && npm test -- --ci && npx tsc --noEmit
```

## Project structure

```
internal/modules/cc/porch/          session (decode + sample), detector (ort), tracker, areas, log
internal/modules/cc/porch_*.go      wiring: camera signals → sessions, settings, routes, retention sweep
internal/modules/cc/migrations/     cc_porch_cameras (on/off + areas as JSON), cc_porch_events (UTC-timestamped names)
fixtures/porch/                     short recorded clips with expected tracks (from the user's doorbell, no faces of non-members)
jarvis-node-mobile/src/screens/Devices/   Porch feed section + area editor
```

## Code style

Existing cc conventions: `module.Deps`, `DB.Write`/`DB.Read`, `slog`, contexts with shutdown. Sessions
are owned by one goroutine; everything else talks to them through channels.

```go
// An area the household drew on a camera's picture: a polygon in 0..1 coordinates.
type Area struct {
	ID     string
	Kind   string      // porch, path, driveway, curb, street, bin
	Points [][2]float64
}
```

## Testing strategy

- Unit: tracker on synthetic boxes (enter, cross areas, leave, occlusion); area hit tests; gating
  (start on event, stop after the quiet period, never start when off).
- Detector: golden test on fixture frames (boxes within tolerance), skipped without the model like
  the voice model tests.
- Integration: `cameratest` serves a recorded clip over RTSP → a log entry with the expected areas
  and times. Deterministic: frames are driven by the clip, not by the wall clock.
- Real: the user's doorbell, a walk up the path and a car passing (the porch-map acceptance below).
- Clips (D6): `porch.Clip` over cameratest's access units (pre-roll from the keyframe before it,
  the cap, a parseable MP4 whose first sample is a keyframe); a session over cameratest's RTSP
  stream with a faked detector (a person in a Record clips area: a clip on the visit's event and a
  card with the still and the clip; the same area unmarked: neither); the sweep deletes the clip.

## Boundaries

- **Always:** decode only while gated on (an event, then the quiet period); one session per camera
  shared by every consumer; log entries and snapshots deleted by the retention sweep.
- **Ask first:** a GPL ffmpeg build or a second decoder; continuous watching without
  events (D2); any model whose license isn't Apache/MIT/BSD.
- **Never:** record or keep video, except clips of the areas a household admin marks "Record
  clips" (D6), kept only for the household's camera window; capture audio; send frames off the
  server; name or profile a neighbour (porch-map assumption 7).

## Success criteria

1. Walk-up on the user's doorbell: one person entry, areas path → porch in order, first seen within
   3 s of the camera's event, a snapshot with the person in frame.
2. A car on the street: one vehicle entry in the street area; a parked car in the driveway is one
   entry, not one per event.
3. With nothing happening for an hour, no decoder runs (checked by process/CPU, not by log line).
4. A camera with porch feed off is never decoded, whatever its events.
5. CPU per active camera at ≤ 5 frames/s stays under one core on the server (measured).
6. After the retention window the next sweep deletes entries' snapshots and details, keeping the one-line rows (D4).

## Decisions

- **D1 (2026-12-06, the user): jarvisd decodes with a pinned ffmpeg build it downloads and
  supervises (Q1 option a).** Like llama-server and whisper-server: pinned per OS/arch, checksum
  verified, a separate process (so jarvisd stays `CGO_ENABLED=0`), stopped with jarvisd. An
  **LGPL** build (decode only; no GPL encoders needed). Downloaded only when a household first
  turns porch feed on for a camera, not with every install. Every camera brand and codec
  (H.264/H.265) goes through it; frames come out at a few per second.
- **D2 (2026-12-06, the user): watching starts only on the camera's events (Q2 option a).**
  `camera.motion`, `person`, `vehicle`, `animal`, `package` or `ring` from a camera with porch feed
  on opens its session; it closes after 20 s with neither a new event nor a tracked object. No
  continuous watching: what the camera misses, Jarvis misses. A camera with no events (no package
  watch_events) gets no porch feed until continuous watching is decided separately.
- **D3 (2026-12-06, the user): packages come from the camera's own detection, checked by the
  vision model (Q3 option a).** Whether a camera can see packages is its `IJarvisCamera`
  capability (`CameraCapabilities.events` contains `package`), reported by its package; jarvisd
  never names a brand. A `camera.package` event becomes a package entry in the log once the vision
  model confirms a package in the porch snapshot; later checks (still there, picked up) compare
  porch snapshots the same way. A camera without the capability gets no package entries, and the
  app says so. Needs camera-link step 4's capability storage. A package detector of our own is not
  planned.
- **D4 (2026-12-06, the user): the log follows the door's window (Q4 option a).** One household
  setting for everything the cameras keep: door D9's (default 30 days). After it, the sweep deletes
  an entry's snapshot and detail and keeps a one-line row (time, class, areas), as door D27 keeps
  the visit row; counts over a month still work.
- **D5 (2026-12-06, the user): the setup wizard asks about cameras; ffmpeg is installed there
  (amends D1's "downloaded when porch feed is first turned on").** An optional, skippable
  **Cameras** step: "Would you like Jarvis to monitor your cameras?" Yes installs **ffmpeg only**,
  shown in the wizard's download checklist like the model jobs. Under it, as **separate**
  follow-up questions, each its own yes/no matching one download: **"People and vehicle
  detection"** (the detector, YOLOX: one model for both), and only after that yes, **"Facial
  recognition"** (the face models; it works on the detector's people). Facial recognition's yes
  shows the faces D4 warning first. With detection off, porch feed logs only the camera's own
  events and snapshots, no tracking. Installs that never ran
  the wizard (every existing one) get the same choices on the Models page, and a camera's porch-feed
  switch offers the install when ffmpeg is missing (D1's on-demand path, kept as the fallback).
  The download URL follows a base-URL setting like `llm.engine_base_url`, so the flow is tested
  against a local server before any release is published.

- **D6 (2026-12-28, the user): clips of the areas marked "Record clips" (loop item 233; amends
  the Never line).** To catch whoever keeps putting bags in the curb bin. Each area has a
  "Record clips" switch (`porch.Area.Record`, off by default; Detection zones page). While a
  session runs on a camera with such an area, it buffers the camera's own H.264 in memory
  (`porch.Clip`: stream copy into MP4, no re-encode, no second decoder). When a confirmed person
  stands in a marked area, the clip starts 5 s before (from the keyframe before that, so up to a
  GOP more) and runs until no person has been in a marked area for 5 s, capped at 60 s; these
  three are defaults the user has not confirmed (constants in `porch_clips.go`). The clip is
  saved in the household's Recordings folder (D7) next to the visit's event (`cc_porch_events.clip`), deleted with its
  snapshot by the retention sweep (D4: no setting of its own), and pushed to the household as an
  inbox card "Someone at the <area>" with the still and the clip, which the card plays; the
  card's copy of the clip expires with the same window. Only what the session already watches is
  filmed: a clip needs a camera event (D2) and the detector (D5), and has no sound
  (assumption 4). One clip per visit; a second entry by the same person on the same visit keeps
  the first.

- **D7 (2026-12-28, the user): the Recordings folder (loop item 234; amends D6's blob store).**
  Clips are saved as plain MP4 files in a household-wide Recordings folder on the server,
  `<folder>/<household>/<date-time>-<event id>.mp4` (a temp file renamed into place), default
  `recordings` in jarvisd's data folder. It is the household setting `cameras.recordings_dir`,
  set only by a superuser (a path on the server: it is not in the mobile household allowlist),
  with a folder picker on Your home that browses the server's folders (superuser-only
  `GET /api/v0/server-folders`: folders only, never files; unreadable folders are not listed)
  and shows free space. A write is refused unless the path is absolute, is a folder, and jarvisd
  can create a file in it. `cc_porch_events.clip` holds the clip's absolute path (an older blob
  key still works), so moving the folder moves no clips: the sweep deletes each one where it
  was saved. When the folder can't be written at clip time, the clip goes to the blob store and
  the card keeps its copy. Clips only: nothing records continuously, and no such option is
  planned.

## Open questions (asked one at a time, with a recommendation)

- ~~Q1 — How video is decoded~~ → D1.
- ~~Q2 — When watching runs~~ → D2.
- ~~Q3 — Packages~~ → D3.
- ~~Q4 — Log retention~~ → D4.

## Build plan (after approval)

| Step | What | Verify |
| --- | --- | --- |
| 1 | ffmpeg engine (D1) + session: open a camera's stream, sample frames, gate on/off | cameratest clip, gating tests |
| 2 | Detector on ort + tracker → tracks | fixture goldens, tracker tests |
| 3 | Areas: storage, routes (held for review: new routes), hit tests | unit + tier tests |
| 4 | Event log + snapshots + retention sweep; in-process subscription for faces | integration on cameratest |
| 5 | Mobile: Porch feed section (on/off, areas list) + area editor on a snapshot | jest, emulator screenshots |
| 6 | The user's doorbell: walk-up and street acceptance | success criteria 1–5 |
