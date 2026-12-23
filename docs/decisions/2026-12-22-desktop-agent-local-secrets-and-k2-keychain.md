# Package secrets on the computer's own settings page; the agent's K2 in the OS keychain

- **Date:** 2026-12-22 (user: part of the easy-setup feature, so a person can connect Gmail,
  Google Calendar or iCloud Calendar at the computer as well as on the phone)

**Secrets on the local settings page.** The desktop agent's local settings page (`jarvis-agent
setup`: loopback only, a per-launch URL token, same-origin writes) gets a **Secrets** section for
the packages on that computer: each package's declared secrets with its setup guide, choices
(`enum_values`) and presets; which are set; set and clear. A sensitive value is never sent back
to the page once saved (the page shows "Set" and an empty password field). The page's process
asks the running agent over its control socket (`secrets-get`, `secrets-set`); the agent owns the
node settings store and the sidecar's declarations, and the page never opens the store itself
(a second writer would clobber `node-settings.json`). With the agent stopped the section says to
start Jarvis: the declarations come from the running sidecar.

The agent stores a value in the same store, under the scope its package declares, that the
phone's K2-sealed snapshot and the packages read, then runs what a phone `settings:secrets`
push runs (devices described again, daemons restarted). So the phone sees the value in its next
snapshot, and a value the phone pushes shows on the page. There is no local seal-and-open step:
the page and the store are on the same computer, and K2's job is the trip through
command-center, which this path never takes.

This amends [2026-10-14](2026-10-14-desktop-agent-node-settings-k2.md) and
[2026-11-01](2026-11-01-node-settings-without-k2.md) for the computer's own page only. Still:
nothing goes to the web admin, and jarvisd and command-center never see a plaintext secret
(none of this crosses the network). Per-person secrets (`scope: user`) stay with the mobile
app, which knows who is asking: the page lists how many a package has and says so.

**K2 in the OS keychain.** The agent keeps its K2 in the OS credential store instead of the
plain 0600 `k2.json`: the macOS login keychain (through `/usr/bin/security`, so no prompt and no
cgo; the secret goes in on stdin, never on a command line), the Windows Credential Manager
(DPAPI-protected for the user) and the freedesktop Secret Service on Linux (GNOME Keyring,
KWallet). One item per config dir (`jarvis-agent-k2`, account `k2-<hash of the dir>`), holding
the same JSON `k2.json` had, node id included. At start, a `k2.json` of this node is moved into
the keychain and removed once it reads back. Where there is no keychain (a Pi or a server with
no desktop session, which never gets a session bus launched for this) or it fails (a locked
keyring), K2 stays in the 0600 file with a logged warning, and the next start tries again. A
new sign-in (another node id), the app's K2 reset, a Pi's factory reset and `uninstall --purge`
delete the item.

The command secrets themselves stay in `node-settings.json` (0600) as before: K2 seals them in
transit to and from the phone, not at rest on the computer. Keeping them in the keychain too
would be a separate decision.

Design: [agent/DESIGN.md §16](../agent/DESIGN.md).
