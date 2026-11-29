# Spec: Jarvis-tuned models in the admin panel

Status: **draft, in interview** (started 2026-11-29). Questions are asked one at a time; the queue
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
| TM5 | 2026-11-29 | TQ5 spend control | **(b) Estimate, confirm, plus a hard cap.** Before starting, the job shows an estimated cost and time, and the superuser confirms. The cap defaults to 1.5× the estimate and is editable before start. On reaching it the job stops, the pod is terminated, nothing is installed, and the page says what step it was on. **Requirement (not a question):** a pod must not keep billing if jarvisd dies or the box goes offline, so a limit must hold on RunPod's side too. The in-pod self-terminate never worked in the 11-26 rounds, so this needs a real test. |
| TM6 | 2026-11-29 | TQ6 who trains | **Household admins can train, one adapter per node, swapped in at runtime** (user: "each node should be able to be fine tuned against and generate an adapter for each and then hot swap them in"). A household admin trains for their own household's nodes, using a RunPod token stored as a household secret setting (the AD6 Twilio pattern). The job returns a LoRA adapter, not a merged model. The engine loads every node's adapter and applies the right one to each request by the node the request comes from. This brings back the per-node adapter concept that llm-proxy had and PLAN §7 cut, and it replaces §4's "nothing changes at runtime". The new job routes sit at the household-admin tier, so the PR holds for the user's review. Rules that follow (not separate questions): an adapter is bound to the exact base model file (sha) it was trained on, and on a mismatch it is not applied and the node shows "needs retraining"; the base must be a model already in a slot and on the proven list; in v1 adapters apply to that node's voice tool calls only (TM2). |
| TM7 | 2026-11-29 | TQ7 publish bar, and TM3 revised | **No pass/fail bar: run the benchmark, show the results, let the user choose** (user: "just run the benchmark, show the results and ask the user if they want to use the new adapter"). Published builds ship with their benchmark scores against stock (blind D, routing, computer fixtures) on the model card and in the catalogue. A household job ends by showing its held-out results against the starting model, with any regressed scenarios listed, and asks whether to switch the node to the new adapter. **This replaces TM3's strict gate and its "Install anyway" step.** |
| TM8 | 2026-11-29 | TQ8 wizard default | **(c) Recommend stock for now.** Tuned builds are listed beside their stock model with their scores. The wizard's recommendation switches to a tuned build only after the user has used that build day to day on their own install; the switch is a catalogue change. |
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

Folded from TM1–TM9. TQ10 is still open and could change this section.

**A. Published builds.** The 4B, 8B, 9B and 12B tuned builds are LoRA merged into GGUF Q4_K_M,
published on Hugging Face with their scores against stock on the model card (TM7), and added to
`catalog.json` beside their stock model, with the same template, prompt provider and fit. The wizard
keeps recommending stock (TM8). Before publishing, the 4B and 8B get a computer-fixtures run so every
card has the same columns.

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
   method).
5. **Result.** jarvisd downloads the adapter (GGUF LoRA), terminates the pod, and shows the results
   with any regressed scenarios. It asks whether to switch the node to the new adapter (TM7).
6. **Runtime.** The engine loads each node's active adapter and applies it per request, by the node
   the request comes from. In v1 that means voice tool calls only (TM2). An adapter is bound to its
   base file's sha, and on a mismatch it is skipped and the node shows "needs retraining" (TM6).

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

10. **TQ10 (technical, measure before building): runtime adapters on our bases.** Does llama-server
    b11457's per-request `lora` field work with GGUF LoRAs for Qwen3 4B/8B, Qwen 3.5 9B (hybrid
    linear attention) and Gemma 4 12B? What does it cost in speed and memory per adapter? Does adding
    an adapter need an engine restart (it is believed to)? Is per-request switching fast enough for
    voice? This decides whether TM6 is buildable as stated.
