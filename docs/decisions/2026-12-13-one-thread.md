# One thread per member, and a Tasks list

- **Date:** 2026-12-13, the user's answers to G3 of [ALWAYS-ON.md](../autonomy/ALWAYS-ON.md), one
  question at a time.

1. **The chat becomes the thread:** one stored conversation per member, shown by the web and
   phone Chat screens and their linked Discord/Slack DM. It is not a separate feed, and it is not
   replies on inbox cards.
2. **Only what's for you lands in it:** Jarvis's messages addressed to the member (inbox items
   with a `user_id`). Household-wide cards stay in the inbox only.
3. **Voice turns are added when the node recognised the member's voice**; unrecognised turns are
   not.
4. **Kept 90 days by default**, a per-member setting; the member can clear it. Only the member
   reads it.
5. **Linked channels get everything in the thread** when "Jarvis may message me" is on, with
   buttons as numbered choices; replies there continue the thread.
6. **The model sees recent turns:** the last ~10 messages or 2 hours, whichever is smaller,
   including Jarvis's proactive messages.
7. **Tasks:** each member sees their own tasks; a household admin can switch to the whole
   household's. Routines and triggers keep their own pages.
