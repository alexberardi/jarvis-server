# Spec: camera-link

Module of [porch-map.md](porch-map.md) (approved 2026-11-30). Status: **spec approved by the user 2026-11-30** (D1–D4). Build plan below: awaiting review.

## Objective

The connection between jarvisd and a household's camera(s): login and session, the event push
(button, person, vehicle, package), video and audio streams, two-way audio, and the doorbell
chime. It has no features of its own; door-screener, street-speed, porch-feed, bins and
indoor-snapshot consume it. Built first, and verifiable on its own with the real doorbell.

**User:** a household admin adds the camera once (address, credentials) and sees that it is
connected. Everyone else only meets it through the features.

**Done means:** with the Reolink Video Doorbell PoE on the LAN, jarvisd stays connected for 24 h,
reports every button press and person event, can grab a snapshot, read the stream's audio and
video, send audio to the speaker, and mute/unmute the Chime V2 for a duration. The four
hardware risks in [door-screener.md](door-screener.md) (feature check) are measured and written down.

## Assumptions (correct any of these)

1. Lives in jarvisd (server), not on a node: the camera is on the LAN and the server is
   always on. RTSP via gortsplib v5 (pure Go, CGO-free).
2. Credentials are household secrets (the existing encrypted settings), entered by an admin;
   never logged; the camera account is a dedicated local user, not the Reolink cloud account.
3. One camera per household is enough for the first version, but the data model allows several
   (camera id everywhere), so a second camera is a setup step, not a migration.
4. Off unless `door.enabled` / the consuming feature is on (door D30); with nothing enabled no
   connection is opened.
5. Session hygiene from the research: one login reused, clean logout on shutdown, reconnect with
   backoff, never hammer a locked account.
6. Firmware is never changed by Jarvis.

## Tech stack

