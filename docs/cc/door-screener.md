# Front-door screener

Status: question round done 2026-11-28 (D1–D32). Next: camera research (below), then a build plan.

## Goal

Stop door-to-door sellers from ringing the bell (and waking a sleeping child) without
getting in the way of people the household wants at the door.

1. **Known people:** a camera recognises household members and people the household has
   enrolled as they approach, and Jarvis greets them by name.
2. **Unknown people:** Jarvis asks what they are there for.
3. **Sellers:** Jarvis asks them to leave, politely, and the doorbell stays silent until
   they have gone.

## What we already have

- **Inbound receptionist** (`docs/cc/phone-sip.md`, `internal/modules/cc/phone/live/inbound.go`):
  answers a caller, asks why they called, takes a message and sends a summary card. It has VAD,
  barge-in, STT → model → TTS turns, an idle hang-up and retention sweeps. The door is the same
  conversation with a different transport (camera mic and speaker rather than RTP) and a
  different outcome set (greet / take message / ask to leave / ring the household).
- **Speaker identity** (`docs/cc/06-media-and-voice-identity.md`): enrolment per (household, user),
  embeddings only, the embedding tagged with its model id, deleted when the account is deleted.
  Face embeddings can follow the same rules.
- **Notifications / inbox**: cards and push for "someone's at the door" and the after-visit summary.
- **Cameras:** deferred at the port (D29 in `07-smart-home.md`). There is no go2rtc or ffmpeg
  in jarvisd today, so this project brings back at least a part of the camera stack.

## Not yet known (research before decisions)

- Which doorbell cameras give us local video, the button press as an event, **and** two-way
  audio without a cloud account. This must be verified on real hardware before anything is
  bought.
- Face detection and embedding models that run locally on the server's hardware,
  and how well they work at a doorstep: at night, from the side, with a hat on.
- Biometric privacy law for faces of non-members (for example Illinois BIPA) and consent
  for recording audio, in the household's jurisdiction.

## Camera candidates (research 2026-11-28, from docs and community reports; nothing bench-tested)

| Model | Fit | Main risk |
| --- | --- | --- |
| **Reolink Video Doorbell PoE** (~$96 Black Friday) | PoE; local HTTP-FLV/RTSP video; button as a local event (TCP push :9000, HA "visitor" sensor); two-way audio via the RTSP backchannel (`Preview_01_sub`); on-device person detection; Wi-Fi Reolink Chime with a "silent time" setting and an undocumented local chime command (`DingDongOpt` on `api.cgi`) | Talk-back reported as flaky by some users; the chime-mute API is not documented; zones are set in the Reolink app only |
| Amcrest AD410 | Local RTSP, mechanical chime | Wi-Fi only; **the button stops working while the backchannel is open**, which rules it out (we need talk and the button at once) |
| Dahua VTO (VTO2202F-P etc.) | PoE, SIP, solid local events | No chime of its own; intercom-grade setup |
| Hikvision DS-KV6113 | ISAPI two-way audio | Mixed reports; some routes silent |
| UniFi G4 Doorbell Pro ($379, no discount) | Polished, local | Needs UniFi Protect hardware |
| DoorBird D2101V (~$1,200+) | Open local API, go2rtc source | Price |

Pick: the Reolink PoE, as a cheap test unit bought within the return window. Verify first: talk-back from jarvisd
while the button keeps firing, the chime mute/unmute from the local API, and person-event latency.

### Reolink Video Doorbell PoE + Chime V2: feature check (2026-11-28)

From reolink_aio 0.23.2 source (the library HA pins), go2rtc, neolink and gortsplib v5 source,
and user reports. [src] = confirmed in source; [rpt] = user reports; nothing tested on hardware.

