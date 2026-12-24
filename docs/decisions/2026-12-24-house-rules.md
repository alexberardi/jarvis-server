# Per-person house rules, enforced (N15)

- **Date:** 2026-12-24, build agent on loop item #88 (held for the user's review)

N15 ([SIMPLE-SETUP](../SIMPLE-SETUP.md)) makes a house rule a limit, not only an instruction to
the model. The build's calls:

- **A rule is a sentence plus who it's for.** The person is picked from the household's members
  ("Who it's for": Everyone or one member), not guessed from the sentence. Resolving names would be
  a model guess on an access rule, and auth has no member list cc can read.
- **The model reads a rule once, when it's saved** (`cc_house_rules.limit_json`): which tools, and
  for `control_device`, which actions and which device word. Enforcement doesn't use the model:
  before a tool runs, live voice and chat turns (engine step 2e), MCP token calls, errand steps and signal
  automations check the limits. A failed lookup refuses.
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
