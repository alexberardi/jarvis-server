# Home screen and boards

- **Date:** 2026-12-13 (user, Q1–Q15 of [BOARDS.md](../BOARDS.md))

The mobile app's first tab becomes **Home**, which opens to Chat (the default) or to
**boards**, chosen per device. A board is an ordered list of sized tiles (devices, routines,
scenes, cameras, rooms, now playing, headings), stored in jarvisd per user per household:

- **Favorites** is each user's built-in board. Starring a device, routine or scene adds a
  tile. A tap does the obvious action; a long press opens the controls; a lock tap never
  unlocks.
- **Custom boards** can be "Only me" or "Household". Only the owner or a household admin
  edits one.
- Phones switch boards from a dropdown on Home; the web shows each board as a menu entry.
  Both get full Arrange editing in v1.
- Tiles poll every 15 s while on screen. The feature adds no Home Assistant-specific code.

The column count (2, maybe 3) and board management on Home are confirmed on a prototype
before the build. The full decisions, data model and build order are in the spec.
