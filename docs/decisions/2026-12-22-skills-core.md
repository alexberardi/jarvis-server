# Skills core: the choices slice 1 made

- **Date:** 2026-12-22 (built by an agent from the user's decided spec; these are the gaps it filled)

[SKILLS-AND-MCP-SERVER.md](../autonomy/SKILLS-AND-MCP-SERVER.md) S1–S7 decide what skills are.
Building slice 1 needed these smaller choices, each the smallest one the spec allows:

1. **Name match (S4) is a per-turn hint, not a bypass.** When the request names a skill or an
   alias (longest whole-word match, in code), the turn's hint tells the model to call `use_skill`
   with it. The model still writes the request it passes on, so "use my parking skill: level 3"
   keeps "level 3".
2. **Shortlist (S4):** the skill's name, when-to-use and examples are embedded with the server's
   embedding model (as memories), lazily on the first match after a change, and stored with the
   model's name; cosine ≥ 0.35, at most 5 skills a turn. Without embeddings the shortlist falls
   back to keyword overlap. VOICE-FLOWS Q28 (stage-2 tool narrowing) is not built; this index is
   the skills' own.
3. **Drafts are `cc_skills` rows with `saved = 0`.** The chat card's Save flips it. Drafts are
   never matched, listed apart on the Skills page, and not purged on a timer.
4. **S6 scope:** a saved skill's run carries an inline policy scope (kind `skill`, ID the skill
   id, effect allow). The plan is decided under it even with autonomy off, and runs on its own
   up to 8 steps (3 for other plans). What it doesn't cover — risky steps (a connector tool
   without a read-only hint counts as risky), a business counterparty, purchases and payments,
   phone calls, sends to others without "may send to others" — is decided as any action (the
   household's rules, else ask); with autonomy off those ask, as for a standing task. A
   household block blocks; auto-review still reviews an allow. A draft's Try it carries no
   scope: it shows its plan card, since nothing was signed off yet. Sends are recognised by
   `policy.SendsToOthers` (shared with standing tasks; the running member's own email is "me"),
   purchases by the tool's name words or a computer task's `pay` category (a shortcut until
   tools declare categories). The plan job re-checks that the skill is still saved and theirs
   or shared; if not, the plan asks.
5. **"May send to others"** is the owner's switch on the Skills page (web and phone), not on the
   chat card; only the owner may change it or the sharing. It applies only to the owner's own
   runs (another member running a shared skill is asked before a send), and an admin's change to
   the instructions turns it off. A household admin may edit or delete
   a shared skill (as boards).
6. **The generator** runs on the live model with the member's full errand menu (their
   connectors included). A tool it names that isn't on the menu goes to the draft's "needs"
   list: such a draft shows only Discard, and Save answers 409 until the tool is connected.
