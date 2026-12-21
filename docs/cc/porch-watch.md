# Spec: continuous porch watch with a talk handover

Status: **approved by the user 2026-12-07; built (see Implementation).** Supersedes porch-feed D2 ("watching starts only on
the camera's events") for cameras that turn it on. Builds on
[porch-feed](porch-feed.md), [faces](faces.md) and the doorbell talk rule
(the doorbell talk rule (PR #788, docs/decisions/2026-12-07-doorbell-talk-rule.md)).

## Objective

Greet a recognised person about 2–3 s after they come into the doorbell's view; today it is
~9 s (walk-up 2026-12-07 17:32). Two waits cause most of it and only continuous watching
removes them:

| Wait | Today | Why |
| --- | --- | --- |
| Coming into view → the doorbell's person event | ~2 s+ | The camera's own detection; jarvisd starts only on it (D2). |
| New connection → first decodable frame | ~1–2 s | A new RTSP session waits for the next keyframe. |

## Design

1. **Watch.** With the camera's new setting "Watch continuously" on, jarvisd keeps one
   connection to the camera's **sub stream** (the D340W: 640×480, 10 fps), *video only* (no
   backchannel), and runs the person/vehicle detector on it at **4 fps** (2 until 2026-12-08: two sightings took up to a second). Nothing is recorded;
   frames pass through memory. Areas apply as today (they are 0..1 coordinates, so the same
   polygons fit both streams).
2. **Hand over** when the watch confirms a **person** in an area:
   1. close the sub-stream connection (the talk rule: the talking connection must be the only one);
   2. open the **main stream with the speaker** (a fresh, lone connection: the case that played at
      13:08 and 16:25) and run today's porch session on it: native-resolution faces, tracking,
      the visit log, the greeting (written ahead, as now);
   3. the session starts its decoder from the first keyframe of the main stream.
3. **Back to watching** when the session ends (porch quiet, as today): close the main stream,
   reopen the sub stream.
4. **Only a ring still counts** (D3, 2026-12-07, the user): while the watch runs, the camera's
   motion, vehicle and person events open nothing (the watch looks for people itself; passing cars
   set the doorbell's vehicle events off every few minutes in the 10-minute check). A ring hands
   over like a confirmed person. If the watch connection is down, events work as today.
5. **One connection at a time** to the camera from jarvisd, always. Live view by a member while
   watching: the watch steps aside the same way (the viewer's stream is the only connection).

## Costs (to be measured before any walk-up)

- **Network:** the sub stream all day (expected well under 1 Mbit/s; measured and reported).
- **CPU:** the detector on 640×480 at 4 fps all day (estimate: a fraction of a core; measured).
- **Camera:** one stream slot all day.

## Success criteria

1. Walk-up (the user, day and night): words within **3 s** of first coming into view, measured
   from the log (first detection on the sub stream → `porch: greeting audio` start + lead-in).
2. The greeting is heard on every walk-up of the test (the talk rule holds through the handover).
3. A car passing on the street (outside areas) causes no handover.
4. Idle cost: CPU and bandwidth reported from a 10-minute quiet period, and within the limits
   above or flagged.
5. With the setting off, behaviour is exactly today's.

## Test plan (before asking for a walk-up)

- Unit/integration on `cameratest` (it serves a speaker stream): watch → confirmed person →
  sub connection closed **before** the main one opens (never two at once) → greeting heard on the
  main connection → back to watching.
- On the real doorbell, no walk-up: the watch running 10 minutes (CPU, bandwidth, reconnects),
  and passing cars causing no handover.
- Then one walk-up with a written prediction; a second only if the first misses.

## Boundaries

- **Always:** at most one jarvisd connection to the camera; nothing recorded; setting off by
  default.
- **Ask first:** watching any camera without the setting; the main stream all day.
- **Never:** keep frames; send video off the server.

## Decisions

- **Q1 (2026-12-07, the user): per camera, off by default.** The user turns it on for the doorbell.
- **D3 (2026-12-07, the user): while watching, only a ring or the watch's own confirmed person
  hands over;** the camera's other events are ignored.
- **Q2 (2026-12-07, the user): a confirmed person in an area hands over** (option a): passers-by on
  the sidewalk or street never open a full session.

## Implementation (2026-12-07)

- **Setting:** `watch` in the camera's porch config (`GET/PUT …/cameras/{device_id}/porch`), off
  by default; omitted in a PUT it stays as it was (like `faces`). A new column
  (migration `20261208004857_porch_watch`), not the withdrawn `ready`: a dev install may still have
  `ready = 1`, which would have turned the watch on by itself. The watch runs only with porch feed
  on, for a package camera whose node gives `sub_url` (SDK 0.23, jarvis-command-sdk 86178f2e), with
  ffmpeg and the detector installed; otherwise it logs why and events work as before. A node that
  answers without `sub_url` (still starting, or its package not yet updated) is asked again every
  10 minutes (`porchWatchNoSubRetry`), so the watch starts without toggling the setting.
- **One connection:** `camGate` (porch_watch.go) is each camera's slot. Every stream jarvisd opens
  (`startLive`: a porch session, live view) first closes the watch's sub connection and waits for
  it to close; the watch reopens only when no stream holds the camera. Two starts for one camera
  are serialised, so they can't open two connections either. `camera.Conns` counts open RTSP
  connections per camera; the tests check that the peak stays 1.
- **Handover:** the watch (4 fps, the camera's areas, the tracker's confirmation) closes its
  connection and starts a porch session, which opens the main stream with the URL the watch holds
  (no node lookup). A session on a watched camera ends with its stream (closed unless a member is
  viewing it), and the watch comes back. `porch: handover … ms` logs confirmation → first frame.
  A person confirmed in the first 10 s back where one was at the last handover (IoU ≥ 0.3) is the
  same one still there (or a static false find): no second handover for them (loop #7, 2026-12-21:
  one per ~20 s session, all night). The doorbell.stranger alert also backs off per doorbell for
  greetBackoff (15 min) across sessions; a ring resets it.
- **Detector threads:** the watch's detector runs on 1 onnxruntime thread. With 2 (as sessions
  use), onnxruntime spins its pool between runs: at 2 fps on 640×480 that measured ~0.77 of a core
  on an i7-13700KF; with 1, ~0.15 (≈0.04 RTSP + decoding, ≈0.11 detection at ~60 ms a frame).
  At 4 fps (since 2026-12-08) detection doubles: expect ~0.25–0.3 of a core.
- **URLs:** held in memory by the running watch only; dropped when it stops (setting off, porch
  feed off, shutdown) or after a failed connection (asked again).
