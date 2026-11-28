#!/usr/bin/env python3
"""Teacher runs → training examples.

  build_dataset.py --log .sandbox/<name>/llm.jsonl --runs DIR [--runs DIR ...] --out train.jsonl

Each DIR is a runtasks.sh output: index.jsonl (a run per line: name, rep, start, end in UTC) and
verdicts.json ({"<name>-<rep>": true|false}, written after checking each run; a run with no verdict
is skipped). Every model call the tap logged inside a passing run's window becomes one example:
the request's messages (and response_format, when the call had one) and the teacher's reply as the
target. Kept: the computer loop, the errand planner and plan check, the final report and research, and
voice turns. A voice turn's job is routing, so it is kept from any run that started an errand (its
<name>-<rep>.txt has no "no errand was started"), passed or not. The voice prompt is the same for
the 9B and Gemma 26B (checked 2026-11-25: one system prompt hash and tool set across both); recheck
before mixing another student in. Not kept: memory extraction, and, for now, any call carrying a
screenshot (the first student run is text only).

  --pipeline DIR (repeatable): a `pipeline run --out DIR` directory; every model call of a passing
  scenario run becomes a voice example (both rounds: the tool call, and the reply after its result).
  --stable keeps a scenario only when every repeat passed, from one run (the student's own stable
  answers anchor what it already does right); --skip FILE leaves those scenario names out (the
  teacher's runs, for the scenarios the student already passes).
  Never point it at blind set D: that set is the regression check and stays out of training.
"""
import glob
import argparse, bisect, collections, datetime, json, os, sys

KINDS = [  # system prompt start → kind
    ("You are Jarvis, doing a task on the user's computer", "computer"),
    ("You are Jarvis's errand planner", "planner"),
    ("You check an errand plan for Jarvis", "plan_check"),
    ("You are Jarvis giving the user the FINAL report", "report"),
    ("You are a research analyst", "research"),
    ("You are Jarvis, a function calling voice assistant", "voice"),
    # Desktop and document steps (kept with --ccsuite): the screen check, the pointer's locate passes,
    # the order check and the document writer.
    ("You check a screenshot of the user's computer for Jarvis", "screen_check"),
    ("This is a screenshot of an app. Jarvis is about to do this step", "locate"),
    ("This is part of a screenshot of an app. Jarvis is about to do this step", "locate"),
    ("You check an order for Jarvis", "order_check"),
    ("You write and edit a household's documents", "writer"),
]


def text(content):
    if isinstance(content, str):
        return content
    return "".join(p.get("text", "") for p in content or [] if isinstance(p, dict))


def kind_of(req):
    msgs = req.get("messages") or []
    s = text(msgs[0].get("content")) if msgs else ""
    return next((k for start, k in KINDS if s.startswith(start)), None)


def has_image(req):
    return any(isinstance(m.get("content"), list) and any(p.get("type") == "image_url" for p in m["content"])
               for m in req.get("messages") or [])


def ts(s):
    """An RFC 3339 time (the tap's nanoseconds or runtasks.sh's milliseconds) as seconds."""
    s = s.rstrip("Z")
    head, _, frac = s.partition(".")
    return datetime.datetime.fromisoformat(head).replace(tzinfo=datetime.timezone.utc).timestamp() + float("0." + (frac or "0"))


# A run's first call can come just before runtasks.sh writes its start (the voice turn, up to
# ~0.4 s): each call belongs to the last run that started at most GRACE seconds after it.
GRACE = 2.0


