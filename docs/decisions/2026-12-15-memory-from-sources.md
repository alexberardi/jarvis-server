# Memory from sources (G8)

- **Date:** 2026-12-15 (user). In progress: questions are answered one at a time.

Design questions for [ALWAYS-ON.md G8](../autonomy/ALWAYS-ON.md): the check-in saving a memory
from what it read.

1. **Saved quietly.** When the check-in reads something worth remembering ("Sam's pickup moves
   to 3:15 on Fridays"), it saves the memory on its own, visible and deletable on the Memories
   page, with no question and no notice. Chosen over asking first (a tap per memory) and saving
   with a line in the brief. Known cost: text planted in an email or a connector's answer can
   become a memory and stay in later conversations until it is deleted, so the build must
   treat these memories as information, never instructions, and show where each came from.
