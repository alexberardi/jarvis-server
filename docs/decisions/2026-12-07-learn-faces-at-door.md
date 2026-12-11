# Learn members' faces at the door

- **Date:** 2026-12-07, decided by the user after the dusk walk-up at the doorbell.

Members enrol from phone photos, which don't cover the doorbell's angle and light: at dusk the
user's face scored only 0.37 against the 0.363 cutoff (`faces.SameFace`) and took 8.5 s to match,
while claiming a midday doorbell face ("That's me") improved later midday matches. So Jarvis
learns members' faces at the door ([faces](../cc/faces.md)):

- **When:** (0.55 since [2026-12-10-one-naming-floor](2026-12-10-one-naming-floor.md)) a member matched at a porch camera with similarity **≥ 0.45**, well clear of the
  cutoff, so a near-miss stranger isn't learned.
- **What:** that visit's face that matched them best, as an **embedding only**, added to the
  member's faces as a *learned* face. No photo or crop is kept, as for members' faces already
  (door D4).
- **Cap:** at most **12 learned faces per member and face model**. At the cap the oldest learned
  face is replaced, so the faces follow lighting and seasons. Enrolled, claimed and admin-added
  faces are never replaced by learning.
- **Seeing and undoing:** "Your face" shows how many faces were learned at the door, with
  **Forget learned faces**, which deletes only those, never the member's own enrolment, the faces
  they claimed or those an admin added.
- **A per-member switch** (per household), on by default, turns learning off for that member.
  Turning it off keeps the faces already learned; Forget removes them.
- **Guests are never learned automatically**, and nothing is learned while the household's
  facial recognition is off.
