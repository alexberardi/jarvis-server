# Standing tasks: approve a repeating errand once

- **Date:** 2026-12-23 (user agreed the design; the open points below were resolved by the
  building agent and are listed as such)
- **Adds to** [autonomy/PLAN.md](../autonomy/PLAN.md) §1 (Custom Rules, A7) and
  [cc/08](../cc/08-routines-and-schedules.md) §1 (scheduled errands). Spec:
  [ALWAYS-ON.md](../autonomy/ALWAYS-ON.md) G9.

**Why.** A first-time user expected Jarvis to take an automation ask in plain words ("every
morning at 7 send me the top 3 AI news stories", "check the Costco gas price every Friday and text
me") and then just do it at that interval, with no setup and no tap per run. Scheduled errands
already re-plan each firing, but every run waited for a Run tap unless an admin had turned on
`errands.autonomous_enabled` and written household rules.

**Decided (user):**

1. **Approve once at setup.** When `schedule_errand` makes a repeating schedule for a known
   speaker, Jarvis drafts the plan at once and shows it on a setup card: "Run this every …" and
   Not now. Approving stores **rules scoped to that schedule** (`cc_tool_rules.scope_kind =
   'schedule'`, `scope_id` = the schedule id) allowing the plan's tools. Each later firing re-plans
   as before; steps the schedule's rules cover run without a tap; anything else asks on the
   ordinary plan card, which names what's new and offers **Run, and allow from now on**. Not now
   leaves the schedule as it was: a plan card each run.
2. **Never without asking**: risky steps, a business counterparty, payments and phone calls.
3. **Sending to someone else is off by default**: results come to the member on the run's card
   (thread and push). A step that sends to another person asks each time unless the member chose
   "sending included" on the setup card.
4. **No 3-step cap** for a standing task's runs (bound: 10 steps).
5. Auto-review still runs before every allowed step. When it says no, the run waits on a card
   that says a check wanted the member to look first (and why), not that the step is new.
6. Each run posts the existing "Ran on its own" card (Stop), and Tasks has Stop and Edit.

**Resolved by the builder (open points 2, 3, 5):**

- **Point 2, risky steps.** A7 lets an *explicit* rule allow a risky tool (an admin's household
  rule, a goal's opt-in). A standing-task approval is one tap on a whole plan, not an explicit
  choice about the risky step, so it never covers one: the setup card marks such steps "asks every
  time", no rule is stored for them, and the policy ignores the schedule's rules for a risky step
  or one with a business argument even if a rule exists (`policy.scheduleCovers`). Payments are
  computer-task `action:pay` moments, which the computer loop decides under the household's rules
  (they ask by default), never under the schedule's. A household **block** beats the schedule's
  allow: a member's approval doesn't override an admin's block (unlike goal/watch scopes, which
  A7 puts first).
- **Point 3, "to someone else".** Tool metadata has no recipient field, so it is read from the
  call (`policy.SendsToOthers`): a recipient argument (`to`, `recipient(s)`, `cc`, `bcc`, `phone`,
  `phone_number`, `number`, `email`, `email_address`, `contact`, `contact_name`, `person`,
  `channel`, `channel_id`, `chat_id`) whose value isn't "me"; an `action`/`operation` argument that
  sends (send, reply, forward, post, share, message…); or a tool named for sending
  (`send_sms`, `slack__post_message`). It errs toward asking: a false positive only costs a tap.
  "Sending included" is stored as a schedule rule for the pseudo-tool `*send_to_others`.
- **Point 5, the master switch.** `errands.autonomous_enabled` stays default off and keeps its
  meaning (household rules run errands). A new household setting, `errands.standing_tasks`
  (default **on**), lets a member's own approval work with the master switch off; with it off,
  only steps the schedule's rules allow run on their own (a household or tool-declared allow still
  asks). An admin turns standing tasks off on the Household settings; then no setup card is
  offered and existing approvals are ignored. Defaulting the new switch on is called out in the
  PR as a question for the user.

Stopping or cancelling the schedule deletes its rules.
