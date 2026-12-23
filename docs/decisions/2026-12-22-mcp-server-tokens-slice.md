# Jarvis as an MCP server, slice 1: choices made while building it

- **Date:** 2026-12-22. The spec's questions (M1–M5) were decided by the user in
  [SKILLS-AND-MCP-SERVER.md](../autonomy/SKILLS-AND-MCP-SERVER.md); these are the smaller choices
  the build made inside them. M4 as corrected after review: an MCP call is a live chat turn, with
  no confirmation and no policy check (chat calls none).

1. **Which node's tools.** A chat runs through a node, a token has none. The MCP toolset is the
   one chat assembles (the same warmup) for the node the web app picks without a computer of its
   own: the household's primary node when online, else the first online one; a desktop agent only
   for its owner or an admin. With no node online, the server tools and the member's connectors
   are offered alone. The toolset is rebuilt at most once a minute per token.
2. **Not offered over MCP:** `request_validation` (the client's model asks its own user) and
   `desktop_confirm`: a desktop agent's parked submit (its own confirm mode, G7 Q7) waits for its
   user's answer in Jarvis, never for the client's model. Photo tools are not offered (no chat
   photos arrive over MCP).
3. **Transport.** Stateless streamable HTTP with JSON answers (no `Mcp-Session-Id`, no SSE), so it
   passes any proxy and the web app's gateway. Endpoint `/api/v0/mcp` on cc: `:7700/cc/api/v0/mcp`
   and, through the web app, `/api/cc/api/v0/mcp` (the address the token pages show).
4. **Tokens.** `jat_` + 32 random bytes; only the SHA-256 is stored; membership is re-checked on
   every request, so a member who leaves loses their tokens' use at once, and a desktop agent's
   owner-or-admin rule on every call. After 20 failed sign-ins a minute from one address, further
   failures get 429 (the socket peer; behind a tunnel everyone shares it). A valid token is
   checked first and never limited, so outsiders' bad tokens can't lock members out.
5. **Documents as links (M5).** No chat tool returns a document today. A node tool's output may
   carry `file_attachments: [{name, data}]` (like `image_attachments`); over MCP each becomes a
   `download_url` valid 15 minutes, whose random 256-bit id is the capability. Held in memory only
   (≤ 20 MB each, 100 MB in all); a restart drops the links.
6. **Self-connector guard (M2).** A connector address whose path ends in `/api/v0/mcp` is refused,
   and so is any server that names itself `jarvis-automation` in its handshake (this Jarvis behind
   another address, or another Jarvis), so no call can loop.

For the OAuth slice: authentication is one function (`mcpAuthenticate`) returning the member and
household; OAuth adds a second way to get there, plus `WWW-Authenticate` resource metadata on 401.
