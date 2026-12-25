# Per-person house rules, enforced (N15)

- **Date:** 2026-12-24, build agent on loop item #88 (held for the user's review)

N15 ([SIMPLE-SETUP](../SIMPLE-SETUP.md)) makes a house rule a limit, not only an instruction to
the model. The build's calls:

- **A rule is a sentence plus who it's for.** The person is picked from the household's members
  ("Who it's for": Everyone or one member), not guessed from the sentence. Resolving names would be
  a model guess on an access rule, and auth has no member list cc can read.
- **The model reads a rule once, when it's saved** (`cc_house_rules.limit_json`): which tools, and
  for `control_device`, which actions and which device word. Enforcement doesn't use the model.
  These paths check the limits before acting, and a failed lookup refuses. The user's call
  (2026-12-25): a rule holds on every way a member can control a device through Jarvis.
  - live voice and chat turns (engine step 2e) and MCP token calls, for the speaker or token's member;
  - errand steps and signal automations, for their member, and an automation's "Do it" card, for
    whoever taps it (the card stays for someone who may);
  - the app's device controls (`POST …/devices/{id}/control`) and its generic action route
    (`POST /nodes/{id}/actions` with `control_device`), for the member signed in, and a speaker
    screen's (`POST /node/devices/{id}/control`), for everyone's rules: 403 with the rule's text.
    The action route takes the device from the registry by entity id (404 when unknown), so a
    made-up name can't pass, and the node gets the registry's identity fields. Both routes check
    the device they loaded, active or not (a device taken out of the list still takes them);
  - a tapped button or proposal card that runs a package's `control_device` callback
    (`POST /callbacks`), and a numbered reply to that card from a linked chat account, for whoever
    taps or replies (a held reply answers with the rule's text and sends nothing). A callback named
    after an action (`unlock`) is read as that action whatever its data says, since the node runs
    the callback named. Another callback's `data.action` is read as what it does: it comes from the
    card the package sent, and the node can't be asked. One with no action is held by any limit on
    its device;
  - routines. Run now is held to the member who tapped it: command-center leaves the held
    `control_device` steps out and says why, and a Simple routine's calls are checked in the
    engine. The node also gets `house_rules_user_id`, used for this check only: the run still
    has no user (D41). A scheduled run has no member, so only rules for everyone hold it;
  - `control_device` run on a speaker's own device families: its quick routes ("turn on the
    TV") and its routine steps (an installed package's `control_device` too) ask
    `POST /node/house-rules/check` first, for the request's member or the recognised speaker. A
    held quick route doesn't run there; the request goes to command-center, whose turn says
    which rule stopped it.

  Not held:
  - a scheduled routine, by a rule for one person (it has no member), even one that person made;
  - a saved workflow that a routine or the app's Run starts: it drives a computer, and a rule
    can't see that what it clicks is a device;
  - a speaker's trigger phrases and quick routes on agent software older than the check, and an
    installed package's own quick routes on a speaker;
  - anything outside Jarvis (a wall switch, a device's own app).

  Rules can't name a speaker's other tools (music, timers): those stay guidance, below.

- **An action is held as what it does.** A rule names `control_device`'s actions or `open_cover`,
  `close_cover`, `start`, `stop`. The app and packages send others, so (`holdsAction`): `toggle`
  is held by a rule on turning on or off (on a cover, opening or closing; on a lock, locking or
  unlocking); `set_position` by a rule on opening or closing; `open…`, `close…` and `start_…` by
  `open_cover`, `close_cover` and `start`; `turn_on` and `turn_off` on a cover by opening and
  closing, and on a thermostat by a rule on its mode. Any other action is held only by a rule
  that names it or has no actions. Values aren't read: "never turn off the lamp" doesn't hold a
  brightness of 0, and "never turn off the thermostat" doesn't hold its mode set to off.
- **An action Jarvis doesn't know makes the rule guidance.** Dropping it would leave a limit with
  no actions, which holds every device action. A limit narrowed to an action or a device is on
  `control_device` only.
- **A device word holds the device the call acts on,** however the call names it: it's matched
  against the call's `device_name` and `entity_id` and against the device `resolveDevice` picks
  (or every device it was choosing between), with `_` and `.` read as spaces, so "door" or
  `lock.front_door` can't get past "front door".
- **A rule follows its device** (the user's call, 2026-12-25). On save, the device word is also
  stored as the ids of the registered devices it names (`limit_json.device_ids`, active or not),
  and a call on one of those ids is held whatever the device is called now. So renaming or moving
  a device never lifts or changes a rule, and the rule's reading shows the device's current name
  ("Sam: can't open the garage (Big Door)."). The word still holds a device it names that isn't
  registered (a speaker's own) or one added later. A rule saved by its word alone, before ids were
  kept, is moved onto ids the next time the rules are read. Only a household admin removes a
  device a rule names (403 with the rule's text for anyone else); other devices stay removable by
  every member. Rules don't name rooms or groups, so there are no room or group ids to keep.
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
