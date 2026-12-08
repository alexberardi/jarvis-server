# Door screener: build plan

Status: **draft for the user's approval** (2026-12-07). Decisions D1–D32 are in
[door-screener.md](door-screener.md); this file only orders the work. Hardware is now known: the
user's Reolink D340W (Wi-Fi), with porch feed, faces, greetings and `doorbell.face` already on
main.

## Reuse from the phone (the receptionist pattern, as the spec intended)

The phone service runs any `phone.Call` (`internal/modules/cc/phone/provider.go`) through the
receptionist's loop: VAD, barge-in, STT → model → TTS turns, the text-token protocol
(`live/tokens.go`), the spoken-output guard (`live/guard.go`), the idle hang-up, the after-call
summary card and retention. The door is that loop with:

| Piece | Phone | Door |
| --- | --- | --- |
| Transport | Twilio/SIP RTP | **`doorCall`**: the doorbell's mic (AAC 16 kHz in the RTSP stream → ffmpeg → 8 kHz frames) and its speaker (`camera.Live.Speak`, mu-law, paced) |
| Prompt | `BuildInboundSystemPrompt` | a door prompt built the same way: household, quiet hours, expected visitors, categories |
| Tokens | take message, transfer, hang up | a **closed door list** (D19): `[CATEGORY: …]`, `[MESSAGE: …]`, `[END]`; no household tools, ever |
| Outcome | message card | visit card: snapshot, transcript, category, message (D26) |

Code picks the action from the category (D11, D12), not the model.

## Slices (each its own PR; each verified on the doorbell before the next)

1. **`doorCall` transport + Talk mode, no actions.** An unknown visitor (no face match, or a ring)
   is asked what they're there for, a message is taken, the household gets the visit card.
   Classification is logged only. Mode setting `door.mode` = off | watch | talk | screen, beta,
   off by default (D29, D30).
2. **Categories and actions (Screen mode).** The model's category → the household's action per
   category (D11–D13, D16): ring, push only, ask to leave, take a message. Admin-editable actions.
3. **The chime.** Mute on approach, unmute after (D2, D3, D18), cap 10 min (D31), quiet hours
   (D22, D24) via the SDK's chime mute (IJarvisCamera, SDK 0.22).
4. **Edge cases.** Expected visitors (D15), returning sellers (D14), emergencies never ring (D17,
   D23), a visitor who won't leave (D20), police is the household's call (D21).
5. **Live view takeover** (D25): a member talking in the app ends Jarvis's turn.

Watch mode (D29: classify and log what it would have done, never speak) falls out of slice 1–2
with `door.mode = watch`.

## Risks to settle in slice 1

- **The talk rule** (2026-12-07-doorbell-talk-rule): the doorbell plays talk audio only on a lone,
  recently opened connection. A conversation may last minutes. Unknown: does the speaker die at
  ~1 min *age*, or only after the channel sits *idle*? Slice 1 starts with a measured test: a
  2-minute conversation with replies every ~15 s, heard by the user, with the user's go-ahead for
  sound. If age kills it, the fix is a mid-conversation handover (reconnect between turns while
  the visitor talks) — decided then, not guessed now.
- **The doorbell's mic:** its level drops sharply a second or two into every connection (noise
  suppression, seen 2026-12-07). Real STT on recorded doorstep speech in slice 1, before any
  walk-up conversation.
- **Echo/half-duplex:** the doorbell may mute its mic while its speaker plays; barge-in may then
  not work at the door. Measured in slice 1.

## Testing (D32: judged by the user, by feel; the memory "realistic call tests")

- Unit and loop tests on a fake door call (the phone's fakes), golden prompts.
- Generated doorstep variants (sellers, deliveries, neighbours, an emergency) through real STT on
  synthetic speech, before the user tests at the door.
- Each real-door test with a checklist and a prediction, never back-to-back guessing.

## Not in this plan

Faces/greetings (done), continuous watch (separate spec, building), street speed, packages.
