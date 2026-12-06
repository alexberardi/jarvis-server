# Spec: camera-link

Module of [porch-map.md](porch-map.md) (approved 2026-11-30). Status: **D1–D4 approved by the user
2026-11-30; D5–D12 (2026-12-06, the user delegated the design) supersede D1 and D2 and re-plan the
build.** The first version of this spec put the vendor code in jarvisd; since D5 every camera brand
is a Pantry package and jarvisd stays generic.

## Objective

The connection between Jarvis and a household's cameras: live video and audio, talk-back, snapshots,
events (doorbell press, motion, person, vehicle, animal, package), online state, and the doorbell
chime. It has no features of its own; door-screener, street-speed, porch-feed, bins and
indoor-snapshot consume it.

**Who it is for:** a household admin installs the camera's package from the Pantry, enters its
login in the app, scans, and the camera is there. **A third-party developer** supports a new brand
by publishing a package that implements `IJarvisCamera`; no change to jarvis-server (D5).

**Done means:** with the user's Reolink doorbell, the Reolink package (implementing `IJarvisCamera`)
gives live view and talk-back (done 2026-12-06), reports every button press and person event to
jarvisd within a second or two, gives a snapshot on demand, and mutes the chime for a duration; a
Nest package and a fake test camera use the same contract; jarvisd contains no vendor name in any
camera code path.

## Assumptions (correct any of these)

1. Vendor code runs in the package, on a node (the Go agent's Python sidecar); jarvisd talks to
   cameras only through the generic contract and standard protocols (RTSP, the ONVIF backchannel).
2. Camera logins are package secrets (encrypted phone → node, K2); jarvisd never stores them. A
   stream URL may carry a view-only login while someone watches (D10).
3. Several cameras per household; everything is keyed by the device id jarvisd already has.
4. Nothing runs for cameras unless a camera package is installed: the event watcher is the package's,
   and jarvisd's camera code only runs on an event, a view or a feature that asks (D1's dormancy
   condition holds by construction).
5. Session hygiene is the package's job: one login reused, clean logout, reconnect with backoff,
   never hammer a locked account. The SDK documents it; the Reolink package is the example.
6. Firmware is never changed by Jarvis.

## Tech stack

- **SDK (jarvis-command-sdk, Python):** `IJarvisCamera`, `CameraCapabilities`, `CameraEvent`,
  checks in `jdt test`.
- **Go agent:** the sidecar runs each camera package's `watch_events()` under the existing daemon
  supervisor (`internal/agent/pkgdaemons`) and posts each event as a Signal; new sidecar calls for
  snapshot and chime mute.
- **jarvisd:** gortsplib v5 (exists) for streams, audio and the backchannel; Signals reactions
  (`signals_reactions.go`) for `camera.*` kinds; push via the existing notifications path.
- **Packages:** jarvis-device-reolink (reolink-aio 0.23.2: Baichuan push events, `get_snapshot`,
  `set_ding_dong_silent`), jarvis-device-nest, later a generic jarvis-device-onvif.

## Commands

```bash
# SDK
cd jarvis-command-sdk && python -m pytest -q
# jarvis-server
CGO_ENABLED=0 mise exec go@1.27 -- go build ./cmd/jarvisd ./cmd/jarvis-agent
mise exec go@1.27 -- go test ./internal/modules/cc/... ./internal/agent/...
scripts/check --all
scripts/sandbox up --name camera --llm scripted --ui --lan
# a package
cd jarvis-device-reolink && python -m pytest -q tests && jdt test .
```

## Project structure

```
jarvis-command-sdk/jarvis_command_sdk/camera.py     IJarvisCamera, CameraCapabilities, CameraEvent
internal/agent/sidecar/jarvis_sidecar.py            camera watcher entry, snapshot + chime calls
internal/agent/packages/                            camera watchers listed beside daemons
internal/modules/cc/camera/                         generic media (exists: live, WebRTC, speaker)
internal/modules/cc/camera_events.go                camera.* Signal reactions (new)
jarvis-device-<brand>/device_families/<brand>/      the vendor code
```

## Code style

The SDK interfaces' existing style (`device_protocol.py`, `daemon.py`): small ABCs, docstrings per
method, `__forge_hints__` for Forge and jdt, discriminated results, never raise across the sidecar.
In Go, the existing camera module and Signals code.

## Testing strategy

- SDK: unit tests for the dataclasses, the event kinds and the default behaviours.
- Agent: the watcher runs a fake package's `watch_events()` (sidecar test fixture) and posts Signals;
  restart and stop follow the daemon supervisor's tests (fake clock).
- jarvisd: reactions tested with fake Signals and the fake push relay; no wall-clock waits.
- Packages: their own tests against recorded fixtures; the Reolink package's events against the
  user's doorbell by hand (pressing the button rings the chime indoors: only with the user's go-ahead).
