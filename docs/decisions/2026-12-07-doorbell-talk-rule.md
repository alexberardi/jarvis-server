# The Reolink doorbell talks only on a lone, recent connection; no ready stream

- **Date:** 2026-12-07, decided by the user after nine walk-ups at their Reolink D340W doorbell.
  Supersedes [2026-12-07-camera-stream-ready](2026-12-07-camera-stream-ready.md).

**The rule, as observed:** the doorbell plays talk audio (the ONVIF backchannel) only on a
connection that is the only one open to it and was opened recently. Greetings were heard on a
porch session's own stream 3, 19 and 45 s old with nothing else connected; nothing was heard on
a stream held open for 77 s or 2 min, nor on a second connection while another (even a
video-only one) was open, though the camera accepted every packet each time. The exact age limit
is unknown. The doorbell's microphone can't confirm playback (its loudness drops within seconds
of every connection, sound or not), so this was established by ear.

**Decision:** the "Keep the stream ready" setting is withdrawn: a stream held all day breaks
greetings and Talk on this camera. Its migration stays (unused column) because a dev install
applied it. Greetings talk on the porch session's own stream. Speed comes from detection instead:
face samples are collected from a person's first detection, and matched and greeted only once
the track is confirmed (the user's refinement, keeping the guard against one-frame false people).
