# Simple setup: installer page, "Another computer", cloud models (Q3–Q5)

Date: 2026-12-24. Decided by the user, one question at a time. Spec: [SIMPLE-SETUP.md](../SIMPLE-SETUP.md).

- **Q3** The download page stays on jarvisautomation.io: one button for the visitor's computer, other
  downloads under it. There is no installer inside the app, which needs Jarvis installed first.
- **Q4** "Another computer" covers Ollama and OpenAI-compatible servers. Jarvis-to-Jarvis (the "App id"
  field) is rare, mostly for staging, and lives in Advanced.
- **Q5** Each cloud card has a model list with the provider's mid-tier model chosen; the person may pick
  any listed model. The card shows an estimated monthly cost for a stated, editable day of use, from a
  shipped price list and measured tokens per action, and later the actual spend. The estimate assumes
  prompt caching; there is no "without caching" figure, since caching is always on.