- A fake camera package (tests only) proves the contract without hardware.

## Boundaries

- Always: vendor names only in packages; camera logins only in package secrets; the event watcher
  restarts on failure; a press is never dropped by rate limiting or coalescing.
- Ask first: new jarvisd routes (always held for review); writes to camera settings beyond chime
  mute; anything opening ports to the internet.
- Never: firmware changes; cloud logins for local cameras; audio capture outside an active door
  conversation (porch-map assumption 6); a vendor branch in jarvisd.

## Success criteria

1. jarvisd has no vendor-specific camera code (a test greps the camera paths for brand names).
2. With the Reolink package: live view and talk-back in the app (done 2026-12-06 in a sandbox),
   a snapshot on demand in < 1 s, the chime muted for N s and back on by itself.
3. Every button press during a 24 h soak arrives as `camera.ring` (count vs presses), press to
   jarvisd < 2 s; person events arrive while the chime is muted and after talk-back.
4. A camera going offline for 5 min pushes once to every member, and once when back (D4).
5. CI covers the contract with a fake camera package.

## Decisions

- **D1 (2026-11-30, superseded by D5): vendor code is a Go adapter inside jarvisd, behind a generic camera contract
  (Q1 option a).** The user called it a necessary evil: core should stay provider-agnostic, but
  a camera is real-time infrastructure (like the phone providers), and a package would make the door
  depend on a node being up. **Hard condition: it is dormant unless a household opts in.** No
  goroutine, connection, port, timer or log line runs for the camera module until an admin has
  added a camera **and** a consuming feature is enabled; removing the camera or disabling the
  last feature stops it completely. The adapter lives in its own folder (`camera/reolink/`);
  nothing outside it names the vendor. A test asserts that a fresh jarvisd with no camera starts
  no camera work.
