#!/usr/bin/env python3
"""LoRA fine-tune of a catalogue model on build_dataset.py examples, rendered exactly as jarvisd
serves them: system messages folded (internal/modules/llm/fold.go) when the catalogue flags the
model, then the catalogue's chat template with the call's own tools and chat_template_kwargs.
Loss is on the reply only, with logits computed for the reply alone. One example per sequence: Qwen 3.5's linear-attention layers ignore
attention masks, so the 1.7B's 4D-mask packing doesn't carry over.

  train.py --model HF_DIR --template qwen3.5.jinja --data train.jsonl --out DIR [--fold] [--epochs 2]
  train.py --model HF_DIR --merge ADAPTER_DIR --out DIR   # merge a saved adapter (train.py does it too)
  train.py --selftest            # the fold port against fold.go's rules; needs no model

Convert the merged model with the llama.cpp release jarvisd's engine runs (its engines/llama-server/bNNNNN
directory): a newer convert_hf_to_gguf.py names Qwen 3.5's tensors differently (ssm_beta, b11457).
"""
import argparse, json, math, random, time

FOLD_OPEN, FOLD_CLOSE, FOLD_SEP, PRIME = "<system>\n", "\n</system>", "\n\n", "Hi."


def text_of(c):
    return c if isinstance(c, str) else "".join(p.get("text", "") for p in c or [] if p.get("type") == "text")


def with_text(m, s, prepend):
    m, c = dict(m), m.get("content")
    if c is None:
        m["content"] = s.strip()
    elif isinstance(c, str):
        m["content"] = s + c if prepend else c + s
    else:
        part = [{"type": "text", "text": s}]
        m["content"] = part + c if prepend else c + part
    return m


def fold(msgs):
    """Port of llm.FoldSystemMessages."""
    out, start, run = [], 0, []
    if msgs and msgs[0]["role"] == "system":
        out, start = [msgs[0]], 1
    block = lambda: FOLD_OPEN + FOLD_SEP.join(run) + FOLD_CLOSE
    for m in msgs[start:]:
        if m["role"] == "system":
            run.append(text_of(m.get("content")))
            continue
        if m["role"] == "user" and run:
            out.append(with_text(m, block() + FOLD_SEP, True)); run = []
            continue
        if run:
            if out and out[-1]["role"] == "user":
                out[-1] = with_text(out[-1], FOLD_SEP + block(), False)
            else:
                out.append({"role": "user", "content": block()})
            run = []
        out.append(m)
    if run:
        if out and out[-1]["role"] == "user":
            out[-1] = with_text(out[-1], FOLD_SEP + block(), False)
        else:
            out.append({"role": "user", "content": block()})
    return out if any(m["role"] == "user" for m in out) else out + [{"role": "user", "content": PRIME}]


def selftest():
    S = lambda t: {"role": "system", "content": t}
    U = lambda t: {"role": "user", "content": t}
    A = {"role": "assistant", "content": "ok"}
    assert fold([S("p"), S("a"), U("q")]) == [S("p"), U("<system>\na\n</system>\n\nq")]
    assert fold([S("p"), U("q"), S("a"), S("b")]) == [S("p"), U("q\n\n<system>\na\n\nb\n</system>")]
    assert fold([S("p"), U("q"), A, S("a"), A]) == [S("p"), U("q"), A, U("<system>\na\n</system>"), A]
    assert fold([S("p")]) == [S("p"), U("Hi.")]
    print("selftest ok")


def expand_gva_heads():
    """flash-linear-attention 0.4 (the newest that runs on torch 2.8's triton 3.4) has no grouped value
    heads and returns NaN for Qwen 3.5's 16 query/key heads over 32 value heads; transformers' torch
    fallback is correct but ~25 s a step on an A40. Repeat q and k per value head, as that fallback does."""
    import sys
    for mod in [m for n, m in list(sys.modules.items()) if n.endswith("modeling_qwen3_5")]:
        fast = mod.torch_chunk_gated_delta_rule
        if getattr(fast, "__wrapped__", None) is None or getattr(fast, "_gva", False):
            continue  # no fast kernel installed, or already patched

        def rule(q, k, v, *args, _fast=fast, **kw):
            r = v.shape[2] // q.shape[2]
            return _fast(q.repeat_interleave(r, 2), k.repeat_interleave(r, 2), v, *args, **kw) if r > 1 else _fast(q, k, v, *args, **kw)
        rule._gva = True
        mod.torch_chunk_gated_delta_rule = rule


