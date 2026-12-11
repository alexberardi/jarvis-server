# The doorbell's speaker connects only while Jarvis talks

- **Date:** 2026-12-09, from a probe at the user's Reolink D340W: jarvisd stopped, one test
  connection held in each state while the user pressed the button.
  Refines [2026-12-07-doorbell-talk-rule-revised](2026-12-07-doorbell-talk-rule-revised.md).

**Observed:**

| Open at the press | Outdoor chime | Talk audio |
| --- | --- | --- |
| nothing | rang | — |
| a video-only connection (the porch watch) | rang | — |
| a connection with the ONVIF backchannel set up, idle | silent | — |
| a backchannel connection that had just played audio | silent | played before the press |
| the same backchannel connection, after the press | — | played |
| a new backchannel connection, opened after the press | rang | played |

The indoor chime is not affected. So any connection with the backchannel set up silences
the outdoor chime, and a press does not stop talk audio. Earlier notes said talk stops after a
press; that was wrong. What silenced the visitor's question on 2026-12-09 is not known.

**How long to keep it open:** closing the connection drops what the doorbell hasn't played
yet. A pattern of six beeps ending 0.55 s before its last packet was heard in full when the
connection closed 1.5 s or 2 s after that packet, lost its last beep at 1 s, and lost three
at once. The doorbell plays about 1.6-2.0 s behind what it is sent.

**Decision:** a stream's own connection never sets up the backchannel. The speaker
(`camera/speaker.go`) dials a connection of its own on the first packet and hangs it up
`talkIdle` (2 s) after the last one. A press while Jarvis speaks, or within those 2 s, still
loses the outdoor chime. The greeting no longer pre-wakes the speaker when a session opens, so
it pays the 600 ms lead-in again. Hanging up the session after a greeting by name, and
reopening the stream on a ring, are not needed and were never shipped.

**A stranger's press is silent outdoors (the user, 2026-12-09):** a porch session that would
answer a press (talk or screen mode) opens the talk connection when it starts and holds it, so
the outdoor chime stays quiet while Jarvis answers. Someone recognised by name releases it, so
a member's press rings as usual. A press before the session opens still rings outdoors.
At the door (18:30) the question sent on that held connection was not heard: a connection
open through a press plays nothing afterwards (as on 2026-12-07; the 14:30 probe's held
connection had carried audio before the press). So every press replaces an open talk
connection with a fresh one, re-dialled at once while a session or call holds it (`Live.Rang`).
