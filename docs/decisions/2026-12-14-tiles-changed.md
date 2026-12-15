# Live tile updates: the node says when a command's tiles changed

- **Date:** 2026-12-14, the user's answer to P9 of [PACKAGE-TILES.md](../PACKAGE-TILES.md).

A voice fast path ("add milk"), a package's background job or an alarm ringing runs on the node
alone, so a board showing that command's tile waited for its refresh time (15 minutes by
default). Asked what should tell jarvisd, the user chose **both**:

1. **Automatically**: the node reports a command after any successful run through it (voice,
   fast path, chat, routine step), for commands that declare board tiles. Packages need no change.
2. **An SDK call**, `tiles_changed()` (SDK 0.28.0), for changes outside a run (the dryer
   finishing). Like the row buttons (B3), the contract change goes in now, before Pantry authors
   use tiles. The Go built-ins do the same for alarms and reminders.

jarvisd fetches at once only the entries someone is looking at (asked for in the last 2
minutes); the apps keep polling every 15 s, so there is no push to phones. Details: P9.