def owner(runs, t):
    i = bisect.bisect_right([ts(r["start"]) - GRACE for r in runs], t) - 1
    return runs[i] if i >= 0 and t <= ts(runs[i]["end"]) else None


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--log", default=None, help="the tap's llm.jsonl, for --runs")
    ap.add_argument("--runs", action="append", default=[])
    ap.add_argument("--pipeline", action="append", default=[])
    ap.add_argument("--stable", action="store_true", help="--pipeline: only scenarios that passed every repeat, one passing run each")
    ap.add_argument("--skip", help="--pipeline: a file of scenario names (one a line) to leave out")
    ap.add_argument("--ccsuite", action="append", default=[], help="a `ccsuite run --out` directory: every call of "
                    "a passing case run is kept, screenshots included (the trainer feeds them to the vision tower)")
    ap.add_argument("--out", required=True)
    a = ap.parse_args()
    calls = [json.loads(l) for l in open(a.log)] if a.log else []
    runs = []
    for d in a.runs:
        verdicts = json.load(open(os.path.join(d, "verdicts.json")))
        for r in map(json.loads, open(os.path.join(d, "index.jsonl"))):
            r["ok"] = verdicts.get(f"{r['name']}-{r['rep']}")
            log = os.path.join(d, f"{r['name']}-{r['rep']}.txt")
            r["started"] = os.path.exists(log) and "no errand was started" not in open(log).read()
            runs.append(r)
    runs.sort(key=lambda r: ts(r["start"]))
    n, why = collections.Counter(), collections.Counter()
    with open(a.out, "w") as out:
        for r in runs:
            if r["ok"] is not True and not r["started"]:
                why["run not passed" if r["ok"] is False else "run has no verdict"] += 1
        for c in calls:
            r = owner(runs, ts(c["time"]))
            if r is None or (r["ok"] is not True and not r["started"]):
                continue
            if True:
                req, reply = c["request"], c.get("reply") or {}
                k = kind_of(req)
                if r["ok"] is not True and k != "voice":
                    why["failed run, not a voice turn"] += 1
                elif k is None:
                    why["call kind not kept"] += 1
                elif has_image(req):
                    why["call has a screenshot"] += 1
                elif c.get("status") != 200 or not (reply.get("content") or reply.get("tool_calls")):
                    why["call failed or empty"] += 1
                else:
                    ex = {"kind": k, "run": f"{r['name']}-{r['rep']}", "messages": req["messages"],
                          "target": reply.get("content") or ""}
                    if reply.get("tool_calls"):
                        ex["tool_calls"] = reply["tool_calls"]
                    # The trainer renders with the student's template: thinking on/off and tools change the text.
                    for key in ("response_format", "chat_template_kwargs", "tools"):
                        if req.get(key):
                            ex[key] = req[key]
                    out.write(json.dumps(ex) + "\n")
                    n[k] += 1
        skip = set(open(a.skip).read().splitlines()) if a.skip else set()
        for d in a.pipeline:
            recs = [json.load(open(f)) for f in sorted(glob.glob(os.path.join(d, "*.json")))]
            stable = {r["name"] for r in recs} - {r["name"] for r in recs if not r.get("pass")}
            used = set()
            for rec in recs:
                if not rec.get("pass"):
                    why["scenario run failed"] += 1
                    continue
                if rec["name"] in skip or (a.stable and (rec["name"] not in stable or rec["name"] in used)):
                    why["scenario left out (--skip/--stable)"] += 1
                    continue
                used.add(rec["name"])
                for c in (x for t in rec["turns"] for x in t.get("llm") or []):
                    req, reply = c["request"], c.get("reply") or {}
                    if kind_of(req) != "voice" or c.get("status") != 200 or not (reply.get("content") or reply.get("tool_calls")):
                        why["scenario call not kept"] += 1
                        continue
                    ex = {"kind": "voice", "run": "pipeline:" + rec["name"], "messages": req["messages"],
                          "target": reply.get("content") or ""}
                    if reply.get("tool_calls"):
                        ex["tool_calls"] = reply["tool_calls"]
                    for key in ("response_format", "chat_template_kwargs", "tools"):
                        if req.get(key):
                            ex[key] = req[key]
                    out.write(json.dumps(ex) + "\n")
                    n["voice (scenarios)"] += 1
        for d in a.ccsuite:
            for case in json.load(open(os.path.join(d, "report.json")))["cases"]:
                for rr in case.get("run_results") or []:
                    if not rr.get("passed"):
                        why["case run failed"] += 1
                        continue
                    for c in map(json.loads, open(os.path.join(d, rr["dir"], "llm.jsonl"))):
                        req, reply = c["request"], c.get("reply") or {}
                        k = kind_of(req)
                        if k is None or c.get("status") != 200 or not (reply.get("content") or reply.get("tool_calls")):
                            why["case call not kept"] += 1
                            continue
                        ex = {"kind": k, "run": f"ccsuite:{case['name']}/{rr['dir'].rsplit('/', 1)[-1]}",
                              "messages": req["messages"], "target": reply.get("content") or ""}
                        if reply.get("tool_calls"):
                            ex["tool_calls"] = reply["tool_calls"]
                        for key in ("response_format", "chat_template_kwargs", "tools"):
                            if req.get(key):
                                ex[key] = req[key]
                        out.write(json.dumps(ex) + "\n")
                        n[k + (" (image)" if has_image(req) else "")] += 1
    print(f"{sum(n.values())} examples {dict(n)}; skipped {dict(why)}", file=sys.stderr)


if __name__ == "__main__":
    main()
