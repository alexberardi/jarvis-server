# Capability map: front-of-house camera features

Status: **approved by the user 2026-11-30.** Module specs follow in build order. The gate was: the user approves the module boundaries,
dependencies and build order before any module spec below is written. Build starts once
the Reolink doorbell is installed.

The doorbell is one camera feeding many features. This map covers the follow-on features
the user picked (packages, bins, porch questions, indoor snapshot, arrivals, loitering) and places
the two specs already written ([door-screener](door-screener.md), [street-speed](street-speed.md))
on the same foundation, so the camera connection and detection are built once.

| Module id | Responsibility | Depends on |
| --- | --- | --- |
| `camera-link` | The camera connection: a generic contract (`IJarvisCamera` in the SDK) that vendor packages implement (streams, talk-back, snapshots, events (button, person, vehicle, package), chime mute). No vendor code in jarvisd (camera-link D5). No features of its own | — |
| `porch-feed` | Continuous detection and tracking on the stream: people, vehicles, packages in household-drawn zones (porch, path, driveway, curb, street). Writes a short-lived **porch event log** (who/what, where, when, how long, snapshot) that features read. Spec: [porch-feed.md](porch-feed.md) | `camera-link` |
| `faces` | Face enrolment, recognition, Faces you may know (door D4–D9). Spec: [faces.md](faces.md) | `porch-feed` |
| `door-screener` | Already specced (D1–D32) | `camera-link`, `porch-feed`, `faces` |
| `street-speed` | Already specced (D1–D12) | `porch-feed` |
| `indoor-snapshot` | Show who's at the door on touch displays / TVs when the door rings or Jarvis needs a decision | `camera-link` (+ `door-screener` events) |
| `porch-ask` | "Who's been by today?" from the event log, and "What's going on in the front yard?" from a live snapshot + vision model | `porch-feed`, `faces` |
| `arrivals` | A recognised member or guest at the doorbell becomes a `doorbell.face` signal for routines, plus an indoor announcement and a doorbell greeting with a 15-minute backoff ([2026-12-07 decision](../decisions/2026-12-07-door-face-signal.md)) | `faces` |
| `packages` | Package delivered / still out at dusk / picked up by someone not recognised; matched to expected deliveries when known | `porch-feed`, `faces`; `email-deliveries` optional |
| `email-deliveries` | Expected deliveries from "out for delivery" / "delivered" emails | email flow (exists); independent of the camera |
| `bins` | Trash and recycling: pickup schedule; "bins aren't out" the night before and "bins still at the curb" after pickup, checked with a snapshot of the curb zone at set times | `camera-link` (snapshot only) |
| `loitering` | People or vehicles staying out front longer than N minutes; the same vehicle passing repeatedly (by appearance, no plates, street D5) | `porch-feed` (+ `street-speed`'s vehicle tracks for passes) |

Build order:

1. `camera-link`
2. `porch-feed`, and `email-deliveries` in parallel (it doesn't need the camera)
3. `bins`, `indoor-snapshot` (small, early wins that prove the link and the snapshots)
4. `faces`
5. `door-screener` (Watch mode first), `street-speed`
6. `porch-ask`, `arrivals`, `packages`, `loitering`

No cycles: features only read `porch-feed` / `faces`; nothing feeds back into them.

## Assumptions behind the map

1. **One detection pipeline.** `porch-feed` runs one detector/tracker on the stream for every
   feature, rather than each feature decoding video on its own. The camera's own AI events
   (person, vehicle, package) are used as hints, not as the only source.
2. **Bins don't need continuous detection.** There is no "bin" class in the camera; a snapshot
   of the curb zone at check times (e.g. 8 pm the night before, 6 pm pickup day), judged by
   the vision model, is enough. Home rules (#713) is not built yet, so `bins` uses the
   existing scheduler and can become a rule once rules exist.
3. **Presence reuses the existing signal** (`presence.seen` per user, docs/cc/10) with a door
   source; no new presence system.
4. **Indoor screens** use the existing touch-display / cast path for nodes; no new display
   protocol.
5. **The porch event log is short-lived** and follows the door's retention window (door D9/D27);
   long-lived records (speed numbers, package history) belong to their own module.
6. **Video only, no audio,** for everything except the door conversation itself: street
   conversations are never captured or transcribed (wiretap laws), especially for `loitering`.
7. **`loitering` reports what happens, not who someone is:** times, durations, snapshots, and
   repeat vehicles by appearance. It never names or profiles a specific neighbour.
