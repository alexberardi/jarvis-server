# A push toggle on every signal, and "someone I don't know is at the front door"

- **Date:** 2026-12-08, asked for by the user; the defaults below were stated to them when the
  work started.

The user wanted a signal for an unknown person at the door and a way to be told about any signal
without writing an instruction ("it should probably just be a toggle for all signals").

1. **`doorbell.stranger`** ("Someone I don't know is at the front door") is raised once per
   person per porch session when a confirmed person's face, over `faceSamples` good looks,
   matches no member or guest: the same moment a door visit would start, in every door mode.
   It is not raised for an unsure match (most often a member or guest in poor light), for
   someone with a person who was recognised, or without the known faces.
2. **"Send me a push notification"** is a per-signal switch (`push` in the rule), on its own or
   beside an instruction. A rule with a push and no instruction is a rule.
3. **Who gets the push:** the person the signal is about for personal signals (presence, an
   appointment); every member for household ones (a porch camera, an appliance), like the
   doorbell ring's push. A doorbell push carries the camera's picture.
