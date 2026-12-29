# How the web's add-on page asks, checks and waits

- **Date:** 2026-12-28 (made while building item #262; the page itself was approved by the user in
  [SETUP-PARITY.md](../SETUP-PARITY.md); see [the approval](2026-12-28-setup-parity-approved.md))

SETUP-PARITY.md left open what the real check is, what the page says when it fails, and how the page learns the
real options.

- **The device answers live, jarvisd only relays.** An add-on's fields follow what each person already chose
  (Email shows mail servers only for some providers), so the page asks the device each time instead of reading a
  copy. If the device is off, the page waits for it.
- **The check is the add-on's own.** `setup_check()` when the package has it; otherwise the agent reads what the
  package already reads for a briefing or a board, as that person. An add-on where neither exists is "Saved",
  never "ready".
- **Pickers come from `setup_options(key)`**, also optional. A package without it keeps its declared choices, or a
  text field.
- **"Online" on these pages means connected to the broker**, sent as `connected`. `online` stays as it was for the
  clients that read it: "heard from in the last 15 minutes" is true as soon as a computer registers, before an
  install can reach it.
- **Uninstall is for superusers**, because Install is, and it deletes the add-on's data for everyone who uses it on
  that device. The dialog says so.
- **Sealing in the browser is pure JavaScript** (`@noble/curves`, `@noble/ciphers`, `@noble/hashes`): browsers turn
  WebCrypto off on a plain-http home address, which is how most homes open Jarvis.
