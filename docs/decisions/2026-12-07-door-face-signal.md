# Recognised faces: a doorbell.face signal, a greeting, and saving a face to a member

- **Date:** 2026-12-07, decided by the user after the daylight and stranger walk-ups at the
  doorbell.

1. **A recognised face is broadcast like any other signal (supersedes "never unlocks anything"
   in the `arrivals` row of [porch-map](../cc/porch-map.md) and the "ask first" line on unlocking
   in [faces](../cc/faces.md#boundaries)).** Jarvis only reports who it saw; what a routine does
   with it, unlocking included, is the household's choice. The routine editor states the caveat
   where a lock action is picked for this trigger: a doorbell camera can be fooled by a photo of
   the person. The door conversation itself still has no household tools (door D19), and a guest
   is still granted nothing physical by default (door D5): a routine has to say so.
2. **The signal is `doorbell.face`, named after the kind of device.** A later camera of another
   kind gets its own name (for example a kiosk mode in the mobile app, `kiosk.face`), so a routine
   about the front door is never fired by another camera. It is per person: the member or guest,
   the camera, and the similarity. It fires once per visit (porch session), with no backoff, so
   "when I arrive" still runs when someone goes out and comes back. Unknown faces don't send it.
   It is separate from `presence.seen`, so existing "I arrive home" routines don't also fire twice
   (phone location, then face).
3. **Greeting: both at once.** The house's speaker nodes announce "[name] is at the front door"
   and the doorbell says "Hello [name]" through its talk-back. Per person, a 15-minute backoff
   on both, so someone staying on the porch isn't announced again and again. Never for unknown
   faces.
4. **People you may know gains "This is [member]".** Admins may save a face to any member; each
   member may save a face as themselves ("This is me"). Guests stay admin-only (door D5). A wrong
   save makes that face the member from then on, so the member is told on their phone and can
   remove it.