| Spec need | Status | How |
| --- | --- | --- |
| Button press (D2, D3) | Yes [src] | Baichuan TCP push on :9000 (subscribe cmd 31, event cmd 33 `AlarmEvent`, `visitor` state); ONVIF `RuleEngine/MyRuleDetector/Visitor` as fallback. Latency not measured |
| Person on approach (D3) | Yes [src] | Same cmd 33 push, `AItype` people (also vehicle, animal, package). No "approaching" event: the zone is drawn in the Reolink app (setting it over the API is unclear) |
| Mute chime for a time (D2, D31) | Yes [src] | Baichuan cmd 610 `dingdongSilentMode` with `time` in seconds, 0–43200; `time=0` unmutes; cmd 609 reads it. Being a duration, it should expire on the device even if jarvisd dies (to verify). Firmware ≥ 3.0.0.4110 |
| Visitor event while muted | Likely [inf] | Chime silence is a separate path from the push; to verify |
| Mic audio in (D1) | Yes [src] | RTSP `Preview_01_sub`/main or HTTP-FLV: AAC-LC 16 kHz mono (better than the phone loop's 8 kHz) |
| Speaker out (D1) | Yes [src], slow [rpt] | ONVIF RTSP backchannel, G.711 8 kHz (PCMA or PCMU depending on firmware), supported by gortsplib v5 in-process. Users report **2–3 s** delay (Reolink app ~1 s). Baichuan talk (msgs 201/202, IMA ADPCM) is reported near the app's latency |
| Barge-in / full duplex | Doubtful [rpt] | Both directions run, but users hear their own voice echo back; no confirmed echo cancellation. Plan half-duplex turns: ignore the mic while Jarvis speaks plus a tail |
| Live view + talk-back (D25) | Yes | RTSP/FLV video plus the same talk path |
| Pre-recorded phrases | Yes [src] | Quick reply play (cmd 349 / `QuickReplyPlay`); messages are recorded in the app only. Instant fallback for fixed lines ("please leave") |
| Outdoor ring sound | Configurable [src] | `SetAudioCfg.visitorLoudspeaker` |

Gotchas: recent firmware ships with only :9000 open (RTSP :554 etc. must be enabled, by the app or
over Baichuan); a session left open by a crash can block logins for ~1 h, so reuse one login and log out
cleanly; **never downgrade firmware** (brick reports); a 2023 report of the doorbell no
longer ringing after backchannel playback (firmware since changed; must test); a shared
talk channel with the Reolink app (one talker at a time).

Implication: jarvisd needs a small Go Baichuan client (login, event subscribe, chime 609/610,
possibly talk) on top of RTSP via gortsplib. Baichuan covers events and chime, and it may also be
the low-latency talk path. Python reolink_aio is the reference implementation.

## Decisions

- **D1 (2026-11-28): buy a doorbell camera and integrate it (Q1 option a).** No home-built
  outdoor hardware. It has to be part of the existing pipeline, not a separate add-on.
  A visit is a conversation in the live loop, like an inbound SIP call: the camera
  becomes a transport behind the `phone.Call` interface (`internal/modules/cc/phone/provider.go:36`:
  20 ms PCM frames in, paced playback out, barge-in `Flush`, `Done`). VAD, STT, model, TTS,
  barge-in, the recorder, cards and retention are reused rather than built again. Video and faces
  come in on a side channel, alongside the audio. The camera must be chosen for local video, a
  button event and local two-way audio, all verified before purchase. Open point: the loop is
  8 kHz today; door audio may want 16 kHz for STT at a distance.
- **D2 (2026-11-28): the camera keeps its own chime and Jarvis mutes it while screening
  (Q2 option b).** Jarvis has to earn trust first: if jarvisd is down or gets it wrong,
  the bell behaves as it does today. Jarvis owning the chime outright (option a) is a later
  step, once there's a track record. Consequences: the camera must have a local API to mute and
  unmute its chime (a hardware requirement on top of D1); every mute is undone when the visit
  ends, when Jarvis loses the camera and on a timeout, so a crash never leaves the bell
  muted; a press before the mute lands still rings (see Q3).
- **D3 (2026-11-28): mute on approach, speak once they are at the door (Q3 option c).**
  Person detection inside the approach zone mutes the chime at once; it is undone if they
  leave without reaching the door. Jarvis speaks only once the person is at the door: they stop
  in front of the camera, or they press. A recognised face may be greeted while still
  approaching. Requires: camera person detection with zones (or our own detector on the
  stream), with the zone set to the path rather than the sidewalk. How the approach zone and
  "at the door" are set up is a setup-UI question for later. Latency budget: detection → mute
  must be well inside the time it takes to walk the path.
- **D4 (2026-11-28): known = household members plus named guests (Q4 option b).** Guests are
  household-owned records, not accounts: name, optional relationship, face embeddings from a
  few enrolment photos (photos discarded once embedded, as with voiceprints, D34), embedding
  tagged with its model id. Deleting a guest hard-deletes their embeddings. Recognition
  results distinguish member vs guest. Guest consent and the biometric-law check stay open.
- **D5 (2026-11-28): only household admins add, edit and remove guests (Q4b option a).**
  The server enforces it (admin tier on the guest routes), not only the UI. Members can see the
  guest list read-only (assumed, not asked). Any later feature that grants a guest
  something physical (unlock) must be its own admin decision, never inherited from the guest list.
- **D6 (2026-11-28): a recognised guest is greeted, the chime is unmuted, and phones are
  notified (Q4c option c).** Their press rings normally; a push "<name> is at the door" with a
  snapshot goes to household members. A recognised member gets a greeting only: no push, and
  their press rings as today (assumed, not asked). Quiet hours (Q10) may override both.
- **D7 (2026-11-28, corrected same day): every unknown face goes to "Faces you may know"
  (Q5 option b, reshaped by the user).** No repeat-visit threshold and no grouping step. Each
  unknown face Jarvis sees (embedding + face crop, with the visit and its outcome) is listed for
  admins (every member may view it read-only since faces D3, 2026-12-06), who either **save** it (name it → a guest, D4, using the stored embedding) or **ignore**
  it (meaning: Q5b). Faces nobody reviews are deleted after a window (length: Q5c). While stored,
  a return visit is recognised ("you were here Tuesday"). The biometric-law check
  (Not yet known) is a blocker before this ships (replaced by faces D4, 2026-12-06: an admin
  accepts a warning before recognition turns on).
- **D8 (2026-11-28): "ignore" deletes the face (Q5b option a), and the page groups the same
  face.** Ignore deletes the embeddings and crops at once; if the person returns they are a new
  stranger and are listed again. The page groups the same unknown face across its visits, for
  example several trips to the porch in one day, into one entry with its visit times; this is
  how the list is displayed, and a single visit is enough to be listed. Save on a group promotes
  all its embeddings to the new guest; ignore on a group deletes all of them. Grouping is a
  similarity match among stored unknown faces; a wrong merge must be splittable or at least
  harmless (open: how a mixed group is handled).
- **D9 (2026-11-28): unreviewed unknown faces are deleted after a household setting, default
  30 days (Q5c).** The sweep runs on the existing scheduler; shortening the setting deletes
  faces older than the new window at the next sweep. Assumed, not asked: admins change it (like
  the guest list, D5); bounds are settled at build time.
- **D10 (2026-11-28): no automated-assistant disclosure at the door (Q6 option c).** The user
  expects it to be obvious that it's a machine. Assumed, not asked: if a visitor asks whether
  they are talking to a person, Jarvis says it is an automated assistant. The prompt never
  lets it claim to be human. Whether recording is announced is Q12.
- **D11 (2026-11-28): the model picks a category, and code picks the action (Q7 option b).**
  Proposed list: sales/solicitation, political canvassing, religious canvassing,
  charity/survey, delivery, service visit, neighbor/personal, emergency, other. The model's job
  is to name the visit; the action per category is code (Q7b). The receptionist's injection
  guard text (`phone/live/inbound.go:138`) applies at the door too: claims of authority or
  urgency are classified, never obeyed. Visit summaries and eval reports are per category.
- **D12 (2026-11-28): household admins can change the action per category (Q7b option b).**
  Actions: **leave** (ask them to go; chime stays muted; summary only), **message** (take a
  message; chime stays muted; push the message), **ring** (unmute; push, as D6). Defaults:
  sales, political, religious, charity/survey → leave; delivery → message ("leave it by the
  door") + push, signature delivery per Q8; service visit, neighbor/personal → ring;
  emergency → the emergency action, locked (D23); other → message (unsure: Q7c).
- **D13 (2026-11-28): when still unsure, take a message (Q7c option a).** After asking the
  reason at most twice (as the receptionist does), an unclear visit gets the message action: chime
  stays muted, "I'll let them know you stopped by", push with transcript and snapshot.
- **D14 (2026-11-28): a returning visitor whose last visit ended in "leave" is turned away
  at once (Q5d option b).** Applies while their face is stored (D9 window). Jarvis says they
  were here before and the household isn't interested, and still listens to the reply: an
  emergency, or a clearly new reason whose category isn't "leave", is classified normally.
  Saving or ignoring the face on Faces you may know clears it.
- **D15 (2026-11-28): expected visitors are explicit expectations (Q8 option c); calendars
  may feed them later (option b).** A member says "I'm expecting the internet installer this
  afternoon" (voice tool) or adds one in the app: a short description plus a time window. A
  visitor who matches it during the window rings regardless of category; the expectation
  expires at the window's end. Assumed, not asked: any member can create one (it only lets a
  ring through, and it expires). Calendar import is a later source for the same records.
- **D16 (2026-11-28): signature delivery is its own category, default ring (Q8b option a).**
  Admin-editable like the rest of D12; the push says "Delivery needing a signature" with a
  snapshot.
- **D17 (2026-11-28; ring part replaced by D23): an emergency sends an urgent push and tells the
  visitor to call 911 (Q8c option a).** Wording like "I'm getting someone right now. If anyone is hurt or in
  danger, please call 911." Jarvis never implies help is on its way and never calls 911
  itself. Whether emergencies bypass quiet hours is carried into Q10 (asked, not yet answered).
- **D18 (2026-11-28): the chime is unmuted once the conversation is over and the approach zone
  has had no person in it for N seconds (Q9 option c).** N is a household setting, default 60 s.
  Someone new approaching starts a new visit. The max-mute cap (Q15) is the backstop.
- **D19 (2026-11-28, raised by the user): the door conversation has no household tools.** A
  visitor must never be able to unlock the door, control a device or reach anything else in
  the house. The door follows the receptionist's pattern (`InboundTools`,
  `phone/live/inbound.go:18`, pinned by `TestInboundToolsAreExactlyTakeMessageHangUpAndTransfer`):
  a closed list of door tokens (classify, take message, end visit) that its own parser acts on,
  pinned by a test. It is never routed through the conversation/tool router, so
  `control_device`, routines, memory, calls etc. are not offered and cannot be named.
  Mute/unmute, rings and pushes are done by code from the classification, never by the model.
  Door audio never feeds the wake word or voice-command pipeline ("Hey Jarvis, unlock the
  door" through the doorbell mic does nothing). Recognising a member's face (or voice) at the
  door grants no command authority: a photo can fool a camera. Unlocking from the door, if it
  ever exists, is a separate admin-decided feature outside this conversation (see D5).
- **D20 (2026-11-28): a visitor who won't leave is asked once more, then warned (Q9b, the
  user's version).** Step 1: the request to leave is repeated once, more firmly. Step 2: if they
  stay or keep pressing, Jarvis warns them that their face has been recorded and that the
  police will be contacted if they don't leave. The warning must be true when spoken: the face
  crop really is stored (D7), and the police step really exists (Q9c). The bell never rings
  during this. Step 3, contacting the police, is Q9c.
- **D21 (2026-11-28): the household calls the police, not Jarvis (Q9c option b).** If the
  visitor is still there after the warning, an urgent push goes to members ("Someone has
  refused to leave for N min after being warned", snapshot, transcript) with a **Call police**
  button: the member's phone dials the household's configured non-emergency number. An
  automatic call is possible later, only as a separate admin-enabled step once there's a
  track record. Open: if no non-emergency number is configured, the warning cannot mention
  police (D20's truth rule); the setup UI should ask for one.
- **D22 (2026-11-28): during quiet hours, ring becomes push-only (Q10 option a), with an
  optional soft announcement (option b).** The chime stays muted for everyone, guests
  included; phones get the usual push; Jarvis tells the visitor "someone will be right with
  you" instead of "go ahead and ring". Optionally, admins pick indoor nodes that announce the
  visitor at low volume during quiet hours.
- **D23 (2026-11-28, Q10b, the user's version): an emergency never rings the chime, at any
  hour.** It always sends the urgent push (snapshot, what they said) and plays "An emergency
  has been detected at the front door" on the household's indoor nodes, quiet hours or not.
  Reason: a chime that an "emergency" claim can trigger would be abused. Replaces the ring in
  D12 and D17; the visitor is still told to call 911 (D17). Assumed, not asked: every indoor
  node plays it, at its normal volume; picking nodes is a setup detail for later.
- **D24 (2026-11-28): quiet hours come from a schedule and a toggle (Q10c option c).** Admins
  set a weekly schedule (nights). Any member can toggle by voice on any node or in the app
  ("Jarvis, the baby's asleep" / "he's up"); a toggle turns itself off after 4 hours (fixed).
  Quiet hours are on while either is on.
- **D25 (2026-11-28): live view and talk-back in the Jarvis app, with take over (Q11 option c).**
  A member can watch a visit live from the push, and talk over Jarvis; taking over makes
  Jarvis say "one moment", stop speaking, end its conversation and unmute the chime. This
  brings camera streaming back into jarvisd (deferred by D29 in `07-smart-home.md`). Existing
  work to start from: the mobile app's `CameraViewScreen` / `cameraApi.ts` / `CameraControl`
  (HLS via the legacy CC go2rtc routes, `jarvis-node-mobile` d7bf0ca). HLS lag (seconds) is
  fine for watching but not for a conversation, so talk-back likely needs WebRTC with
  two-way audio (go2rtc supports it; to verify with the chosen camera).
- **D26 (2026-11-28): a visit keeps its transcript, a snapshot and the face crop only, for the
  first pass (Q12 option a).** No audio or video recording by Jarvis; the camera's own
  SD card/NVR is the video record. Revisit after the first pass.
- **D27 (2026-11-28): visit transcripts and snapshots follow the phone retention pattern
  (Q12b option a).** After the window the sweep deletes them and keeps the visit row: time,
  category, outcome and the one-line summary. The window is D9's setting (default 30 days), so
  faces, transcripts and snapshots expire together (recommended with the option, not objected to).
  Saved guests are unaffected.
- **D28 (2026-11-28): a sign by the door, nothing spoken (Q12c option b).** "Video and audio
  recording in use", or similar; the setup guide says to put one up. Whether that is enough notice for
  storing faces where the household lives is part of the legal check (D7 blocker).
- **D29 (2026-11-28): three rollout modes, Watch → Talk → Screen (Q14 option a).** Watch:
  detect, recognise and log would-be mutes against real presses; no speech, no mute. Talk: full
  conversation and classification, never mutes, the chime rings as today, the summary names
  the skipped action. Screen: everything in this spec. An admin moves modes by hand on the door
  page; nothing moves up automatically.
- **D30 (2026-11-28, the user): the whole feature is beta, off by default.** jarvisd has no
  beta-flag system; this follows the phone pattern (`phone_calls.enabled`, off until a
  household turns it on): a household `door.enabled` setting, default off, turned on by
  admins, with the door page and its settings labelled Beta. Off means no camera connection,
  no face processing and no mute calls at all.
- **D31 (2026-11-28): the chime is restored after at most 10 minutes muted (Q15 option a),
  a household setting.** On hitting the cap, the chime is unmuted and a push says "Door chime
  restored after N min". Hardware preference: the camera's own timed mute (do-not-disturb
  for N minutes), so the chime comes back even if jarvisd is down; a jarvisd timer is the
  fallback for cameras without one. Note: a cap shorter than the refusal flow (D20–D21) can
  unmute while a refusing visitor is still there; the user chose that.
- **D32 (2026-11-28): no numeric acceptance bar (Q13).** The user judges readiness by testing
  it at their own door, moving through the D29 modes by feel. The generated-variant eval (real
  TTS → doorstep noise → real STT, seller pitches and legitimate visits, per-category failure
  rates) is still built and run as information for each mode change and model change, not as a
  gate (assumed, not asked; follows the phone lesson that happy-path scenarios hide failures).

## Question queue

Asked one at a time, in this order. Each answer is recorded under Decisions.

- ~~Q1 — Hardware shape~~ → D1
- ~~Q2 — Who owns the chime~~ → D2. Was: the doorbell's own chime is silenced and Jarvis rings indoor
  speakers / a relay, or Jarvis silences the existing chime only while screening.
- ~~Q3 — When the chime is muted~~ → D3. Was: on approach, or only after the button is pressed.
- ~~Q4 — Who can be enrolled as "known"~~ → D4
- ~~Q4b — Who may add and remove guests~~ → D5
- ~~Q4c — After a known guest is greeted~~ → D6
- ~~Q5 — Unknown faces~~ → D7
- ~~Q5b — What "ignore" means~~ → D8
- ~~Q5c — How long unreviewed unknown faces are kept~~ → D9
- ~~Q6 — Disclosure at the door~~ → D10. Was ("I'm Jarvis, an automated assistant…"), like the phone disclosure.
- ~~Q7 — How visitors are classified~~ → D11. Was: model judgement only, or the model picks from a fixed category list.
- ~~Q7b — Which action~~ → D12. Was each category gets, and whether households can change it.
- ~~Q7c — What Jarvis does when it is unsure~~ → D13
- ~~Q5d — A returning visitor who was asked to leave~~ → D14. Was: screen them again, or turn them away at once. (Replaces the
  "don't engage" mark idea: D7 already recognises returns within the window.)
- ~~Q8 — Expected visitors~~ → D15. Was: how a visitor the household is expecting gets through.
- ~~Q8b — Signature deliveries~~ → D16. Was: ring, or ask them to leave a slip.
- ~~Q8c — What Jarvis does in an emergency~~ → D17. Was: what counts as an emergency, and what Jarvis says (ring + tell them to call 911?).
- ~~Q9 — When the chime is unmuted~~ → D18
- ~~Q9b — A visitor who won't leave or keeps pressing~~ → D20
- ~~Q9c — Who contacts the police~~ → D21. Was: Jarvis calls automatically, or the household is pushed a one-tap call.
- ~~Q10 — What changes during quiet hours~~ → D22
- ~~Q10b — Do emergencies~~ → D23. Was: (D17) bypass quiet hours.
- ~~Q10c — How quiet hours are set~~ → D24. Was: a schedule, a voice/app toggle ("the baby's asleep"), or both.
- ~~Q11 — Live view~~ → D25. Was: can a member watch and talk over Jarvis from their phone mid-visit.
- ~~Q12 — What a visit keeps~~ → D26. Was: transcript and snapshot only, or audio/video recordings too.
- ~~Q12b — How long visit records~~ → D27. Was: are kept (phone retention decision as the model).
- ~~Q12c — Whether recording is announced~~ → D28. Was: whether recording is announced to visitors (two-party audio consent where it applies).
- ~~Q13 — Acceptance bar~~ → D32. Was: test plan: recorded doorstep scenarios with real STT, generated variants of seller
  pitches and legitimate visits, per-dimension failure rates.
- ~~Q14 — Rollout modes~~ → D29, D30. Was: shadow mode first: Jarvis watches and classifies but never mutes or speaks, and the
  household reviews what it would have done, before it is allowed to act.
- ~~Q15 — Max mute~~ → D31. Was: a cap after which the chime is restored even if the visitor is still there.
