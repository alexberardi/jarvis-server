# The recent thread reaches the model as earlier, already-answered chat

- **Date:** 2026-12-29, the user's answer after a staging test.
- **Context:** [2026-12-13-one-thread.md](2026-12-13-one-thread.md) item 6 gives a new chat the
  member's last ~10 messages (2 hours). They were replayed as plain user/assistant turns, so the
  model treated them as open: on staging, "play the Red Hot Chili Peppers" in a new chat also
  re-ran the earlier calendar question, and each reply repeated an earlier apology, which then
  went back into the thread.

**Decision:** keep sending the recent messages, as one system block after the system prompt
(`<earlier_thread>`; history trimming keeps or drops it whole, and Anthropic's gathered system
field reads it as one section). The block says they are earlier messages, already answered, not
to be answered, redone or apologised for again, used only when the new message refers to them; a
"yes" still answers the last card.
