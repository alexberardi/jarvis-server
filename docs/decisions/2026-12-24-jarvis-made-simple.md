# Jarvis made simple: setup and every screen for non-technical users

- **Date:** 2026-12-24 (user)

Jarvis is reworked so that a non-technical person installs it, invites the family and uses it without being
intimidated, while power users keep every option. The full spec, screen map and build order are in
[../SIMPLE-SETUP.md](../SIMPLE-SETUP.md). The decisions:

- S1: design for the installer and for invited members; start with the installer.
- S2: each screen has a simple default and its own folded Advanced section; no per-user advanced mode, no
  separate power-user app.
- S3: the brain is five cards (Claude, ChatGPT, Gemini, On this computer, Another computer). A cloud card takes
  only a key; Another computer takes an address and detects Ollama or an OpenAI-compatible server.
- S4: first run is four steps (You, Jarvis's brain, Your home, Say hi); everything else moves to a "Get more out
  of Jarvis" checklist and must stay easy to find.
- S5: the Models page becomes "Jarvis's brain": a brain card, what Jarvis can do, and Advanced.
- S6: Jarvis Automation owns verified Google and Microsoft sign-in apps; your own app is the Advanced option.
  The SDK gets shared sign-in providers so one sign-in serves every add-on.
- S7: voice samples are recorded on the desktop agent or a node, never the phone, and "Teach Jarvis your voice"
  appears only once a shared listener exists. The desktop agent gets voice recognition.
- S8: every technical setting lives in exactly one screen's Advanced section; the raw settings page goes, and
  search opens the owning screen.

Reason: the 2026-12-24 survey found the remote-model form (base URL, dialect, model name, tokens), the wizard's
prompt-provider panel, raw package secrets and the raw settings list were the main barriers. It replaces the
12-step setup wizard's design.
