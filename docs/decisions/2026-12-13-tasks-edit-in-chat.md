# Tasks: Edit opens Chat, and Jarvis makes the change

- **Date:** 2026-12-13, the user's answer to how the Tasks page's Edit works (G3 of
  [ALWAYS-ON.md](../autonomy/ALWAYS-ON.md), slice 4), and "prove that actually works with tests".

1. **Edit opens Chat with a message naming the task**, for example
   `Change my scheduled errand "Look up coffee bean deals" (every Monday at 9:00 AM, id sch_…): `.
   The member types the change after it and sends it; Jarvis makes it with its tools. There are
   no per-kind edit forms.
2. **Two tools do the change, each by the task's exact id:**
   - `change_scheduled_errand`: a new time (an existing repeat keeps repeating at the new time),
     a new goal, `recurrence: "once"` to stop repeating, or `cancel`.
   - `change_watch`: threshold, operator, what to read, cadence, repeat. It edits in place:
     cancel-then-create was tried first and once left the member with no watch when the new
     one failed validation (Qwen 3.5 9B).
   Both refuse another member's task (`not_yours`) unless the speaker is a household admin, and
   refuse the other kind's id with a pointer to the right tool.
3. **Voice keeps its old limits.** Scheduled errands had no voice cancel ("cancel is a tap"); the
   new tool needs an exact id that only the Edit message gives, and `list_scheduled_errands`
   still speaks only a count, so a voice turn has no id to act on.
4. **Errands and draft plans get Stop only.** A running errand's goal can't be changed
   mid-run; a draft plan is revised on its card.
5. **Proof:** `tools/pipeline/scenarios/tasks_edit.json` plays the real Tasks API's Edit
   message through the model (`edit_task`) and checks the tool, its id and the stored result:
   moving a weekly errand's time, changing its goal, cancelling it, and changing a watch's
   threshold. On Qwen 3.5 9B (this devbox's installed model), 5 runs each: 5/5, 5/5, 4/5 (the
   miss was the setup turn making a reminder; the edit itself never failed), 5/5.
