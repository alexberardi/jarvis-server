# An unsure face at the door sends the "someone I don't know" alert, without a name

- **Date:** 2026-12-12, asked for by the user ("we need to fix that gap").
- **Changes:** point 1 of [2026-12-08-signal-push-and-stranger](2026-12-08-signal-push-and-stranger.md),
  which kept `doorbell.stranger` from unsure matches.

A member walked up in daylight, scored 0.42 at the door (unsure) and was greeted without a name,
but neither door alert went out: `doorbell.face` needs a name and `doorbell.stranger` needed a face
matching nobody. Someone at the door Jarvis can't name is what the household wants to hear about.

1. An unsure match raises **`doorbell.stranger`**, summarised as "Someone is at <camera>", never a
   guessed name, so it doesn't break the rule that a wrong name is worse than none.
2. At most once per camera per `greetBackoff` (15 minutes), like the nameless greeting, and not
   when someone was named in the same session (they had their own alert).
3. Still no `doorbell.face` and no door visit for an unsure match (2026-12-07-light-aware-faces).
