#!/usr/bin/env python3
"""LoRA fine-tune of a catalogue model on build_dataset.py examples, rendered exactly as jarvisd
serves them: system messages folded (internal/modules/llm/fold.go) when the catalogue flags the
model, then the catalogue's chat template with the call's own tools and chat_template_kwargs.
Loss is on the reply only. One example per sequence: Qwen 3.5's linear-attention layers ignore
attention masks, so the 1.7B's 4D-mask packing doesn't carry over.

  train.py --model HF_DIR --template qwen3.5.jinja --data train.jsonl --out DIR [--fold] [--epochs 2]
  train.py --selftest            # the fold port against fold.go's rules; needs no model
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


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--model"); ap.add_argument("--template"); ap.add_argument("--data"); ap.add_argument("--out")
    ap.add_argument("--fold", action="store_true", help="the catalogue's fold_system_messages")
    ap.add_argument("--epochs", type=float, default=2)
    ap.add_argument("--lr", type=float, default=1e-4)
    ap.add_argument("--rank", type=int, default=16)
    ap.add_argument("--max-len", type=int, default=16384, help="longer examples are dropped (and counted)")
    ap.add_argument("--selftest", action="store_true")
    a = ap.parse_args()
    if a.selftest:
        return selftest()
    import torch
    from transformers import AutoModelForCausalLM, AutoTokenizer
    from peft import LoraConfig, get_peft_model

    tok = AutoTokenizer.from_pretrained(a.model)
    tmpl = open(a.template).read()

    def encode(ex):
        msgs = fold(ex["messages"]) if a.fold else ex["messages"]
        kw = dict(tools=ex.get("tools"), chat_template=tmpl, tokenize=False, **(ex.get("chat_template_kwargs") or {}))
        prompt = tok.apply_chat_template(msgs, add_generation_prompt=True, **kw)
        answer = {"role": "assistant", "content": ex["target"]}
        if ex.get("tool_calls"):  # arguments as a dict: the template renders each parameter itself
            answer["tool_calls"] = [{"type": "function", "function": {"name": t["function"]["name"],
                                     "arguments": json.loads(t["function"]["arguments"] or "{}")}} for t in ex["tool_calls"]]
        full = tok.apply_chat_template(msgs + [answer], **kw)
        # The template's last assistant turn must extend the generation prompt, or the loss trains a text
        # the engine never continues from.
        assert full.startswith(prompt), "template is not prefix-stable for this example"
        p = tok(prompt, add_special_tokens=False).input_ids
        c = tok(full[len(prompt):].rstrip("\n"), add_special_tokens=False).input_ids
        return p, c

    data, dropped = [], 0
    for ex in map(json.loads, open(a.data)):
        p, c = encode(ex)
        if len(p) + len(c) > a.max_len:
            dropped += 1
        else:
            data.append((p, c))
    print(f"{len(data)} examples, {dropped} over {a.max_len} tokens dropped; "
          f"mean {sum(len(p) + len(c) for p, c in data) / max(1, len(data)):.0f} tokens", flush=True)

    try:
        model = AutoModelForCausalLM.from_pretrained(a.model, torch_dtype=torch.bfloat16).cuda()
    except ValueError:  # Qwen3_5ForConditionalGeneration is a vision model: the image-text class loads it
        from transformers import AutoModelForImageTextToText
        model = AutoModelForImageTextToText.from_pretrained(a.model, torch_dtype=torch.bfloat16).cuda()
    model.gradient_checkpointing_enable(gradient_checkpointing_kwargs={"use_reentrant": False})
    model.enable_input_require_grads()
    # Every linear layer of the language model (attention, linear attention, MLP); not the vision tower or lm_head.
    targets = sorted({n.split(".")[-1] for n, m in model.named_modules() if isinstance(m, torch.nn.Linear)
                      and "visual" not in n and "vision" not in n and not n.endswith("lm_head")})
    print("lora targets", targets, flush=True)
    model = get_peft_model(model, LoraConfig(r=a.rank, lora_alpha=2 * a.rank, lora_dropout=0.05,
                                             task_type="CAUSAL_LM", target_modules=targets,
                                             exclude_modules=r".*(visual|vision).*"))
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
        p, c = data[order[step % len(data)]]
        ids = torch.tensor([p + c]).cuda()
        labels = torch.tensor([[-100] * len(p) + c]).cuda()
        loss = model(input_ids=ids, labels=labels).loss
        loss.backward()
        torch.nn.utils.clip_grad_norm_(model.parameters(), 1.0)
        opt.step(); sched.step(); opt.zero_grad(set_to_none=True)
        run.append(loss.item())
        if step % 20 == 0 or step == steps - 1:
            el = time.time() - t0
            print(f"step {step + 1}/{steps} loss {sum(run[-20:]) / len(run[-20:]):.4f} lr {sched.get_last_lr()[0]:.2e} "
                  f"{el / 60:.1f}m eta {el / (step + 1) * (steps - step - 1) / 60:.1f}m "
                  f"mem {torch.cuda.max_memory_allocated() / 2**30:.1f}G", flush=True)
    model.save_pretrained(a.out)
    model.merge_and_unload().save_pretrained(a.out + "/merged", safe_serialization=True)
    tok.save_pretrained(a.out + "/merged")
    print("saved", a.out)


if __name__ == "__main__":
    main()
