# Check-in Run now for every member; JARVIS_ENVIRONMENT for testing features

- **Date:** 2026-12-16 (user)

**Run now.** Any member can run their own check-in at once from its card, instead of waiting
for the hour (`POST /api/v0/mobile/household/{id}/checkin/run`, member tier, own check-in only).
A manual run always writes a brief from what's waiting, even when today's already went.
Chosen over a developer-only or superuser-only button: it is useful beyond testing.

**JARVIS_ENVIRONMENT** (`prod` by default and for any unknown value, `staging`, `dev`) turns on
features for testing on staging and dev installs, so they never reach a household's real
install. The first is Run now's "Forget what it has seen", which clears the member's check-in
ledger (reminders still to come are kept) so the same items are sorted again after a fix.
The user asked for the switch by name (`ENVIRONMENT_TYPE`); it follows the `JARVIS_*` naming
of the other bootstrap variables. jarvisd warns at start when it is not `prod`.

See [ALWAYS-ON.md](../autonomy/ALWAYS-ON.md) G1.
