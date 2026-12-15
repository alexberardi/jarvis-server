# MCP connectors: remote servers, per member, held by jarvisd

- **Date:** 2026-12-15, the user's answers to G7 of [ALWAYS-ON.md](../autonomy/ALWAYS-ON.md), one
  question at a time. They build on Q6 of
  [2026-12-12-always-on-check-in.md](2026-12-12-always-on-check-in.md) ("jarvisd becomes an MCP
  client, off by default, secrets per member").

1. **Remote servers only:** jarvisd connects to an MCP server at an address over HTTP; it never
   starts one. The address may be on the same machine (another port) or the LAN: a server the
   user runs, which jarvisd doesn't manage. Local (command) servers are a later decision.
2. **jarvisd holds the sign-in:** each member's tokens and keys are stored on the server,
   encrypted at rest, per member, and never returned to clients. This is unlike node secrets
   (K2, phone-only), since jarvisd makes the calls.
3. **Each member adds their own:** a connector acts only for the member who added it.
   Household-wide connectors are a later option.
4. **A switch per tool,** all on when a server is added; the member turns off any.
5. **Live chat and voice turns don't confirm MCP tools,** like built-in tools: the member is
   there. Background work (errands, the check-in, watches, goals) follows Custom Rules as every
   tool does.
6. **Used in chat, voice, errands and the check-in.** Voice offers a member's connectors only
   when Jarvis knows who is speaking (a recognized voice or the node's owner).
7. **What MCP tools return is untrusted:** it taints the turn like web content, so later risky
   desktop actions ask and background checks treat instructions in it as content.
8. **Small models get a warning:** the connectors page says when the household's model is below
   the 26B class and the member has many tools on. A relevance cap only if real use needs it.
9. **Set up on the web and the phone,** together in the first release.
10. **Private addresses are allowed for every member** (members are trusted on their own
    install); a connector shows its address.
11. **Sign-in:** OAuth, a fixed API key header, or none.
