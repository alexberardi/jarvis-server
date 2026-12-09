# The Jarvis-tuned Qwen 3 4B and 8B are recommended over stock

- **Date:** 2026-12-08 (user; supersedes TM8 in [SPEC-tuned-models](../llm/SPEC-tuned-models.md))

TM8 kept the wizard on stock models until the user had used a tuned build day to day. With the
measurements below the user chose to recommend the tuned 4B and 8B now ("if we're offering the
stock and the jarvis is theoretically better, i'd be okay including it in the wizard"), and to
publish only those two: the 12B gained nothing on voice and the 9B missed its gates.

Stock vs tuned, Q4_K_M on llama.cpp (CPU), 3 runs per case:

| | 4B stock | 4B tuned | 8B stock | 8B tuned |
|---|---|---|---|---|
| Blind set D, right in all 3 runs (of 286) | 175 | 198 | 188 | 206 |
| Routing, right in all 3 runs (of 113) | 76 | 81 | 87 | 87 |
| Computer fixtures, easy (of 15 runs) | 1 | 6 | 7 | 6 |
| Computer fixtures, hard (of 15 runs) | 0 | 0 (of 12) | 1 | 2 |

The tuned builds are the same size and speed as stock. They are published as
`alexberardi/jarvis-qwen3-4b-GGUF` and `alexberardi/jarvis-qwen3-8b-GGUF`, with these scores on
the model cards.

**Decision:** the stock `qwen3-4b` and `qwen3-8b` entries get `no_recommend` and stay
installable, and the hardware recommendation's last-resort model is the tuned 4B.

**Known gap:** household training ("Train for this node") still starts from stock Qwen 3 4B, the
only model on the proven list, and from Qwen's original weights. A household that wants node
adapters picks the stock 4B, which drops our tuning. Making the tuned build trainable needs its
merged weights published and a paid RunPod check that a second round keeps the gains (TM2). The
user chose to recommend the tuned builds with this gap open.

**Upkeep:** the builds learned the current tool definitions. A large change to the voice tools'
descriptions should be followed by a re-run of blind set D on the tuned builds, and a re-tune if
they fall back toward stock.
