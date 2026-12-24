# Simple setup: installer page, "Another computer", cloud models (Q3–Q5)

- **Date:** 2026-12-24 (user)

The user answered each question in turn ([../SIMPLE-SETUP.md](../SIMPLE-SETUP.md)):

- **Q3** The download page stays on jarvisautomation.io: one button for the visitor's computer, other
  downloads under it. There is no installer inside the app, which needs Jarvis installed first.
- **Q4** "Another computer" covers Ollama and OpenAI-compatible servers. Jarvis-to-Jarvis (the "App id"
  field) is rare, mostly for staging, and lives in Advanced.
- **Q5** Each cloud card has a model list with the provider's mid-tier model chosen; the person may pick
  any listed model. The card shows an estimated monthly cost for a stated day of use (the user found 20
  questions, 10 errands and 10 skills a day too high; the mockup uses 10, 1 and 3, editable). The estimate
  assumes prompt caching and shows no uncached figure, since caching is always on.

How the estimate is computed (price list, measured tokens per action, actual spend later) is a proposal in
the spec, not part of the user's answer.
