# The check-in drafts replies and sets reminders

- **Date:** 2026-12-16 (user)

Design questions for [ALWAYS-ON.md G1](../autonomy/ALWAYS-ON.md), check-in Q3 ("read, brief, draft
(never send), reminders and notes; the rest asks"): what it does on its own once it has sorted an
item. The user's rule for all of them: as little friction as possible, with a person still in the
loop before anything leaves the house.

1. **Reply drafts are written on their own.** When the sort marks an email as one the member
   should answer, the check-in has a draft written with no question asked. Chosen over a "Draft a
   reply" button in the brief.
2. **Drafts go to the Jarvis inbox, through the email package.** The package already drafts
   replies (its Smart Reply agent) and posts them as an inbox card with Send and Ignore; the
   check-in asks it for a draft of one message instead of writing a second drafting path. The
   tap on Send is the person in the loop; nothing is sent without it. The record of mail already
   drafted is shared, so one message never gets two drafts. Chosen over the mailbox's Drafts
   folder (send from the mail app).
3. **Deadline reminders are set on their own.** A deadline found in mail or a connector's items
   ("dentist bill due Friday") gets a reminder the morning before, listed in the brief with a
   Remove button. Calendar events get none: the calendar already alerts. Chosen over a "Remind
   me" button; a wrong reminder pings once and is harmless.
4. **Reminders are silent: a push to the member's phone and an inbox entry.** The server keeps
   them and sends them; they are never spoken on a node, so a shared speaker never reads out a
   member's bill. Chosen over the nodes' own reminders, which are spoken where they live and
   would need the member to pick a personal node. Known cost: they don't appear when a member
   asks a speaker for their reminders, or on the reminders tile.

Also held the same day: speaking check-in items on a node at all (check-in Q4). Personal items and
goals are not said unprompted on a shared device; push and inbox only.

5. **A speaker reads the brief only when its member asks and is known (check-in Q7).** "Give me
   my briefing" or "catch me up" reads the member's latest brief (`my_checkin_brief`) once their
   voice is matched, on their own computer, or in chat; an unknown voice never gets the tool,
   and a scheduled routine has no speaker, so it keeps the generic weather-calendar-news script.
   Chosen over replacing the scripted briefing outright, which would read mail aloud on a
   schedule in a shared room, and over never speaking the brief. The Morning Briefing routine's own shortcut
   phrases are dropped, since a node ran them before any model saw the request: the routine
   remains for schedules and the model, and a household that changed its phrases keeps them.
