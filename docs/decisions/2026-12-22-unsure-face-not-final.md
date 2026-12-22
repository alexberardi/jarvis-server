# An unsure face at the door is not final: the nameless greeting waits for the later faces

- **Date:** 2026-12-22, asked for by the user (loop item #18).
- **Changes:** the timing of the nameless greeting in
  [2026-12-07-light-aware-faces](2026-12-07-light-aware-faces.md) and of the nameless alert in
  [2026-12-12-unsure-face-alerts](2026-12-12-unsure-face-alerts.md).

A member's first face at the door matched them at 0.41 (unsure), so they were greeted without a
name and the track was never matched again; 11 s later the visit's best faces matched them at
0.76. Since Dec 12, 24 of 85 unsure door decisions would have named the person from later faces.

1. An unsure match no longer ends a track: it keeps being matched as faces arrive.
2. The nameless greeting (and the nameless `doorbell.stranger`) waits until the track has
   `faceSamples` (3) faces or 2 s (`unsureWait`) have passed since its first face, whichever
   comes first, and goes out only if the track is still unsure then.
3. A track named at any point in the session takes the named path (`doorbell.face`, the greeting
   by name, the outdoor chime, recognised). If it was already greeted without a name, it is not
   greeted again: only the signal goes out.
4. A track greeted without a name that later scores as unknown stays out of door visits, as
   before. Unchanged: the 0.50 naming floor, the stranger path, the backoffs, light-aware matching.

Someone who leaves within 2 s with fewer than 3 faces is not greeted at all; that is accepted.
