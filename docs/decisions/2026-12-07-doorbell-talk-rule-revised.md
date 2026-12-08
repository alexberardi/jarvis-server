# The doorbell talk rule, revised: a long-held connection is the common factor

- **Date:** 2026-12-07 (evening), from a measured 2-minute test at the user's Reolink D340W.
  Corrects [2026-12-07-doorbell-talk-rule](2026-12-07-doorbell-talk-rule.md); its decisions
  (no "keep the stream ready", greetings on the session's own stream) stand.

**Test:** one fresh connection spoke a numbered phrase every 20 s for 2 min while the user stood
at the door; the user's own presence opened a porch session, so **two connections were open
the whole time**. The user heard all seven phrases (the last at 2:03), and the doorbell's mic
recorded each of them (it hears its own speaker) and the user's answers, which transcribed well.

**So the earlier rule was wrong in one part:** a second connection does not by itself silence
talk, and a connection over a minute old keeps talking when it talks every 20 s. What every
silent greeting today had in common was a connection **held open for minutes** by the ready
keeper (with or without the speaker); no success had one. The exact cause is not known.
Continuous watch (docs/cc/porch-watch.md) closes its watching connection before talking on a
fresh one, which is safe under either reading.

**Also learned:** the doorbell's mic picks up its own speaker, so a door conversation must ignore
its input while Jarvis speaks (half-duplex), and speech-to-text can merge the echo with an answer.