Go (the repo's toolchain, `CGO_ENABLED=0`), gortsplib v5 for RTSP and the ONVIF backchannel,
a small Baichuan client for the vendor event/chime protocol (reference: reolink_aio 0.23.2),
SQLite via the platform DB helpers, the scheduler and settings already in jarvisd.

## Commands

```bash
CGO_ENABLED=0 mise exec go@1.27 -- go build ./cmd/jarvisd
mise exec go@1.27 -- go test ./internal/modules/cc/camera/...      # while iterating
scripts/check --all                                                 # before committing
scripts/sandbox up --name camera-link --llm scripted --ui           # admin setup page
```

## Project structure (proposed)

```
internal/modules/cc/camera/          generic contract + registry (no vendor names)
internal/modules/cc/camera/onvif/    generic adapter: RTSP streams, ONVIF events/snapshot, backchannel (D2)
internal/modules/cc/camera/reolink/  uses camera/onvif; adds Baichuan events + chime (D1, D2)
internal/modules/cc/migrations/      camera rows (YYYYMMDDHHMMSS_cameras.sql)
web/admin/src/...                    admin setup page (Beta)
tools/camerasim/                     fake camera for tests and the sandbox
```

## Code style

Follow the phone provider seam (`internal/modules/cc/phone/provider.go`): a small interface
in core, documented per method, fakes in tests, adapters behind it. Errors are explicit,
contexts cancel everything, `slog` for logs.

## Testing strategy

- Unit: adapters against recorded protocol fixtures (Baichuan XML, RTSP SDP from the device).
- Integration: `tools/camerasim` serves RTSP (with a backchannel track) and a fake event
  push; tests cover reconnect, lockout backoff, mute expiry and shutdown logout.
- Hardware probe (manual, the user's doorbell): a script that records latency and the four
  risks; results go into the spec. Not in CI.
- No wall-clock waits in tests (fake clock), per the repo rule.

## Boundaries

- Always: credentials only in household secrets; one session per camera; unmute on shutdown
  and on loss of connection where the device allows it; fake camera in CI.
- Ask first: new dependencies beyond gortsplib; any write to camera settings other than chime
  mute/unmute and stream enablement; anything that opens ports to the internet.
- Never: firmware changes; cloud login; audio capture outside an active door conversation
  (porch-map assumption 6); vendor names in core contracts.

## Success criteria

1. Admin adds the doorbell; the page shows connected, model, firmware.
2. 24 h soak on the real device: no lost button events (count vs presses), reconnects logged.
3. Snapshot on demand in < 1 s.
4. Speaker latency measured on both audio routes (RTSP backchannel, vendor talk).
5. Chime mute for N s expires on the device with jarvisd stopped.
6. Press events still arrive while the chime is muted and after audio playback.
7. CI covers the contract with the fake camera.

## Decisions

- **D1 (2026-11-30): vendor code is a Go adapter inside jarvisd, behind a generic camera contract
  (Q1 option a).** The user called it a necessary evil: core should stay provider-agnostic, but
  a camera is real-time infrastructure (like the phone providers), and a package would make the door
  depend on a node being up. **Hard condition: it is dormant unless a household opts in.** No
  goroutine, connection, port, timer or log line runs for the camera module until an admin has
  added a camera **and** a consuming feature is enabled; removing the camera or disabling the
  last feature stops it completely. The adapter lives in its own folder (`camera/reolink/`);
  nothing outside it names the vendor. A test asserts that a fresh jarvisd with no camera starts
  no camera work.
- **D2 (2026-11-30): generic first; Reolink builds on it (Q2 option b, the user's shape).**
  "Stay generic wherever we can." The base adapter speaks the standards: RTSP streams, ONVIF
  events (motion, person, doorbell press where the camera offers them), the ONVIF RTSP backchannel for
  the speaker, ONVIF snapshots. Any ONVIF camera gets the features that only need these.
  The Reolink adapter **uses** the generic one and adds only what the standards lack: the
  Baichuan event push (faster, and the doorbell's press on firmware whose ONVIF event is
  missing) and the Chime V2 mute. The contract reports **capabilities** per camera (events it
  can send, speaker, chime mute, timed mute), and features check them: the door screener
  requires chime mute; street speed needs only video. The generic path can be tested on the
  user's Reolink too (it speaks ONVIF), so it is not untested code. Other brands remain
  unverified until someone has one.
- **D3 (2026-11-30): discovery with manual entry as the fallback (Q3 option b).** ONVIF
  WS-Discovery (UDP multicast to 239.255.255.250:3702) lists cameras that answer; the admin
  picks one and enters credentials; manual IP entry is always available. "Test connection"
  reports model, firmware and capabilities before saving. The page reminds the admin to give the
  camera a fixed IP. Where discovery doesn't work: another subnet/VLAN, jarvisd in a container
  without host networking, or ONVIF turned off on the camera. Recent Reolink firmware ships with only
  :9000 open, so the setup guide says to switch on ONVIF/RTSP in the Reolink app first (or
  Jarvis offers to enable them over Baichuan after a manual add; ask-first under Boundaries).
- **D4 (2026-11-30): every member is told when a camera goes offline (Q4 option b).** A push
  after 5 minutes offline (fixed default; blips under that stay silent) and another when it's back.
  Every member, not only admins: the user tends to miss notifications and another member
  catches them. One push per outage, not a repeat.

## Open questions (queue, one at a time)

- ~~Q1 — Where vendor code lives~~ → D1
- ~~Q2 — Standard-only fallback~~ → D2. Was: support any ONVIF camera without a vendor adapter (streams +
  ONVIF events, no chime), or Reolink only for now.
- ~~Q3 — Admin setup~~ → D3. Was: manual IP + credentials, or discovery on the LAN.
- ~~Q4 — Connection-health alerts~~ → D4. Was: who is told when the camera goes offline, and after how long.

## Build plan (draft for review)

Most of the module can be built **before the doorbell arrives**, against a fake ONVIF camera
fed by this box's webcam. Only the Reolink protocol checks and the hardware success criteria
(2, 4, 5, 6) wait for the device.

| # | Task | Needs the doorbell? | Acceptance | Verify |
| --- | --- | --- | --- | --- |
| 1 | Camera contract, capability flags, manager, `cameras` migration, credentials in household secrets; **dormancy** (D1) | No | Interface documented; a fresh jarvisd with no camera starts no goroutine/connection/timer | unit + a dormancy test |
| 2 | `tools/camerasim`: RTSP server (gortsplib) with H.264 + AAC 16 kHz, a backchannel track that records what it receives, minimal ONVIF SOAP (capabilities, profiles, stream/snapshot URI, PullPoint events), WS-Discovery responder; feed from a test pattern or `/dev/video0` | No | Discoverable, streamable, scriptable button/person events | its own tests; ffprobe against it by hand |
| 3 | Generic ONVIF adapter: discovery, connect, capabilities, snapshot (D2, D3) | No | Finds and connects to camerasim; snapshot < 1 s | tests vs camerasim |
| 4 | ONVIF events → normalised events (press, person, motion), reconnect with backoff, lockout-safe, fake clock | No | No lost events across forced disconnects | tests vs camerasim |
| 5 | Media: video/audio read; mic audio → 16 kHz PCM; speaker via the ONVIF backchannel (G.711, Reolink packetisation per go2rtc) | No | Round trip through camerasim: frames out, PCM in, backchannel bytes recorded | tests vs camerasim |
| 6 | Health: online/offline, 5-min offline push + back-online push to every member (D4) | No | One push per outage | tests with fake clock + fake push |
| 7 | Admin setup page (Beta): discovered list, manual add, Test connection, capabilities, fixed-IP reminder; new admin routes + tier expectations | No | Sandbox screenshots; e2e web spec | `scripts/e2e web`, screenshots; **PR held for review** (new /api routes) |
| 8 | Reolink adapter on top of ONVIF: Baichuan login, event push (cmd 31/33), chime 609/610 (D2) | Code: no; proof: yes | Protocol code from reolink_aio's source, unit-tested on fixtures | fixtures now; real wire captures replace them on the device |
| 9 | Hardware probe + 24 h soak on the doorbell: latency both routes, press after playback, mute expiry with jarvisd stopped, presses while muted | Yes | Success criteria 2, 4, 5, 6 measured and written into this spec | manual run, results committed |

| 0 | **Live view (merged, #726)**: the app's existing camera routes stream RTSP → HLS (gortsplib + gohlslib, pure Go), on demand, closed on stop or 30 s idle; `jarvisd camera add` until task 7; `tools/camerasim` | No | Real routes serve H.264+AAC segments; 401/403 for others | unit + in-process camera; sandbox check |
| 10 | **Cameras from device protocols** (merged: #728 RTSP, #733 WebRTC per [camera-webrtc.md](camera-webrtc.md); user 2026-11-30: "do it properly"): a package's camera (Nest Hello first) gets live view through its protocol; design below | No (a Nest Hello) | A Nest Hello plays in the app via the Nest package, credentials never leave the package | SDK + package tests; Go agent + jarvisd tests; by hand on the user's Hello |

Order: 0 → 1 → 2 → 3 → 4, 5 (parallel) → 6 → 7; 8 can start after 1; 9 when the doorbell is up; 10 after 0.

### Task 10 design: cameras from device protocols

Today the SDK hook `get_stream_source()` (jarvis-command-sdk `device_protocol.py:151`) returns a
**go2rtc recipe** (`nest:?client_id=…&client_secret=…&refresh_token=…`), so long-lived OAuth
secrets leave the package, and only go2rtc can use it. jarvisd has no go2rtc (D29), the Go agent
has no `camera-credentials` handler (go-pi-node.md lists it as dropped), and jarvisd has no result
route. The Nest package calls `GenerateRtspStream` only in `control("get_stream")` and discards the URL.

Proposed (core stays generic; only the package knows Nest):

1. **SDK** (jarvis-command-sdk): a new optional hook
   `get_live_stream(device) -> LiveStream | None`, where `LiveStream` is `url` (rtsp/rtsps, short-lived
   credentials only), `expires_at` (optional) and `extension` (opaque dict); and
   `extend_live_stream(device, extension) -> LiveStream | None` for providers whose streams must be
   kept alive. `get_stream_source` stays for go2rtc users, documented as legacy.
2. **Nest package** (jarvis-device-nest): `get_live_stream` calls `GenerateRtspStream` with the
   secrets it already holds and returns the `rtsps://` URL, `expiresAt` and the extension token;
   `extend_live_stream` calls `ExtendRtspStream`. WebRTC-only Nest models return None (no RTSP).
3. **Go agent**: sidecar methods `device_live_stream` / `device_live_stream_extend` (template:
   `device_removed`, `jarvis_sidecar.py:1635`), and a `camera-stream` topic handled like
   `device-state` (`devices/devices.go`), posting to `/api/v0/camera-stream-results/{rid}`.
4. **jarvisd**: a camera with no `cc_camera_streams` row but a protocol-backed node binding
   (`pickDeviceNode`) gets its URL from the node (`awaitNode`, `smarthome_control.go:31`) when a
   member opens it; the URL lives in memory only (never stored, never logged); before `expires_at`
   jarvisd asks the node to extend; if extending fails the stream ends and the app's retry asks
   again. The new result route joins `handleResult` (node auth, rid bound to the node): **an
   access-rule change, so that PR waits for the user's review.**
5. Imported cloud cameras whose package has no `get_live_stream` keep the 501 "no local stream".

Risks: the Hello's stream is cloud-relayed (Google), so latency and availability are Google's;
extension semantics (whether an extended stream keeps the open RTSP session) to verify on the
Hello; three repos release in order: SDK, package (Pantry), jarvis-server.


**Risks**
- **AAC decode in pure Go.** The Reolink mic is AAC-LC only; `CGO_ENABLED=0` and no ffmpeg in
  jarvisd (D29) mean a pure-Go AAC decoder is needed. Picking one is a new dependency
  (ask-first): to be checked in task 5; fallback: the HTTP-FLV path or G.711 if the camera
  offers it (it doesn't today).
- **gortsplib v5** is a new dependency (named in the approved spec's tech stack).
- **Baichuan without the device**: fixtures come from reading reolink_aio, not from the wire;
  task 9 may force fixes.
- **The fake can lie**: camerasim encodes our reading of ONVIF; the Reolink's ONVIF (task 9) is
  the real check of the generic path.
