# Spec: Jarvis-tuned models in the admin panel

Status: **decided, not built** (interview 2026-11-29). Questions are asked one at a time; the queue
and the answers live in [§6](#6-questions). This reverses part of PLAN §7 decision 9 (LoRA cut), and
needs a decision record once the questions are settled.

## 1. Objective

Two things on the admin **Models** page:

- **A. Pick a Jarvis-tuned model.** The catalogue lists our tuned builds next to the stock models, so
  a superuser can download one like any other model.
- **B. Train your own.** A superuser trains a model on their own install's commands: they pick a base
  model, the node(s) whose command library to train on, and give a RunPod token. The job runs on a
  rented GPU and returns a GGUF that the model manager installs.

Stock models stay fully supported. Nothing here is required to run Jarvis.

## 2. What the 2026-11-25 → 11-29 rounds proved

The pipeline was LoRA → merge → GGUF Q4_K_M, with no runtime adapters. It ran on RunPod and was scored
against held-out sets that never entered training: blind set D has 286 scenarios, each run 3 times,
and a scenario counts only if all 3 pass. "Routing" is the 113 routing cases; "hard fixtures" are the
ccsuite computer cases.

| Model | Blind D (stock → tuned) | Routing | Computer (hard fixtures) |
|---|---|---|---|
| TM1 | 2026-11-29 | TQ1 training data | **(a) Made-up scenarios only.** A teacher model on the rented GPU writes requests from the node's tool definitions and answers them. Each answer is checked against the expected call before it is used. Only tool definitions leave the box. Household logs are left out of v1; an opt-in to add them may come later. |
| TM2 | 2026-11-29 | TQ2 scope | **(c) Voice commands in v1, computer control as a fast follow (the user's word).** A v1 job trains the household's commands on top of our published tuned build, so it keeps our computer-control gains. Before v1 ships, measure that a second round on a tuned build keeps them (hard fixtures stay at the build's score). The follow-up adds computer runs collected on one of the household's desktop agents (§2: only the model's own verified desktop runs helped). |
| TM3 | 2026-11-29 | TQ3 quality gate (**superseded by TM7**) | **(c) Strict by default, with an override.** Every job writes a separate held-out set from the same tool definitions, never trained on. It runs that set 3 times on the new model and 3 times on the starting model. **Pass** = no scenario the starting model passed 3/3 fails 3/3 on the new model, and the all-pass total does not drop. A passing model installs in one click. A failing model lists the regressed scenarios, and installing it needs an explicit "Install anyway" step with a warning. Installing never activates: the current model stays until the superuser picks the new one. |
| TM4 | 2026-11-29 | TQ4 where jobs run | **RunPod only, for now.** Jobs use the GPU setups measured in the 11-25 → 11-29 rounds. Local training may come later for large cards (about 48 GB or more). It would need its own measurement, and must not take the household's models offline unannounced. |
| TM5 | 2026-11-29 | TQ5 spend control | **(b) Estimate, confirm, plus a hard cap.** Before starting, the job shows an estimated cost and time, and the superuser confirms. The cap defaults to 1.5× the estimate and is editable before start. On reaching it the job stops, the pod is terminated, nothing is installed, and the page says what step it was on. **Requirement (not a question):** a pod must not keep billing if jarvisd dies or the box goes offline, so a limit must hold on RunPod's side too. The in-pod self-terminate never worked in the 11-26 rounds, so this needs a real test. **Tested 2026-12-01:** the 11-26 timer was started over SSH, whose session lacks the container's env, so it ran `runpodctl remove pod ""` with no API key. With `RUNPOD_POD_ID` and the pod's own `RUNPOD_API_KEY` read from PID 1, a pod armed for 60 s removed itself within 70 s. The job image arms it from its own startup command. |
| TM6 | 2026-11-29 | TQ6 who trains | **Household admins can train, one adapter per node, swapped in at runtime** (user: "each node should be able to be fine tuned against and generate an adapter for each and then hot swap them in"). A household admin trains for their own household's nodes, using a RunPod token stored as a household secret setting (the AD6 Twilio pattern). The job returns a LoRA adapter, not a merged model. The engine loads every node's adapter and applies the right one to each request by the node the request comes from. This brings back the per-node adapter concept that llm-proxy had and PLAN §7 cut, and it replaces §4's "nothing changes at runtime". The new job routes sit at the household-admin tier, so the PR holds for the user's review. Rules that follow (not separate questions): an adapter is bound to the exact base model file (sha) it was trained on, and on a mismatch it is not applied and the node shows "needs retraining"; the base must be a model already in a slot and on the proven list; in v1 adapters apply to that node's voice tool calls only (TM2). |
| TM7 | 2026-11-29 | TQ7 publish bar, and TM3 revised | **No pass/fail bar: run the benchmark, show the results, let the user choose** (user: "just run the benchmark, show the results and ask the user if they want to use the new adapter"). Published builds ship with their benchmark scores against stock (blind D, routing, computer fixtures) on the model card and in the catalogue. A household job ends by showing its held-out results against the starting model, with any regressed scenarios listed, and asks whether to switch the node to the new adapter. **This replaces TM3's strict gate and its "Install anyway" step.** |
| TM8 | 2026-11-29 | TQ8 wizard default | *Superseded 2026-12-08: the tuned 4B and 8B are recommended ([decision](../decisions/2026-12-08-tuned-builds-recommended.md)).* **(c) Recommend stock for now.** Tuned builds are listed beside their stock model with their scores. The wizard's recommendation switches to a tuned build only after the user has used that build day to day on their own install; the switch is a catalogue change. |
| TM9 | 2026-11-29 | TQ9 pod code | **(b) Our own pinned pod image on GHCR**, as long as it doesn't drastically slow CI/CD (user). The image holds the pipeline scripts and every dependency at the versions that worked (torch 2.8, fla 0.4.0, llama.cpp b11457 converter), and each jarvisd release names the exact tag it expects. To keep CI fast, the image is built by a separate workflow, only when its inputs change (path filter on the image directory) or on release; PR CI never builds it. Its first push to GHCR waits for the user's OK. |
| Qwen3 4B | 175 → 198 | 87 → 92 | not run |
| Qwen3 8B | 188 → 206 | 98 → 98 | not run |
| Qwen3.5 9B (v3) | 206 → 238 | 98 (training data) | 12/15 (stock 11) |
| Gemma 4 12B | 257 → 256 | 108 → 108 | 11/15 with the #717/#718 fixes (stock 5) |

Lessons that shape B:

- **The gain comes from teacher answers to the cases the student fails.** A model trained only on its
  own passing answers barely moves (the 12B went 257 → 256).
- **Computer-control data from browser-only teacher runs made computer control worse.** It took v2
  from 26/30 down to 14/30. Only the model's own verified desktop runs helped, and those need a real
  desktop agent, not a pod.
- **Every base model has traps:** a learning rate that diverges, chat-template quirks, converter
  versions, and token leaks from the teacher. A household run can only offer base models we have
  already proven.
- **Cost:** a 4B or 8B round is about $1–3 on an A40. A 9B or 12B is about $5–20 on an H100,
  including evaluation.

## 3. Pieces that already exist

- **Catalogue:** `internal/modules/llm/models/catalog.json`, which downloads from Hugging Face. Fit,
  the prompt provider and the template are already per entry.
- **Command library source:** cc's `report_tools`, reached at `GET /mobile/nodes/{id}/tools`. It works
  for both Pi and desktop nodes.
- **Pipeline:** `scripts/finetune/{pod.py,teacher.sh,grade.py,build_dataset.py,train.py,variants.py}`
  on branch `ft/baseline`, not on main yet. These are Python plus shell scripts run by hand.
- **Prior art for a job page:** jarvis-llm-proxy-api `api/pipeline_routes.py` and
  `services/pipeline_service.py`. They cover build, status, cancel, log stream and artifacts.

## 4. Decided upstream (not re-asked)

- **Distribution:** tuned models are public on Hugging Face, published only once they handle requests
  well. The user decided this for the 1.7B on 2026-11-10; this spec extends it to the tuned builds.
- **Form:** our published builds (A) are LoRA merged into a GGUF catalogue model. Household training (B) produces per-node runtime adapters instead (TM6).
- **Training compute:** RunPod, using the user's own token.
- **"Node" includes desktop agents:** the command library comes from any node's reported tools.

## 5. Design

Folded from TM1–TM9 and the TQ10 measurements (§6).

**A. Published builds.** The tuned builds are LoRA merged into GGUF Q4_K_M, published on Hugging
Face with their scores against stock on the model card (TM7), and added to `catalog.json` beside
their stock model, with the same template, prompt provider and fit. Only the 4B and 8B are published
(`alexberardi/jarvis-qwen3-4b-GGUF`, `alexberardi/jarvis-qwen3-8b-GGUF`): the 12B gained nothing on
voice and the 9B missed its gates. The wizard recommends the tuned 4B and 8B over stock, which stays
installable ([decision 2026-12-08](../decisions/2026-12-08-tuned-builds-recommended.md), superseding
TM8).

**B. Household adapters.**

1. **Start.** A household admin opens a node and picks **Train for this node**. The base is the
   model in the slot that serves the node's voice calls, and it must be on the proven list. The
   household's RunPod token is a household secret setting. The page shows an estimate of cost and
   time, and an editable cap that defaults to 1.5× the estimate (TM5). The admin confirms.
2. **Data.** jarvisd sends the node's reported tools (`GET /mobile/nodes/{id}/tools`) and nothing
   else (TM1).
3. **Pod.** jarvisd creates a pod from our pinned GHCR image (TM9). On the pod, the teacher writes
   training scenarios and a separate held-out set from the tools, answers them, and grades every
   answer against the expected call. The student base is then trained on the graded answers. A limit
   that holds on RunPod's side stops billing if jarvisd goes away (TM5).
4. **Evaluate.** The held-out set runs 3 times on the base and 3 times on base plus adapter (TM3's
   method), with the adapter applied per request exactly as it will run, never merged (TQ10).
5. **Result.** jarvisd downloads the adapter (GGUF LoRA), terminates the pod, and shows the results
   with any regressed scenarios and the measured slowdown. It asks whether to switch the node to the new
   adapter (TM7).
6. **Runtime.** The engine loads each node's active adapter and applies it per request, by the node
   the request comes from. In v1 that means voice tool calls only (TM2). An adapter is bound to its
   base file's sha, and on a mismatch it is skipped and the node shows "needs retraining" (TM6).
   The engine starts with every active adapter loaded at scale 0. It restarts when a node's
   adapter changes, because llama-server can't load one while running. Every request sends the
   `lora` field. The most active nodes get their own slot (`id_slot`) when memory allows, so
   switching between nodes doesn't reprocess the prompt; other nodes share a slot (TQ10).

**How it is built (slice 3).** The pod image is `scripts/finetune/image/` (`ghcr.io/alexberardi/jarvis-finetune:<jarvisd
version>`, published by `finetune-image.yml` on a release tag or by hand): this checkout with its builds warmed, the
trainer's pinned packages and llama.cpp b11457's converter. Its entrypoint arms the pod's own limit first
(`JOB_MAX_SECONDS`, the cap's time at the pod's price), then serves `agent.py` on port 8000. jarvisd reaches the
agent through RunPod's HTTPS proxy with a per-job token, not SSH: it sends `job.json` and the node's tools, starts
`job.sh`, polls its status, and downloads `report.json` and `adapter.gguf` into `<home>/adapters/`. cc's runner
(`internal/modules/cc/adapter_jobs.go`, every 30 s) also stops a job at the cap, and terminates the pod of any job
that ended, retrying until RunPod lets it go. The proven list is `finetune.Students` (qwen3-4b so far). Routes, all
household admin: `GET|DELETE /api/v0/households/{household_id}/nodes/{node_id}/adapter`, and under it
`POST estimate`, `POST jobs`, `POST jobs/{job_id}/cancel`, `POST jobs/{job_id}/activate`. The token is the household
setting `finetune.runpod_token` (write-only).

**First real run (2026-12-03).** One job through these routes on a sandbox, for a simulated node with 19 tools on
Qwen3 4B: 63 min on an A40 (estimate 69), about $0.62 (estimate $0.68, cap $1.01). Held-out runs went from 184 to
210 of 228, with one regression (`act_on_items` on "finish the whole list": 2/3 → 0/3); median turn 0.60 → 0.68 s.
The pod was gone afterwards. Activated, the engine restarted with `--lora`; a turn from that node ran at scale 1 and
one from another node at scale 0. The cap stop and the in-image watchdog were not exercised (the job ended first).

**The page (slice 4).** `web/admin/src/pages/NodeTuningPage.tsx` at `/nodes/{id}/tuning`, linked as **Tuned model**
from a node's card on the household's Nodes page for a household admin. It shows what the node uses now (switch back
to the model as it is), why the household model can't be trained when it isn't on the proven list, the RunPod key
form, the estimate with an editable spending limit (at least the estimate, at most $50), the running job's step,
time and spend with Stop, and past jobs with their scores, regressions and **Use this one**.

**Follow-ups:** computer-control training from runs collected on the household's desktop agent
(TM2's fast follow); local GPUs (TM4).

**Access:** the new job and adapter routes are household-admin tier, scoped to the admin's own
household's nodes, with tier expectations in the same PR. That PR holds for the user's review.

## 6. Questions

Asked one at a time. Each answer is recorded here as TM1, TM2, and so on, then folded into §5.

### Decisions

| # | Date | Question | Decision |
|---|---|---|---|

### Queue

Empty. TQ10 was measured on all four bases (below).

### TQ10 findings, Qwen3 4B (2026-11-29, dev box, CPU)

llama-server b11457 (the engine's release, CPU build) ran the stock `Qwen3-4B-Q4_K_M.gguf` with the
q4b-v1 adapter converted to an f16 GGUF LoRA (66 MB) by b11457's `convert_lora_to_gguf.py`. The test
replayed 12 saved 4B prompts (each about 3.7k tokens) at temperature 0. These are training prompts,
so they show whether the adapter is applied, not how good the model is. Evidence is in
`~/jarvis-ft/jarvis-models/tq10/` (local).

- **It applies, and matches the merged build.** With the per-request field set
  (`"lora": [{"id": 0, "scale": 1}, …]`), output matched the merged tuned GGUF on 11 of 12 prompts.
  It fixed all 3 of stock's mistakes (device name, a direct answer instead of `recall`, a timer
  read as ambient chatter). The 12th prompt differed in a small-talk reply: base Q4 plus an f16 LoRA
  is not the same numbers as merging first and quantizing after.
- **Two adapters cost about 130 MB of memory.** Generation was about 11% slower with the adapter on
  (12.0 vs 13.5 tok/s on CPU).
- **The engine can't load an adapter while running.** `--lora-init-without-apply` plus
  `POST /lora-adapters` and the per-request field only change the scale of adapters loaded at
  start, so adding or replacing a node's adapter means an engine restart. The listing reports scale
  1.0 even with `--lora-init-without-apply`, so every request must send the `lora` field
  explicitly.
- **Switching adapters drops the prompt cache.** On one slot, any change of adapter (or back to
  none) reprocessed the full ~3.7k-token prompt: about 35 s on CPU, versus about 2 s with the cache
  kept.
- **One slot per adapter keeps each cache.** With `-np 2`, each adapter's requests pinned to its own
  slot by `id_slot`, and alternating requests, every repeat reused its cache (1 new prompt token).
  The cost is one KV cache per slot: about 1.2 GB per 8k context on the 4B. So a GPU fits only a few
  per-node slots, and the rest share a slot and pay the reprocess.

These findings are folded into §5 B.6.

### TQ10 findings, Qwen 3.5 9B and Gemma 4 12B (2026-11-29, A40 pod, CUDA)

llama-server b11457 (the CUDA release) ran the catalogue's stock GGUFs at their pinned revisions,
each with two copies of its adapter: v3 for the 9B (87 MB, including the linear-attention
`in_proj_*`/`out_proj`) and g12-v1 for the 12B (131 MB). Both were converted locally by b11457's
`convert_lora_to_gguf.py`, and every adapter tensor converted (496 and 656). The test replayed 12
saved training prompts per model with the catalogue's chat template (the 9B with jarvisd's system
folding), at temperature 0. The merged tuned builds ran the same prompts on the dev box's CPU as the
reference. The pod ran about 25 minutes (about $0.25). Evidence is in
`~/jarvis-ft/jarvis-models/tq10/pod/` (local).

| | 9B | 12B |
|---|---|---|
| Output with the adapter on, matching the merged build (GPU vs CPU, see below) | 11/12 (the other differs only in wording) | 6/12 |
| Stock run vs stock rerun (noise) | 12/12 | 10/12 |
| VRAM, two adapters loaded | +168 MB (5,901 → 6,069) | +252 MB (8,437 → 8,689) |
| Generation, adapter on vs off (rough) | 68 vs 84 tok/s (−20%) | 46 vs 58 tok/s (−21%) |
| Prompt reading, adapter on vs off (rough) | 2,650 vs 3,580 tok/s (−26%) | 1,680 vs 2,300 tok/s (−27%) |
| Adapter switch on one slot (full reprocess) | ~2.5 s for ~5.5k tokens | ~3.5–5 s for ~4.6–7k tokens |
| Same adapter again, cached | ~0.5–0.9 s | ~0.6–1.2 s |
| One slot per adapter (`id_slot`) | repeats reuse their cache (4 new tokens) | repeats reuse their cache (1 new token) |

- **The mechanism works on all four bases.** On the 9B, the adapter at runtime behaves like the
  merged build.
- **On the 12B, adapter vs merged build is unresolved.** They matched on 6 of 12 prompts, but the
  comparison is confounded: the adapter ran on the pod's GPU and the merged build on the dev box's
  CPU, and the 12B's own GPU reruns already differed on 2 of 12. Most differences are wording; one
  changed behavior ("set a timer for seven o'clock": `reminder` with the adapter, as in stock;
  `set_timer` merged). The cause is not established. A same-GPU comparison (merged and adapter on
  one card, several runs) would settle it; until then the rule stands that **a job benchmarks the
  adapter exactly as it will run (stock GGUF plus a per-request LoRA), never a merged build** (§5
  B.4 already does).
- **Speed figures are rough.** They come from one run of 12 prompts with differing output lengths
  and no warm-up control, so the 20–27% slowdown is an indication, not a measurement. In seconds it
  is about +0.2 s per call on the 9B and +0.3 s on the 12B for a typical voice turn. The job's
  result page shows the slowdown it measured itself, next to the scores (TM7).
