# Skills, and Jarvis as an MCP server

2026-12-22 · user decisions S1–S7 and M1–M5.

Jarvis gets **skills**: plain-language flows a member writes (or Jarvis suggests after a pattern),
picked by name or matched per turn with a `find_skill` fallback, with an optional exact form.
Writing or choosing to use a skill is the sign-off; no skill approvals exist (a skill run carries an allow scope, changing A7 for skills; risky, business, purchases, calls and sending to others still ask). Every flow is
tested by its outcome, and each skill shows its own success rate.

Jarvis also becomes an **MCP server**: a member's token (one member in one household) gives an
MCP client that member's full chat toolset, connectors included; calls act like a chat turn with
no confirmations and no policy check, like a live chat turn; images inline, files as short-lived links.
Personal tokens first, OAuth 2.1 second. Web and phone screens are built together.

Spec and build order: [autonomy/SKILLS-AND-MCP-SERVER.md](../autonomy/SKILLS-AND-MCP-SERVER.md).
