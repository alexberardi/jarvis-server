# Tuned models: published builds plus per-node adapters

- **Date:** 2026-11-29 (user)

Jarvis-tuned models come back, in two forms. **Published builds** are LoRA merged into GGUF
catalogue models, released on Hugging Face with their benchmark scores against stock. **Household
adapters** are per-node LoRA adapters that a household admin trains on RunPod from the node's own
tools, then switches on after seeing the benchmark results. The engine applies each node's adapter
per request. Stock models stay fully supported, and the wizard keeps recommending them for now.

This supersedes the LoRA cut in [PLAN §7](../PLAN.md) (decision 9). The cut was made because the
old adapters didn't measurably help. The 11-25 → 11-29 rounds showed that training on teacher
answers does help (blind D: 4B 175 → 198, 8B 188 → 206, 9B 206 → 238), so the reason no longer holds.
The questions and answers (TM1–TM9), the design and the open runtime measurement (TQ10) are in
[SPEC-tuned-models.md](../llm/SPEC-tuned-models.md).