- **D2 (2026-11-30, superseded by D5; its generic-first idea lives on in D9): generic first; Reolink builds on it (Q2 option b, the user's shape).**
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
- **D3 (2026-11-30, superseded by D11): discovery with manual entry as the fallback (Q3 option b).** ONVIF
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

- **D5 (2026-12-06, the user): vendor code lives in packages, never in jarvisd.** The user doesn't
  own every camera and can't review and test an adapter per brand; with the vendor code in the
  SDK's contract, any developer publishes a Pantry package and Jarvis supports the camera.
  D1's reason ("the door would depend on a node being up") is answered by door-screener D2: the
  doorbell keeps its own chime and Jarvis only mutes it while screening, so with the node down the
  bell rings as before. The setup guide recommends an always-on node (the agent on the server's
  machine). Decision record: [2026-12-06-camera-vendors-in-packages](../decisions/2026-12-06-camera-vendors-in-packages.md).
- **D6 (2026-12-06): `IJarvisCamera` in the SDK, beside `IJarvisDeviceProtocol`.** A camera package's
  protocol class subclasses both: discovery, state, rooms and controls stay device-protocol
  features, and the camera adds:
  - `camera_capabilities(device) -> CameraCapabilities` (`doorbell`, `talk`, `snapshot`,
    `chime_mute`, `events: set[str]`), reported with each scanned device and stored by jarvisd,
    so features check capabilities, never brands;
  - `get_live_stream` / `extend_live_stream` and `get_webrtc_stream` / `extend_webrtc_stream`
    (unchanged; on `IJarvisDeviceProtocol` they keep working, so Nest and Reolink don't break);
  - optional `get_snapshot(device) -> bytes | None` (JPEG; jarvisd grabs a frame from the stream
    when a package has none);
  - optional `set_chime_muted(device, seconds) -> bool` (0 unmutes; a duration so the mute expires
    on the device even if Jarvis dies, door D2);
  - optional `watch_events() -> AsyncIterator[CameraEvent]` (D7).
- **D7 (2026-12-06): events come from `watch_events()`, run by the agent as a daemon.** The agent
  lists a camera package with `watch_events` as one more daemon (one per package, all its cameras;
  same supervisor, restart with backoff, stopped on uninstall, restarted on changed secrets). Each
  yielded `CameraEvent(entity_id, kind, at, detail)` becomes a Signal: kind `camera.<kind>`,
  source key `camera:<entity_id>:<kind>`, short TTL. Kinds: `ring`, `motion`, `person`, `vehicle`,
  `animal`, `package`, `online`, `offline`. No new route: Signals already have node auth, rate
  limits and the kind → reaction registry. Package authors only yield events; they write no daemon,
  pick no names and never talk to jarvisd.
- **D8 (2026-12-06): `ring` is never dropped or delayed.** The agent sends `ring` at once; repeated
  `motion` / detections from one camera are coalesced (one per kind per camera per 10 s); jarvisd's
  Signal rate limit exempts `camera.ring`. A press must reach the door screener within its mute window.
- **D9 (2026-12-06): talk-back stays generic in jarvisd.** jarvisd sends the member's voice over the
  ONVIF RTSP backchannel of the stream the package returned (G.711 mu-law 8 kHz, built in W6).
  Verified on the user's Reolink 2026-12-06 with a view-only user. A package talk hook (for cameras
  with no backchannel, or faster vendor talk, door risk 2–3 s) is added only when a camera needs it.
- **D10 (2026-12-06): a stream URL may carry the camera login; packages should use a view-only
  user.** The URL crosses the node → jarvisd hop as everything on that hop does (node keys and
  sign-ins too); HTTPS between nodes and jarvisd on the LAN is a separate project, not a camera one.
  jarvisd keeps the URL in memory only and redacts it from logs (exists).
- **D11 (2026-12-06): setup is the package flow; no camera admin page.** Install from the Pantry,
  enter the login in the app (encrypted to the node), scan, add. Replaces D3's jarvisd page and
  ONVIF discovery: a package discovers its own cameras (the Reolink package takes addresses). Plain
  RTSP cameras without a package keep `jarvisd camera add` (cc_camera_streams). Generic ONVIF
  cameras get a first-party jarvis-device-onvif package later, not jarvisd code.
- **D12 (2026-12-06): offline alerts (D4) come from the events.** `camera.offline` / `camera.online`
  from the watcher drive D4's timer in jarvisd (5 min, one push per outage, every member). A
  watcher that dies counts as offline for its cameras after the same 5 minutes.

## Open questions

None open. D1–D4 were asked one at a time on 2026-11-30; D5–D12 were decided on 2026-12-06 with the
user's delegation and can be reopened at review.

## Build plan (2026-12-06, after D5–D12)

Each step is a PR in its own repo, in this order. Release order: SDK → agent + jarvisd (one
jarvis-server release) → packages (Pantry).

| # | Task | Repo | Acceptance | Verify |
| --- | --- | --- | --- | --- |
| 0 | Live view, WebRTC, talk-back, cameras from device protocols (**merged**: #726, #728, #731, #733, #734, #736, #737, #739, #741; task 10 below) | server, SDK, mobile | Nest and Reolink play; talk verified on the Reolink | done |
| 1 | This spec revision + decision record | server (docs) | Reviewed | review |
| 2 | `IJarvisCamera`, `CameraCapabilities`, `CameraEvent`; `jdt` checks; Forge hints; SDK 0.22.0 | jarvis-command-sdk | A fake camera class passes `jdt test`; old protocol-level stream hooks still work | pytest |
| 3 | Agent: camera watchers as daemons (D7), coalescing (D8), Signals out; sidecar `device_snapshot`, `device_chime_mute`; capabilities in scan results | jarvis-server (agent) | A fake package's events reach a fake jarvisd as Signals; restart on crash; ring never coalesced | go test + sidecar tests |
| 4 | jarvisd: store capabilities per device; `camera.ring` → push to members with a snapshot (package snapshot, else a stream frame); D12 offline/online pushes; `camera.ring` exempt from the rate limit (D8); internal `muteChime(device, seconds)` for door-screener | jarvis-server | Fake Signals produce the pushes; snapshot fallback works with camerasim | go test, sandbox |
| 5 | Reolink package: `IJarvisCamera`, Baichuan `watch_events` (visitor, motion, AI types, online/offline), `get_snapshot`, `set_chime_muted` | jarvis-device-reolink | Fixtures in tests; on the user's doorbell: a press arrives as `camera.ring` | pytest, jdt, by hand (press only with the user's go-ahead) |
| 6 | Nest package onto `IJarvisCamera` (capabilities; events via Pub/Sub later) | jarvis-device-nest | Live view unchanged | pytest, by hand |
| 7 | 24 h soak + latency on the doorbell (success criteria 2–4) | — | Numbers written into this spec | manual |

Later, outside this module: jarvis-device-onvif (generic ONVIF package), HTTPS on the LAN (D10).

The first version's tasks 1–9 (jarvisd contract, camerasim ONVIF, jarvisd ONVIF and Reolink
adapters, admin page) are dropped by D5; `tools/camerasim` stays as the fake RTSP camera for
jarvisd's media tests.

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
- **A node down means no events.** Mitigated by door D2 (the bell still rings) and D12 (offline
  push), and the always-on-node advice. Features that need events (door screener) say so in setup.
- **Event latency through the agent** (camera → package → sidecar → agent → jarvisd): expected well
  under a second on a LAN; measured in task 7.
- **One package, many cameras, one daemon:** a slow camera must not hold up another's events; the
  package's watcher handles each camera on its own task (the SDK docs and the Reolink package show how).
- **AAC decode in pure Go** (door-screener needs the doorbell's microphone): still open, unchanged
  from the first version; it is generic media work in jarvisd.
- **Package authors and quality:** a bad package can flood events; the agent's coalescing (D8) and
  the Signals rate limit bound it.