def save_merged(model, base, out):
    """The merged model, plus every base tensor transformers didn't load: Qwen 3.5's multi-token
    prediction layer (mtp.*) isn't in the model class, and llama.cpp wants it (blk.32). LoRA never
    touched those, so the base's are exact."""
    import glob, os, shutil
    from safetensors import safe_open
    from safetensors.torch import save_file
    model.save_pretrained(out, safe_serialization=True)
    have = set()
    for f in glob.glob(os.path.join(out, "*.safetensors")):
        with safe_open(f, "pt") as st:
            have |= set(st.keys())
    extra = {}
    for f in sorted(glob.glob(os.path.join(base, "*.safetensors"))):
        with safe_open(f, "pt") as st:
            extra.update({k: st.get_tensor(k) for k in st.keys() if k not in have})
    if extra:
        save_file(extra, os.path.join(out, "model-extra.safetensors"), metadata={"format": "pt"})
        idx = os.path.join(out, "model.safetensors.index.json")
        if os.path.exists(idx):
            j = json.load(open(idx)); j["weight_map"].update({k: "model-extra.safetensors" for k in extra})
            json.dump(j, open(idx, "w"), indent=1)
        elif os.path.exists(os.path.join(out, "model.safetensors")):
            wm = {k: "model.safetensors" for k in have} | {k: "model-extra.safetensors" for k in extra}
            json.dump({"metadata": {}, "weight_map": wm}, open(idx, "w"), indent=1)
    for f in os.listdir(base):  # tokenizer, processor and template files as the base has them
        src = os.path.join(base, f)
        if os.path.isfile(src) and not f.endswith((".safetensors", ".safetensors.index.json")) and not os.path.exists(os.path.join(out, f)):
            shutil.copy(src, out)
    print(f"merged into {out}; {len(extra)} base tensors kept as they were", flush=True)


def images_of(msgs):
    """The data URLs of a request's images, in message order (as the template places them)."""
    return [p["image_url"]["url"] for m in msgs if isinstance(m.get("content"), list)
            for p in m["content"] if p.get("type") == "image_url"]


