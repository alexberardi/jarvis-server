# Light-aware face matching, with an ambiguity guard

- **Date:** 2026-12-07, decided by the user after the 21:01 walk-up at the doorbell.

At 21:01 the user walked up to the Reolink doorbell, in infrared, and was greeted as "Nana", a
guest saved that evening from one face the same doorbell captured in the dark. The user's face
scored 0.46 against Nana's; Nana's face scores only 0.31 against the user's enrolment, so it
isn't the user. The user's enrolment is phone photos and daylight door faces, with no night
faces, and two infrared pictures from the same camera look alike even when the people don't.
So ([faces](../cc/faces.md)):

1. **Every face is tagged with its light, `day` or `night`.** Night is the doorbell's infrared:
   a grey face crop, mean |R−G|+|G−B| below `faces.NightColour` (4). Enrolment photos are day.
   Existing faces (cc migration 20261208021443): faces without a crop (members') are day;
   guests' and strangers' faces get their crop's light when jarvisd starts, or day without a
   readable crop.
2. **Naming at the door.** Each person's best similarity is computed as before. A member or
   guest is named only if (a) they have at least one face in the visit's light, and (b) they
   clearly win: no other member or guest also clears `faces.SameFace` within **0.08**
   (`faceMargin`) of them. Otherwise the visit is **unsure**. Strangers' groups don't count
   against the margin: a member or guest still beats a group (`faces.Better`).
3. **Unsure visits:** a greeting without a name from the same greeting code ("Good evening,
   welcome.", not written by the model); **no `doorbell.face`**, so routines such as unlock
   never fire on a guess; **no learning**. The face lands in People you may know as **"Who was
   this?"** with its closest guesses (up to 3 members and guests clearing the cutoff, stored with
   the sighting), e.g. "Nana or Alex?". **That's me**, **This is…** and **Save as guest**
   resolve it, and the face keeps its light, so one tap gives a member their first night face.
   With People you may know off, an unsure face isn't kept (as for strangers).
4. **Learning** (≥ 0.45, cap 12, embeddings only; [decision](2026-12-07-learn-faces-at-door.md))
   applies only to named matches. A learned face keeps its light.
5. **Logging:** every match logs its verdict (named, unsure, stranger, none), the visit's light,
   and the winner and runner-up (kind, similarity, whether they have a face in that light).

Rule 2 names the guest when the member scores more than 0.08 below them: the 21:01 visit is
unsure only if the user's face cleared the cutoff within the margin of Nana's 0.46 against their
own day faces. Getting night faces into members' enrolments (rule 3) is what closes that gap.

**Added the same evening (the user):** any member or guest within the margin of the best makes a
visit unsure, even under the match threshold; and a person with fewer than 3 faces in the visit's
light is named only at 0.50 or more (thin evidence: Nana's one night face matched the user at
0.46). Assigning an unsure entry adds the face; forgetting it deletes only that entry.
