#!/usr/bin/env python3
"""The teacher writes a node's training and held-out requests from its tools.

  scenarios.py --tools tools.json --llm URL --out DIR [--train 12] [--heldout 4] [--seed 0]

For every tool the node reports, the teacher model (jarvisd's LLM API at URL, app credentials in
JARVIS_APP_ID / JARVIS_APP_KEY) writes requests a person would say to use it. They are split at
random into DIR/train.json and DIR/heldout.json, tools/pipeline scenarios whose expectation is
the tool (and any enum argument the teacher named). The held-out set never trains: it is what the
base and the adapter are scored on (docs/llm/SPEC-tuned-models.md §5 B.3-4).
"""
import argparse, json, os, random, re, sys, urllib.request

ASK = """Write {n} different things a person might say out loud to a home voice assistant that should make it call
the tool below. Vary the wording, length and politeness; use realistic names, times, rooms and items; no two alike.
Never mention the tool's name. Answer with JSON only: {{"items": [{{"say": "...", "args": {{...}}}}]}}, where args are
the arguments the call should have.

Tool: {name}
Description: {desc}
Parameters: {params}"""


def chat(url, prompt, seed):
    body = {"model": "live", "temperature": 0.9, "seed": seed, "max_tokens": 3000,
            "messages": [{"role": "user", "content": prompt}]}
    req = urllib.request.Request(url.rstrip("/") + "/v1/chat/completions", data=json.dumps(body).encode(),
                                 headers={"Content-Type": "application/json",
                                          "X-Jarvis-App-Id": os.environ["JARVIS_APP_ID"],
                                          "X-Jarvis-App-Key": os.environ["JARVIS_APP_KEY"]})
    return json.load(urllib.request.urlopen(req, timeout=600))["choices"][0]["message"]["content"] or ""


def items_of(text):
    m = re.search(r"\{.*\}", text, re.S)  # the object, without any code fence or preamble
    try:
        return json.loads(m.group(0))["items"] if m else []
    except (ValueError, KeyError, TypeError):
        return []


def scenario(tool, item, tools_rel):
    expect = {"tool": tool["name"]}
    props = (tool.get("parameters") or {}).get("properties") or {}
    enums = {k: v for k, v in (item.get("args") or {}).items()
             if isinstance(v, str) and v in ((props.get(k) or {}).get("enum") or [])}
    if enums:
        expect["args"] = enums
    say = " ".join(str(item["say"]).split())
    return {"name": f"{tool['name']}: {say}", "tools": tools_rel, "turns": [{"say": say, "expect": expect}]}


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--tools", required=True)
    ap.add_argument("--llm", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--train", type=int, default=12)
    ap.add_argument("--heldout", type=int, default=4)
    ap.add_argument("--seed", type=int, default=0)
    a = ap.parse_args()
    os.makedirs(a.out, exist_ok=True)
    tools = [t.get("function", t) for t in json.load(open(a.tools))]
    rel = os.path.relpath(os.path.abspath(a.tools), os.path.abspath(a.out))
    rng = random.Random(a.seed)
    train, held = [], []
    for t in tools:
        want = a.train + a.heldout
        got, seen = [], set()
        for attempt in range(3):  # a reply that isn't JSON, or too few distinct items: ask again
            for it in items_of(chat(a.llm, ASK.format(n=want + 2, name=t["name"], desc=t.get("description", ""),
                                                      params=json.dumps(t.get("parameters") or {})), a.seed + attempt)):
                key = str(it.get("say", "")).strip().lower()
                if key and key not in seen:
                    seen.add(key); got.append(it)
            if len(got) >= want:
                break
        rng.shuffle(got)
        k = min(a.heldout, len(got) // 4)  # a tool with few items still trains on most of them
        held += [scenario(t, it, rel) for it in got[:k]]
        train += [scenario(t, it, rel) for it in got[k:want]]
        print(f"{t['name']}: {len(got[k:want])} train, {k} held out", file=sys.stderr)
    json.dump(train, open(os.path.join(a.out, "train.json"), "w"), indent=1)
    json.dump(held, open(os.path.join(a.out, "heldout.json"), "w"), indent=1)
    print(f"{len(train)} train, {len(held)} held out", file=sys.stderr)


if __name__ == "__main__":
    main()
