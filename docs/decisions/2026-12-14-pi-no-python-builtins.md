# The Pi no longer installs the Python built-ins

- **Date:** 2026-12-14 (with the user)
- **Supersedes:** [2026-10-18-pi-builtin-commands.md](2026-10-18-pi-builtin-commands.md)

Every one of jarvis-node-setup's 20 command modules is now a Go built-in
(`internal/agent/builtins`), so the Pi's sidecar loaded none of them; `packages.PiBuiltins`
skipped them all. Store packages don't need the package either: the sidecar ships the Python
node's modules they import (`nodecompat/`, [decision](2026-11-16-node-modules-for-packages.md)),
as the desktop agent always has.

Installing it anyway cost every Pi: a Python 3.12 and jarvis-node-setup download on the first
start (most of the minute before a new node answers), 130 MB on disk, and a sidecar running with
no packages (32 MB on a Pi Zero 2 W). Its old `clients/rest_client.py` also shadowed
nodecompat's, so `services.node_llm_client` and `proposal_client` failed on Pis (no `requests`).

So the Pi profile sets no built-ins: like a desktop, it makes the venv and starts the sidecar
when the first package is installed. An agent that finds `builtins.txt` (left by an older one)
removes the venv when no package is installed, else uninstalls jarvis-node-setup from it.

jarvis-node-setup stays pinned (`packages.NodeCommandsRequirement`) for CI's port-parity tests
and the dump of the Python commands' tool definitions, which the Go built-ins embed.