def load_model(path, torch, vision=False):
    from transformers import AutoModelForCausalLM
    if vision:  # the text-only class drops the vision tower, and pixel_values with it
        from transformers import AutoModelForImageTextToText
        return AutoModelForImageTextToText.from_pretrained(path, torch_dtype=torch.bfloat16)
    try:
        return AutoModelForCausalLM.from_pretrained(path, torch_dtype=torch.bfloat16)
    except ValueError:  # Qwen3_5ForConditionalGeneration is a vision model: the image-text class loads it
        from transformers import AutoModelForImageTextToText
        return AutoModelForImageTextToText.from_pretrained(path, torch_dtype=torch.bfloat16)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--model"); ap.add_argument("--template"); ap.add_argument("--data"); ap.add_argument("--out")
    ap.add_argument("--fold", action="store_true", help="the catalogue's fold_system_messages")
    ap.add_argument("--epochs", type=float, default=2)
    ap.add_argument("--lr", type=float, default=1e-4)
    ap.add_argument("--rank", type=int, default=16)
    ap.add_argument("--max-len", type=int, default=16384, help="longer examples are dropped (and counted)")
    ap.add_argument("--no-checkpointing", action="store_true", help="faster; the longest example runs first, so an OOM shows at once")
    ap.add_argument("--no-merge", action="store_true", help="save the adapter only (a node adapter runs unmerged)")
    ap.add_argument("--merge", metavar="ADAPTER", help="merge this saved adapter into --model, write --out, and stop")
    ap.add_argument("--selftest", action="store_true")
    ap.add_argument("--render", help="write each example's rendered prompt and reply here (JSONL) and stop: "
                    "to compare with llama-server's /apply-template before training")
    a = ap.parse_args()
    if a.selftest:
        return selftest()
    import torch
    from transformers import AutoTokenizer
    import transformers.models.qwen3_5.modeling_qwen3_5  # noqa: F401  (so expand_gva_heads finds it)
    from peft import LoraConfig, get_peft_model

    if a.merge:
        from peft import PeftModel
        from safetensors import safe_open
        with safe_open(a.merge + "/adapter_model.safetensors", "pt") as st:  # trained on the image-text class?
            vision = any(".language_model." in k for k in st.keys())
        return save_merged(PeftModel.from_pretrained(load_model(a.model, torch, vision), a.merge).merge_and_unload(), a.model, a.out)
    tok = AutoTokenizer.from_pretrained(a.model)
    tmpl = open(a.template).read()

    def call(t):  # arguments as a dict, as llama-server parses them: the template renders each parameter itself
        args = t["function"].get("arguments") or "{}"
        return {"type": "function", "function": {"name": t["function"]["name"],
                                                 "arguments": json.loads(args) if isinstance(args, str) else args}}

    def encode(ex):
        msgs = fold(ex["messages"]) if a.fold else ex["messages"]
        msgs = [dict(m, tool_calls=[call(t) for t in m["tool_calls"]]) if m.get("tool_calls") else m for m in msgs]
        kw = dict(tools=ex.get("tools"), chat_template=tmpl, tokenize=False, **(ex.get("chat_template_kwargs") or {}))
        prompt = tok.apply_chat_template(msgs, add_generation_prompt=True, **kw)
        answer = {"role": "assistant", "content": ex["target"]}
        if ex.get("tool_calls"):
            answer["tool_calls"] = [call(t) for t in ex["tool_calls"]]
        full = tok.apply_chat_template(msgs + [answer], **kw)
        # The engine continues from the generation prompt, so the reply is trained after it. Gemma 4's
        # prompt ends in an empty thought block (thinking off) that its rendered assistant turn leaves
        # out: keep the turn's header, which both share, and take the reply after it.
        base = tok.apply_chat_template(msgs, add_generation_prompt=False, **kw)
        assert prompt.startswith(base) and full.startswith(base), "template renders the history differently"
        gen, turn = prompt[len(base):], full[len(base):]
        head = next((i for i in range(min(len(gen), len(turn))) if gen[i] != turn[i]), min(len(gen), len(turn)))
        if head < len(gen):  # diverged inside the header's tail: cut at its last line, never mid-token
            head = gen.rfind("\n", 0, head) + 1
        # after a tool result Gemma 4 continues the open model turn: no new header, the prompt adds nothing
        assert head > 0 or not gen, "the assistant turn shares no header with the generation prompt"
        full = prompt + turn[head:]
        if a.render:
            rendered.append({"messages": msgs, "tools": ex.get("tools"), "kwargs": ex.get("chat_template_kwargs"),
                             "prompt": prompt, "reply": full[len(prompt):]})
        urls = images_of(msgs)
        if urls:  # the processor expands each <|image_pad|> to the image's patch count; pixels are made per step
            p, c, _ = vision_inputs(prompt, full.rstrip("\n"), urls)
            return p, c, (prompt, full.rstrip("\n"), urls)
        p = tok(prompt, add_special_tokens=False).input_ids
        c = tok(full[len(prompt):].rstrip("\n"), add_special_tokens=False).input_ids
        return p, c, None

    proc = None

    def vision_inputs(prompt, full, urls):
        nonlocal proc
        import base64, io
        from PIL import Image
        from transformers import AutoProcessor
        proc = proc or AutoProcessor.from_pretrained(a.model)
        imgs = [Image.open(io.BytesIO(base64.b64decode(u.split(",", 1)[1]))).convert("RGB") for u in urls]
        p = proc(text=[prompt], images=imgs, return_tensors="pt")
        f = proc(text=[full], images=imgs, return_tensors="pt")
        ids = f.input_ids[0].tolist()
        n = p.input_ids.shape[1]
        assert ids[:n] == p.input_ids[0].tolist(), "image expansion is not prefix-stable"
        # mm_token_type_ids (newer transformers) places the multimodal RoPE; pass whatever it returns
        return ids[:n], ids[n:], {k: v for k, v in f.items() if k not in ("input_ids", "attention_mask")}

    data, dropped, rendered = [], 0, []
    for ex in map(json.loads, open(a.data)):
        p, c, vis = encode(ex)
        if len(p) + len(c) > a.max_len:
            dropped += 1
        else:
            data.append((p, c, vis))
    print(f"{len(data)} examples, {dropped} over {a.max_len} tokens dropped; "
          f"mean {sum(len(p) + len(c) for p, c, _ in data) / max(1, len(data)):.0f} tokens", flush=True)
    if a.render:
        open(a.render, "w").writelines(json.dumps(r) + "\n" for r in rendered)
        return

    expand_gva_heads()
    dev = "cuda" if torch.cuda.is_available() else "cpu"  # cpu: a tiny model's smoke test
    model = load_model(a.model, torch, vision=any(v for _, _, v in data)).to(dev)
    if not a.no_checkpointing:
        model.gradient_checkpointing_enable(gradient_checkpointing_kwargs={"use_reentrant": False})
    model.enable_input_require_grads()
    # Every linear layer of the language model (attention, linear attention, MLP); not the vision or audio
    # towers (Gemma 4's unified model has both), their projectors, or lm_head.
    towers = ("visual", "vision", "audio", "embed_vision", "embed_audio")
    targets = sorted({n.split(".")[-1] for n, m in model.named_modules() if isinstance(m, torch.nn.Linear)
                      and not any(t in n for t in towers) and not n.endswith("lm_head")})
    print("lora targets", targets, flush=True)
    model = get_peft_model(model, LoraConfig(r=a.rank, lora_alpha=2 * a.rank, lora_dropout=0.05,
                                             task_type="CAUSAL_LM", target_modules=targets,
                                             exclude_modules=r".*(visual|vision|audio).*"))
    model.print_trainable_parameters()

    steps = math.ceil(len(data) * a.epochs)
    opt = torch.optim.AdamW([p for p in model.parameters() if p.requires_grad], lr=a.lr, weight_decay=0.0)
    warm = max(1, steps // 20)
    sched = torch.optim.lr_scheduler.LambdaLR(
        opt, lambda s: min(1, (s + 1) / warm) * 0.5 * (1 + math.cos(math.pi * min(1, s / steps))))
    order, rng, t0, run = list(range(len(data))), random.Random(0), time.time(), []
    model.train()
    for step in range(steps):
        if step % len(data) == 0:
            rng.shuffle(order)
            if step == 0:  # the longest first: its memory peak shows in the first step
                i = max(order, key=lambda j: len(data[j][0]) + len(data[j][1]))
                order.remove(i); order.insert(0, i)
        p, c, vis = data[order[step % len(data)]]
        ids = torch.tensor([p + c]).to(dev)
        extra = {}
        if vis:
            _, _, px = vision_inputs(*vis)
            extra = {k: v.to(dev, torch.bfloat16) if v.is_floating_point() else v.to(dev) for k, v in px.items()}
        # Logits only where the reply is predicted: the whole sequence's are vocab (248k) x length in
        # fp32, 9.5 GiB at 10k tokens, which ran an A40 out of memory.
        logits = model(input_ids=ids, logits_to_keep=len(c) + 1, **extra).logits[0, :-1].float()
        loss = torch.nn.functional.cross_entropy(logits, ids[0, -len(c):])
        loss.backward()
        torch.nn.utils.clip_grad_norm_(model.parameters(), 1.0)
        opt.step(); sched.step(); opt.zero_grad(set_to_none=True)
        run.append(loss.item())
        if step % 20 == 0 or step == steps - 1:
            el = time.time() - t0
            print(f"step {step + 1}/{steps} loss {sum(run[-20:]) / len(run[-20:]):.4f} lr {sched.get_last_lr()[0]:.2e} "
                  f"{el / 60:.1f}m eta {el / (step + 1) * (steps - step - 1) / 60:.1f}m "
                  f"mem {torch.cuda.max_memory_allocated() / 2**30 if dev == 'cuda' else 0:.1f}G", flush=True)
    model.save_pretrained(a.out)
    if not a.no_merge:
        tok.save_pretrained(a.out + "/merged")
        save_merged(model.merge_and_unload(), a.model, a.out + "/merged")
    print("saved", a.out)


if __name__ == "__main__":
    main()
