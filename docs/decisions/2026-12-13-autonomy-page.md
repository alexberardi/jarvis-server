# The Autonomy page: admins change rules, members read them and their own activity

- **Date:** 2026-12-13, the user's choice ("Admins edit; members read") when P3 of
  [autonomy/PLAN.md](../autonomy/PLAN.md) was started after auto-review.

1. **Routes** (cc, behind the gateway as `ccUserRoute`), under
   `/api/v0/mobile/household/{household_id}/autonomy`:
   - `GET` (any member): the rules, the tools a rule can name, `can_edit`.
   - `PUT /rules` and `DELETE /rules/{rule_id}` (household admin or owner): household-scoped
     rules only. Goal and watch rules are granted on their own cards.
   - `GET /activity` (any member): a household admin gets everyone's events (`all_members`),
     anyone else only their own.
2. **Another household's rules and activity are refused** to everyone but its members, like the
   other `/mobile/household` routes (403 "Not a member of this household").
3. **The tool list** is the errand planner's menu (server tools and the commands of the nodes
   that answer within 3 seconds), plus any tool an existing rule names, so a rule for an
   offline node's command stays editable.
4. **The page** is `/autonomy` in the sidebar, after Household. The household's rules in their own
   words stay on the Household page's Features card, linked from here.
5. **Not in this slice:** the watches list (P3's third part) and a per-site or per-app target
   picker. The API takes a `target`; the form sets every use of the tool.
