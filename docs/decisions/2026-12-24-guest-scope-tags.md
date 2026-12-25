# Guest scopes: capability tags on tools, checked at the turn's one tool gate

- **Date:** 2026-12-24 (the user's answer on loop item #78; design choices by the build of #98)

N10 ([SIMPLE-SETUP.md](../SIMPLE-SETUP.md)): a guest's turn runs only tools whose capability tag
(lights, music, climate, locks, timers, ...) is in their membership's scopes; an untagged tool is
refused (the user's answer).

- The tags are a **server table by tool name** (`internal/modules/cc/policy/scope.go`), not tags the
  command packages declare: one repo, and a package that ships a new tool is refused to a guest
  until it is tagged. Package-declared tags can come later.
- `control_device` and `get_device_status` drive lights and locks alike, so they take the tag of
  the **device they act on** (its domain: light → lights, lock → locks, media_player → music,
  climate/fan → climate, cover → covers). A device not in the registry, or of an untagged domain
  (switch, sensor), is refused.
- The check sits in the turn's **one per-person tool gate** (`refuseCalls`, `cc/authz.go`), beside
  the child purchase refusal; per-person house rules (N15) belong in the same gate and can reuse
  `callTag`. In native tool calling a guest's model is also not offered the tools they can't run;
  in text mode the tool list is part of the cached system prompt, so only the gate applies.
- A failed scope lookup, and a guest whose access ended mid-conversation, count as a guest with no
  scopes: every tool is refused.
- A guest reaches a turn only by voice ID at a node. Every member-tier route (chat, the app, the
  admin pages) still refuses a guest; opening any of them is its own decision.
