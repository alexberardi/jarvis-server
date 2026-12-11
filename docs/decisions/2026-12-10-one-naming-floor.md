# A face is named only at 0.50 or more, day and night

- **Date:** 2026-12-10, decided by the user ("a false positive on facial recognition is worse
  than no detection at all"). Supersedes [2026-12-09-night-naming-floor](2026-12-09-night-naming-floor.md),
  which applied the floor only at night or with few faces.

By day a relative of a member, not enrolled, matched that member at 0.38 a minute into a door
visit; the visit ended ("someone was recognised") mid-conversation. Earlier that morning another
daytime match at 0.40 ended a visit the same way. Every wrong match seen so far scored 0.38 to
0.46; the member's own scored 0.49 to 0.63. SFace's cutoff (0.363) cannot separate them.

**Decision:**

- A member or guest is named only at `nameFloor` (0.50) or more, in any light and however many
  faces they have, still with the 0.08 lead over everyone else. Below it they are unsure: the
  nameless greeting, a screened press, and a visit that goes on.
- Members' faces are learned at the door only at 0.55 or more (was 0.45,
  [2026-12-07-learn-faces-at-door](2026-12-07-learn-faces-at-door.md)), so a look-alike's face
  is not added to the member's.
- A miss costs a second or two (a better frame usually clears the floor) or the stranger flow;
  a wrong name unmutes the doorbell, skips screening and cuts a visitor off.

A stronger face model is the lasting fix; candidates are being compared on the household's own
faces before any switch.
