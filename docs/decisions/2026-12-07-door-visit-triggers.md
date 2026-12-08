# What starts a door visit, and who talks at the door

- **Date:** 2026-12-07, chosen while building door screener slice 1b (the user reviews it with
  the PR, held for review).

Door screener slice 1b ([plan](../cc/door-screener-plan.md), [spec](../cc/door-screener.md)
D29) starts a conversation from the porch session. The choices:

1. **Triggers.** In `talk` (and, until slice 2 adds actions, `screen`) mode a visit starts for a
   **ring**, or for a confirmed person whose face matches **no member or guest** (a stranger's
   group, or nothing) once the visit has a full set of faces (`faceSamples`, 3): one poor frame
   of a member must not start a conversation. Without face recognition only a ring starts one.
   `watch` logs "would have talked to the visitor"; `off` does nothing.
2. **An unsure match gets the nameless greeting, not a conversation.** Unsure means the face is
   like a member or guest (2026-12-07-light-aware-faces), most often one of them in poor light.
   Asking a member at their own door what brings them by is worse than welcoming a stranger who
   looks like one, and a stranger who rings still gets a conversation.
3. **One talker.** A greeting and a visit never overlap: no visit starts while a greeting is
   being written or played, and a member recognised during a visit gets their `doorbell.face`
   but no greeting. Once anyone was greeted, the session starts no visit from faces (whoever came
   with them is not questioned); a ring is still answered.
4. **One visit per person per session.** A visit belongs to the people it was started for (a
   ring: the people in sight; a ring before anyone was tracked: the first unknown face seen
   during it); it ends when one of them leaves, when the stream ends, or with the session, and a
   person who had one gets no other, even by ringing again. A session does not close for
   quiet while a visit runs (events stop while the watch steps aside).
5. **The talk rule.** The visit runs on the porch session's own stream
   ([talk rule](2026-12-07-doorbell-talk-rule-revised.md)); it never opens a connection.
