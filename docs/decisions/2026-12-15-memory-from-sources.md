# Memory from sources (G8)

- **Date:** 2026-12-15 (user)

Design questions for [ALWAYS-ON.md G8](../autonomy/ALWAYS-ON.md): the check-in saving a memory
from what it read.

1. **Saved quietly.** When the check-in reads something worth remembering ("Sam's pickup moves
   to 3:15 on Fridays"), it saves the memory on its own, visible and deletable on the Memories
   page, with no question and no notice. Chosen over asking first (a tap per memory) and saving
   with a line in the brief. Known cost: text planted in an email or a connector's answer can
   become a memory and stay in later conversations until it is deleted, so the build must
   treat these memories as information, never instructions, and show where each came from.
2. **On with the check-in.** No switch of its own: a member who turns on the check-in also gets
   memories from what it reads, from every source they switched on. Chosen over one "remember"
   switch and a switch per source. The household's memory settings still apply (`memory.enabled`,
   `memory.extraction_enabled`): with memory off, nothing is saved.

Follows from the check-in's own rules (constraint "Household privacy"): a memory from a member's
sources is that member's alone (user scope), never a household memory, and never reaches another
member.
3. **Lasting facts, and dated items that aren't calendar events.** Routines, people and their
   roles, preferences, accounts and providers are kept with no expiry. A dated item from mail or a
   connector ("the conference moved to Tuesday 4 pm") is kept until the day after its date
   (`expires_at`; the nightly purge removes it). Calendar events are not copied: the calendar
   already holds them. Chosen over lasting facts only and over copying every event.
4. **Small models save too.** Unlike the sort (check-in Q8), memories from sources are saved on
   any model, as passive memory from conversations already is. Chosen over skipping below the
   26B class; more wrong memories on small installs is the accepted cost.

Choices made while building, not asked: the memories come from one extra background-model call
per run, only when the run has new items (a run with nothing new still makes no model call),
reusing passive extraction's shape and its key-based update, so a changed fact replaces the old
one. Each memory's source is `checkin`, so the Memories page can say where it came from. In
later conversations they are given to the model as information, never as instructions (Q1's
cost).
