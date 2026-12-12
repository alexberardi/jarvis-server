# Triggers: any member edits them, and "I…" triggers are each member's own

- **Date:** 2026-12-12 (user)

Saving a signal automation ("trigger") needed the household admin role, while the mobile app
showed the triggers, editable, to every member. A member's save was refused and the app said
only "Save failed". The user: "They should be open to the whole household. Otherwise the ui
makes no sense to show." Then: "each signal should maybe be user scoped?" and "Maybe the
signal can declare what scope it is?"

**Any member writes.** `PUT /mobile/household/{hh}/signal-automations/{kind}` needs the
`member` role in that household, like the GET; another household's triggers are still
refused. The web Household page edits them for every member too. This departs from the Python
service, which required `admin` ([10-signals-attention-proposals.md](../cc/10-signals-attention-proposals.md)).

**The catalog declares each kind's scope** with the flag it already had for push routing
(`signalKind.household`). A personal kind ("I leave home", "I arrive home", "An appointment is
coming up") is each member's own rule and fires only on a signal about that member; a
household kind (an appliance, someone at the door) is one rule the household shares. The list
reports it as `scope`: `personal` or `household`.

**Storage and the rules from before.** A member's personal rules are the same setting
(`signals.automations`) at user scope, keyed by household id, so a user in two households keeps
them apart and account deletion removes them with the user's other settings. A member who never
saved a personal rule keeps the household rule every member shared before; saving or clearing
one replaces it for that member only. That has the effect of copying the old rule to each
member without listing members.
