# Chat conversations: grouped from the thread, tools_changed beside each turn

- **Date:** 2026-12-28 (user asked 12-28 for ChatGPT-style conversations, loop item 226; the
  choices below were made in the build)

The phone moves from the always-on single thread view
([2026-12-13-one-thread.md](2026-12-13-one-thread.md)) to a list of past conversations, as in
ChatGPT. The server side:

- **One store.** `cc_thread_messages` gains `conversation_id` and `node_id`; a conversation is
  the messages that share an id. No new table. The thread (one stored order, model context,
  retention, clear) is unchanged.
- **"Open" is the live conversation cache.** A conversation can be continued only while it is the
  caller's chat conversation in jarvisd's memory (10 idle minutes), since that holds its prompt,
  tools and history. A closed one is read-only; reviving it would mean rebuilding the prompt.
- **tools_changed, never a hot swap.** A conversation keeps the tools it was warmed with (prompt
  bytes, prefix cache). Each continued chat turn asks the node for its tools (report_tools)
  concurrently with the LLM turn, bounded at 3 s, and the turn's `done` carries
  `tools_changed: {added, removed}` while they differ; a slow node costs at most the rest of the
  3 s, usually nothing. Rate-limiting per conversation was the alternative; the round trip is
  cheap on a LAN node, so it wasn't worth the state. There is no polling status endpoint: the
  conversation's detail read, which a client opens to continue it, carries the key too.
- **Names, not display names.** A node's tool report has no display label, so the names are the
  tool names made readable ("Get calendar events"). Mapping tools to their package's display name
  needs the node to report it; not done.
