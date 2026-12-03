# Spec: camera WebRTC (live view, talk-back, WebRTC-only cameras)

Module of [porch-map.md](porch-map.md), extending [camera-link.md](camera-link.md). Status:
**spec approved by the user 2026-11-30** (D1–D9). Build plan below: awaiting review.

## Objective

One WebRTC path for cameras, built right from the start (user 2026-11-30: "do it the right way
from the start"), not HLS first and WebRTC later:

1. **Out to the app:** members watch a camera live with sub-second latency, and talk through
   it (door D25: live view and talk-back over Jarvis). HLS (camera-link task 0) stays only as
   a fallback.
2. **In from WebRTC-only cameras:** a camera whose provider offers only WebRTC (the user's Nest
   doorbell: `supportedProtocols: ['WEB_RTC']`, H264 + Opus) streams through the same path. jarvisd
   is the WebRTC client toward the provider; the device package does the provider call (the
   SDK hook grows an offer/answer form beside the RTSP `LiveStream`).
3. **Talk-back:** a member's voice goes from the app to the camera's speaker (RTSP backchannel
   G.711 on the Reolink; whatever the provider supports for cloud cameras), and in Talk mode the
   door screener uses the same speaker path.

**Done means:** the user's Nest doorbell plays in the app (video and audio) with under a second of
delay; the Reolink plays the same way when it arrives; a member can hold to talk and be heard at
the door; HLS still works for a client without WebRTC.

## What exists (verified 2026-11-30)

- jarvisd: RTSP in (gortsplib), HLS out (gohlslib), package cameras over `camera-stream`
  (`camera_live.go`); pion is in go.mod only indirectly (rtp, sdp, ice…), not `pion/webrtc`.
- SDK 0.20.0 `get_live_stream` / `extend_live_stream` (RTSP URL); Nest package implements the RTSP
  variant (`GenerateRtspStream`), which Google refuses (400) for WebRTC-only devices.
- Mobile: `CameraViewScreen` plays HLS with expo-av; the app already ships
  `react-native-webview` 13.15 (WebView WebRTC: Android WebView and iOS WKWebView ≥ 14.3,
  microphone included) and `expo-video`; no `react-native-webrtc`.
- Devbox proof (2026-11-30): Google sign-in through the relay on Android (with mobile #179),
  token refresh against Google, `camera-stream` reaching the Nest package and Google.

## Design sketch (to settle through the questions)

```
Nest (WebRTC) ──► jarvisd (pion: client toward the provider) ─┐
Reolink (RTSP) ─► jarvisd (gortsplib)                         ├─► one track fan-out ─► app (pion: server, WHEP-like)
                                                              └─► HLS fallback
app mic ─► jarvisd ─► camera speaker (RTSP backchannel G.711 / provider talk-back)
```

- Video is forwarded, never transcoded (H264 in, H264 out).
- Audio: Opus is native to WebRTC; G.711 (Reolink speaker) and AAC (Reolink mic) need conversion
  in pure Go (`CGO_ENABLED=0`, no ffmpeg in jarvisd): a decoder/encoder choice is a question.

## Decisions

- **D1 (2026-11-30): the app plays WebRTC natively with `react-native-webrtc` (Q1 option b).**
  The user prefers the native, "right" way and accepts that player changes ship as app
  releases ("I'd rather do everything the right way and require a release than hack something
  in"). Consequences: a new native dependency and its Expo config plugin (mobile repo; changes
  `app.json`/plugins, so its PRs wait for the user's review), kept in step with Expo SDK
  upgrades; the camera screen gets a native `RTCView`, the mic for talk-back through the
  module; the admin web (Q7) needs its own browser player, which shares only the signaling.
  HLS stays as the fallback (Q8).
- **D2 (2026-11-30): signaling is WHEP-style HTTP (Q2 option a, RFC 9725).** The app POSTs its
  SDP offer to the existing API (`…/cameras/{id}/webrtc`) and gets the answer in the response;
  DELETE ends the session. Same auth and tiers as the other camera routes (new routes, so their
  PR waits for review). Non-trickle ICE (gather, then answer); the talk-back audio track is in
  the first offer (sendrecv, muted until the member talks), so no renegotiation. Camera status
  ("offline") reaches the app through the existing push/poll paths, not the session. Trickle
  ICE (WHEP PATCH) can be added later if remote setup (Q3) proves slow.
- **D3 (2026-11-30): a provider-agnostic TURN setting; without one, WebRTC is LAN-only and
  away-from-home falls back to HLS (Q3 option c, with a as the default).** The app reaches
  jarvisd remotely through the Cloudflare tunnel, which carries HTTP only, not WebRTC's UDP. A
  household-level "TURN server" setting (URL, username, credential: any TURN server, self-hosted
  coturn, pion's embedded one, or a cloud TURN) is handed to jarvisd and to the app's
  RTCPeerConnection. Unset (the default, zero setup): on the LAN phone and jarvisd connect
  directly; away from home the app uses HLS through the tunnel (watch with a few seconds'
  delay, no talk-back). A cloud relay only carries DTLS-SRTP ciphertext and is the household's
  explicit opt-in (local-first). Admin-only setting, credential stored as a secret.
- **D4 (2026-11-30): hold to talk (Q4 option a).** The member holds a button to speak and
  releases to listen; nothing is sent when not held (the talk-back track stays muted). While
  holding, the door audio played to the member is ducked, because the door side has no confirmed
  echo cancellation. Talking takes over from Jarvis (door D25: "one moment", Jarvis stops
  speaking). The app shows clearly when the member's voice is going out.
- **D5 (2026-11-30): any household member who can watch can talk (Q4b option a).** Answering the
  door is an everyday household act; it matches the door screener's "everyone sees the same
  door". Nothing said is recorded (door D26).
- **D6 (2026-11-30): one new audio dependency, a pure-Go AAC-LC decoder; everything else is
  passed through (Q5 option a).** App mic → Reolink speaker: the app's WebRTC sends G.711 PCMU,
  forwarded to the RTSP backchannel unchanged. Nest → app: Opus, passed through. Reolink mic
  (AAC only) → decoded to PCM by **tphakala/go-aac** (pure-Go port of FFmpeg's fixed-point
  AAC-LC decoder, no cgo, LGPL-2.1-or-later, compatible with jarvis-server's AGPL-3.0) → G.711
  to the app and 16 kHz PCM to speech-to-text (camera-link task 5, the door screener). Accepted
  limit: no mature pure-Go Opus encoder, so Reolink audio reaches the app at 8 kHz phone quality.
  Before relying on it: check its current release and decode real Reolink AAC samples
  (camera-link task 9, the hardware probe).
- **D7 (2026-11-30): talk-back follows camera capabilities; Nest is watch-and-listen only (Q6
  option a).** Google's SDM WebRTC stream requires `a=recvonly` audio, Opus only, m-lines in the order
  audio, video, application, and the answer used within 30 s; talkback is not supported and
  renegotiating to add a mic track fails (Google docs: camera-wired, doorbell-battery,
  CameraLiveStream trait; Nest community report 2025). The hold-to-talk button appears only on
  cameras whose capabilities include a reachable speaker (camera-link D2); on the Nest the app
  says once that Google doesn't allow talking through Nest cameras from other apps. A Nest can
  never be the door screener's camera (it needs a speaker and a chime mute).
- **D8 (2026-11-30): a browser player in the web app, built first, as the backend's proof (Q7,
  the user's framing).** Browser WebRTC needs no dependency and uses the same WHEP signaling (D2).
  It is built before the mobile player so the server side (ingest, fan-out, signaling, talk-back)
  is proven first, including in CI: `scripts/e2e web` with headless Chrome, fake media and
  `tools/camerasim`. Then the mobile player (D1) is layered on a backend known to work. Scope: a
  camera page with live view and hold to talk; polish beyond what the proof needs comes with the
  member web app work.
- **D9 (2026-11-30): the app falls back to HLS automatically (Q8 option a).** The player tries
  WebRTC first; if it doesn't connect within a few seconds (away from home without TURN, a
  blocking network), it switches to HLS by itself, says "Delayed view, talking isn't
  available" and hides the talk button. Street-speed clips are recorded from the camera's own
  stream, not from HLS, so they are unaffected.

## Question queue

- ~~Q1 — How the app plays WebRTC~~ → D1. Was: a WebView page (no new native dependency) or
  `react-native-webrtc` (native module).
- ~~Q2 — Signaling~~ → D2. Was: between app and jarvisd: WHEP-style HTTP offer/answer on the existing API, or
  a WebSocket.
- ~~Q3 — Away from home~~ → D3. Was: LAN only, or reachable remotely (STUN; TURN through what).
- ~~Q4 — Talk-back UX~~ → D4
- ~~Q4b — Talk-back rights~~ → D5. Was: any member or admins only. Was: talk-back UX and rights: hold-to-talk or a toggle; any member or admins only.
- ~~Q5 — Audio conversion in pure Go~~ → D6. Was: which Opus/G.711/AAC codecs, or video + one-way audio first.
- ~~Q6 — Cloud talk-back~~ → D7. Was: does Nest's WebRTC accept our audio (sendrecv), and if not, what the
  app shows.
- ~~Q7 — Admin web~~ → D8. Was: live view there too, and when.
- ~~Q8 — HLS fallback~~ → D9. Was: when the app uses it (old app versions, WebRTC failure), and whether it
  stays for street-speed clips.

## Build plan (draft for review)

Order follows D8: prove the server in a browser first, then the Nest, then the app.

| # | Task | Repo | Acceptance | Verify | Review hold |
| --- | --- | --- | --- | --- | --- |
| W1 | **Hub:** one camera session fans out to every consumer. `camera.Live` becomes a source feeding subscribers (the HLS muxer, WebRTC peers). Adds `pion/webrtc` (pure Go) | server | One RTSP session serves HLS and N WebRTC peers; the last one leaving closes the camera | unit tests with `cameratest` | no |
| W2 | **WHEP routes** (D2): `POST …/cameras/{id}/webrtc` (offer → answer, `Location`), `DELETE …/webrtc/{session}`; non-trickle ICE; household access; idle sessions end | server | A pion test client gets video from `cameratest` through the real routes; other households 403, no token 401 | handler tests; tier tests | **yes** (new routes) |
| W3 | **Browser player** (D8): a camera page in the web app with live view and hold-to-talk (talk wired in W6) | server (web) | Plays `tools/camerasim` in headless Chrome | `scripts/e2e web` (fake media), screenshots, design audit, `e2e/coverage.json` | no (uses W2's routes) |
| W4 | **SDK offer/answer hook:** `get_webrtc_stream(device, offer_sdp)` → `WebRtcStream(answer_sdp, expires_at, extension)` and `extend_webrtc_stream`; 0.21.0 | SDK | Hooks optional, typed, documented | pytest | no |
| W5 | **Nest in:** the Nest package implements W4 (`GenerateWebRtcStream` / `ExtendWebRtcStream`); jarvisd builds a client offer to Google's rules (D7: audio recvonly Opus, video H264, data channel, in that order; answer used within 30 s) and feeds the hub; the agent passes `offer_sdp` on `camera-stream`; SDK pin moves to 0.21.0 | package, server | The user's Nest doorbell plays in the browser player with sound, extended past 5 minutes | package tests (fake SDM), jarvisd tests (a fake WebRTC provider), **devbox with the real Nest** | no |
| W6 | **Talk-back** (D4, D5, D7): the peer's PCMU track → the camera speaker over the ONVIF RTSP backchannel (gortsplib); a `speaker` capability gates the talk button; door audio ducked while talking; a take-over hook for the door screener (D25) | server (+web) | Audio sent from the browser arrives at `camerasim`'s backchannel; no talk button on the Nest | unit + e2e web | no |
| W7 | **AAC decode** (D6): tphakala/go-aac → PCM → PCMU to peers (and 16 kHz PCM for camera-link task 5) | server | `cameratest` AAC audio reaches a WebRTC peer as PCMU | unit; decode a recorded Reolink sample when available | no (dependency named in D6) |
| W8 | **TURN setting** (D3): household admin setting (URL, username, credential as a secret); ICE servers for pion and in WHEP `Link` headers for clients | server (+web) | With a test coturn/pion TURN, a peer connects via relay; unset = LAN only | unit + a local TURN in tests | **yes** (settings tier + secret handling) |
| W9 | **Mobile player** (D1, D9): `react-native-webrtc` + its Expo config plugin; `CameraViewScreen` on WebRTC with automatic HLS fallback; hold-to-talk with mic permission | mobile | Plays the sandbox camera on the harness Android emulator and the iOS simulator; falls back to HLS when WebRTC can't connect | jest/tsc; `scripts/mobile-shot`; by hand on device | **yes** (`app.json`/plugins; ships to testers) |
| W10 | **Hardware:** the Reolink through W1–W7 when it's installed (with camera-link task 9) | — | Live view, door audio, talk-back on the real doorbell | by hand | — |

W8 as built (2026-12-01): household keys `cameras.turn_url` (turn:/turns:), `cameras.turn_username`
and `cameras.turn_credential` (secret, write-only) in the household settings allowlist; a household
admin sets them through the household settings API, the superuser through Settings → cameras. jarvisd's
peer gathers a relayed candidate (tested against a pion TURN on loopback), which is enough for a phone
away from home to connect, as the phone reaches the relay and jarvisd grants it permission. The
same server goes to clients in RFC 9725 `Link` headers for later use (ICE restarts). The web
Household page has no TURN card yet; it comes with W9's mobile setting screen.

W8 follow-up (2026-12-03, [decision](../decisions/2026-12-03-turn-short-lived-logins.md)): a relay on
jarvisd's side alone fails away from home (the TURN server drops the phone's packets: no permission
for its public address), so clients now get the TURN server before they offer, from
`GET /api/v0/households/{household_id}/cameras/ice-servers`, and with the new `cameras.turn_secret`
every peer gets its own login that expires in a day. The web Household page has a "Cameras away
from home" card for household admins; the app's comes with its client change.

W7 as built (2026-12-01): tphakala/go-aac v0.7.2 (`pcm.FrameDecoder`, raw access units plus
the SDP's AudioSpecificConfig). `Live.AddAudioSink` gives mono 16-bit PCM at the camera's rate,
decoded only while a sink listens. Each WHEP viewer that offers audio gets a PCMU track at 8 kHz
(`audio.Resampler` + the phone's mu-law encoder); camera-link task 5 adds its own 16 kHz sink.
`cameratest` now serves a 1 kHz AAC-LC tone beside the video, and the test checks that the
viewer hears 1 kHz. A camera whose AAC go-aac can't decode (HE-AAC) keeps HLS sound only. The
web player asks for video only, and plays muted; its sound control comes with W6's talk button.
The Nest's Opus is still dropped (pass-through is a separate step).

W6 server as built (2026-12-01):
- **Speaker:** jarvisd asks every RTSP camera for the ONVIF backchannel (`Require:
  www.onvif.org/ver20/backchannel`) and dials again without it if the camera refuses (551).
  A mu-law 8 kHz mono backchannel is the camera's speaker (`Live.HasSpeaker`).
- **Answer:** one audio m-line, PCMU only. It is `sendrecv` when the camera has sound and a
  speaker, `sendonly` (listen only) without a speaker, so the answer's direction is the app's
  talk-button gate (D7) with no extra API. pion upgrades a sendonly transceiver for a sendrecv
  offer, so for a camera without a speaker the offer's audio is marked receive-only first.
- **Talk:** the member's RTP payloads go to the backchannel unchanged (`Live.Speak`). One
  talker at a time: the speaker stays with the last talker until 1 s after their last
  packet. Digital silence (a muted track) doesn't count as talk.
- **Hold to talk (client contract):** while the button is up, the app sends nothing
  (`replaceTrack(null)`), not a disabled track.
- **Ducking (D4):** the door's sound to a talking member drops about 12 dB until 300 ms after
  their last word.
- **Tests:** `cameratest.ServeSpeaker` records the backchannel, and
  `ServeRefusingBackChannel` stands in for an older camera.
- **Still to do:** the take-over hook for the door screener (D25) comes with the screener. A
  Nest's Opus isn't forwarded yet, and its answer never offers talk.

W6 web as built (2026-12-01): the browser player offers a sendrecv audio m-line beside the
video and reads the answer's direction: `talk`, `listen` or `none` (`liveView.ts`). The camera
page shows a Sound toggle (starts muted, as browsers only autoplay muted) and, with a speaker,
a Hold to talk button: pointer (captured, so sliding off doesn't drop it) or Space/Enter. The
microphone is asked for on the first press and kept for the session; while the button is up the
sender has no track. A listen-only camera says so instead of showing the button. Talking needs
a secure context: over plain HTTP on a LAN address the page says to use HTTPS. The e2e fixture
camera has a speaker and prints `heard`; `camera-live.spec.ts` holds the button with Chromium's
fake microphone and waits for it, and checks the camera's sound arrives.

W6 for the app (2026-12-01, [decision](../decisions/2026-12-01-native-talk-renegotiates.md)): a
native WebRTC stack keeps the phone's microphone open and sending while its audio channel can send,
so the app opens listen-only and renegotiates the session to add its talk channel on press and
withdraw it on release: `PUT /api/v0/cameras/webrtc/{session}` (application/sdp in and out, the
session's household only; `Peer.Renegotiate`). The first answer carries `Jarvis-Camera-Speaker: 1`
when the camera has a speaker. The browser keeps the sendrecv first offer. Tested with a pion
client that presses, talks, releases and presses again (`TestTalkChannelOpensOnlyWhileHeld`).

Order: W1 → W2 → W3 (server proven in a browser) → W4 → W5 (the Nest) → W6 → W7 → W8 → W9.
W4 can start beside W1. After W3, the browser shows `camerasim`; after W5, the user's Nest.

**Risks**
- `pion/webrtc` is a large dependency (pure Go, widely used); it adds to jarvisd's binary.
- Nest SDP rules are strict and only documented loosely; W5's devbox run is the real check.
- The Nest's Opus audio can't go into MPEG-TS HLS: the HLS fallback (D9) for a Nest is video-only
  unless HLS moves to fMP4 (Opus in fMP4 isn't playable everywhere).
- go-aac is young; W7 checks it on real Reolink audio before the door screener relies on it.
- `react-native-webrtc` and Expo SDK upgrades must move together (W9 onward).
