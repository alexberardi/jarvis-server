# Always-on Jarvis: the check-in, brief, server browser and MCP

- **Date:** 2026-12-12 (user, Q1–Q8 of [ALWAYS-ON.md](../autonomy/ALWAYS-ON.md))

To catch up with Claude Duet and OpenAI dots, Jarvis gets a background **check-in** that reads a
member's sources, decides what matters and comes to them first. The user's answers:

- **Q1 scope:** per member, each source (email, calendar, channels) switched on separately,
  off by default. One member's data never reaches another member's brief, thread or memories.
- **Q2 cadence:** every hour, 7:00–22:00 in the household's time zone, member-editable. No
  model call when nothing is new. (Recommended was every 2 h; the user chose hourly.)
- **Q3 without asking:** read, brief, draft (never send), create reminders and notes. Sending,
  errands, bookings and everything else ask; Custom Rules can change this.
- **Q4 urgent items:** push + inbox; spoken on a node only when the member is identified by
  voice in that room and outside quiet hours.
- **Q5 server browser:** build a jarvisd-supervised headless Chromium for browser errands while
  every computer is off, with live view, take-over and hand-back. Opt-in, off by default; the
  member's own browser stays first choice when available.
- **Q6 MCP:** jarvisd becomes an MCP client, off by default, secrets per member, built after
  the server browser.
- **Q7 brief:** with the check-in on, the model-written brief replaces the scripted briefing in
  routines; members without it keep the scripted one.
- **Q8 small models** (superseded 2026-12-15 by
  [the check-in sorts on any model](2026-12-15-checkin-sorts-on-any-model.md)): below the 26B class, brief only (no daytime triage, drafts or
  interruptions), with an admin warning recommending a larger model.
