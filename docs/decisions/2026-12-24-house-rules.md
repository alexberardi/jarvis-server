# Per-person house rules, enforced (N15)

- **Date:** 2026-12-24, build agent on loop item #88 (held for the user's review)

N15 ([SIMPLE-SETUP](../SIMPLE-SETUP.md)) makes a house rule a limit, not only an instruction to
the model. The build's calls:

- **A rule is a sentence plus who it's for.** The person is picked from the household's members
  ("Who it's for": Everyone or one member), not guessed from the sentence. Resolving names would be
  a model guess on an access rule, and auth has no member list cc can read.
- **The model reads a rule once, when it's saved** (`cc_house_rules.limit_json`): which tools, and
  for `control_device`, which actions and which device word. Enforcement doesn't use the model.
  These paths check the limits before acting, and a failed lookup refuses:
  - live voice and chat turns (engine step 2e) and MCP token calls, for the speaker or token's member;
  - errand steps and signal automations, for their member;
  - the app's device controls (`POST …/devices/{id}/control`, the member signed in) and a
    speaker screen's (`POST /node/devices/{id}/control`, rules for everyone), refused with 403
    and the rule's text;
  - `control_device` run on a speaker's own device families: its quick routes ("turn on the
    TV") and its routine steps ask `POST /node/house-rules/check` first, for the request's
    member or the recognised speaker. A held quick route doesn't run there; the request goes
    to command-center, whose turn says which rule stopped it.

  Not held: a speaker talking to a command-center older than the check (404: it has no house
  rules); an installed package's own `control_device` command on a speaker, which serves calls
  before the built-in one; and anything outside Jarvis (a wall switch, a device's own app).
  Rules can't name a speaker's other tools (music, timers): those stay guidance, below.

  A device word holds the device the call would act on, however it's named: it's matched
  against the call's `device_name` and `entity_id` and against the device `resolveDevice` picks
  (or every device it was choosing between), with `_` and `.` read as spaces, so "door" or
  `lock.front_door` can't get past "front door".
- **Only what Jarvis can check exactly is enforced.** The tools are the server's tool registry;
  a rule about a time of day, a node-only tool (music on a node) or anything vague stays
  **guidance**: auto-review reads it next to `autonomy.instructions`, and the list says "guidance
  only" under it. Nothing is stretched to block more than the sentence says.
- **Block only.** A limit stops the call, and the model is told the rule so it can say so. There
  is no "ask first" effect and no time window yet.
- **A person's rule holds only when Jarvis knows it's them**: an identified voice, a signed-in
  chat, a desktop agent's owner, an errand's or automation's member. An unidentified speaker is
  held to rules for everyone only. The page says so.
- `autonomy.instructions` stays as it was and moves under Your home's Advanced fold.
- **Phone.** The phone's House rules list on Your home (the list, each rule's reading, Add a
  rule and Who it's for, read-only for members) is in jarvis-node-mobile, loop item #121,
  "Simple setup 7e phone: per-person house rules screen", filed after #88; this server PR ships its API (`/api/v0/mobile/household/{id}/house-rules`).
