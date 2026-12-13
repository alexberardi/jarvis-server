# Auto-review checks errand steps and "Just do it" triggers, not computer use

- **Date:** 2026-12-13, the user's choice ("All but computer use") when P6 of
  [autonomy/PLAN.md](../autonomy/PLAN.md) was started after the always-on check-in.

Before an action runs on its own, a rule having allowed it, one background yes/no call asks
whether it goes against what the person asked for or the household's instructions.

1. **What is reviewed:** errand steps (at planning and as each runs) and triggers set to "Just
   do it" (`signals_reactions.go`), each with what was asked: the errand's goal or the trigger's
   instruction. Watches only alert today; their actions will be reviewed when they get some.
2. **Not computer use:** computer tasks keep their own per-site and per-app rules; a model call
   per click would make them crawl.
3. **It only demotes:** an allow that gets a "no" asks, with "auto-review: <why>" as the reason
   on the card and in the activity log. An ask or a block is never reviewed, so never promoted.
   A failed or unreadable review asks (fail closed).
4. **Instructions:** the household setting `autonomy.instructions`, free text up to 2000
   characters, read only by the reviewer. Admins set it; no UI yet.
5. **Model:** the `review.model` slot, background by default, with the schema enforced. The
   same question within 10 minutes reuses the answer, so a plan decided at planning and again
   as it runs costs one call per step.
6. **Measured** with `pipeline review` (30 hand-written cases): on the local Qwen 3.5 9B, 30/30
   with no false allows, about 0.3 s a review.
