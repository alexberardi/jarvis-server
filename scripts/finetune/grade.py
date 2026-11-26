#!/usr/bin/env python3
"""First-pass verdicts for a runtasks.sh directory: grade.py --log llm.jsonl --runs DIR [--write]

A run passes when its errand ended done (not "finished with issues"), its report doesn't say it
couldn't do part of the task, and every figure in the report (prices, mileage, ratings, counts) is
in what the model was shown during the run: page observations, search results and the report's
own input, never the model's replies; a report table also needs as many rows as the task asked
for ("find 4 ..."). Prints one line per run; --write saves DIR/verdicts.json, with DIR/overrides.json
({"<name>-<rep>": "why it fails"}) applied on top: what reading the reports found that no rule can
(hotels in another state for "Boston", a drill priced against a combo kit). A pass here is
necessary, not sufficient: read the passes before training on them.
"""
import argparse, json, os, re, sys

sys.path.insert(0, os.path.dirname(__file__))
from build_dataset import owner, text, ts  # noqa: E402

FIGURE = re.compile(r"\$\s?\d[\d,]*(?:\.\d+)?|\b\d[\d,]*(?:\.\d+)?\s?(?:k\s?mi|mi|miles|reviews|ratings|bds?|beds?|ft|hrs?|mins?)\b"
                    r"|\b\d\.\d\b")
UNABLE = re.compile(r"(?i)\b(unable to|could not|couldn't|cannot|can't|did not find|didn't find|no (?:price|data|information) "
                    r"(?:was )?found|was not (?:found|listed|provided)|were not (?:found|listed|provided)|not listed|not specified|not available|not (?:explicitly )?stated)\b")
WANT = re.compile(r"(?i)\bfind (?:the )?(\d+)\b")


def norm(s):
    return re.sub(r"\s+", "", s.lower()).replace(",", "")


def report_of(path):
    """The final errand card's text (from its title to the end), or "" when the run never ended done."""
    t = open(path).read()
    m = re.search(r"^CARD \[errand\] (✅|⚠️) Errand (done|finished with issues):.*", t, re.M | re.S)
    if not m:
        return "", "not done"
    if m.group(2) != "done":
        return "", "finished with issues"
    return m.group(0), ""


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--log", required=True)
    ap.add_argument("--runs", required=True)
    ap.add_argument("--write", action="store_true")
    a = ap.parse_args()
    runs = sorted(map(json.loads, open(os.path.join(a.runs, "index.jsonl"))), key=lambda r: ts(r["start"]))
    seen = {id(r): [] for r in runs}
    for c in map(json.loads, open(a.log)):
        r = owner(runs, ts(c["time"]))
        if r is not None:  # what the model was shown: every message but its own replies
            seen[id(r)].append(" ".join(text(m.get("content")) for m in c["request"]["messages"] if m["role"] != "assistant"))
    over_path = os.path.join(a.runs, "overrides.json")
    over = json.load(open(over_path)) if os.path.exists(over_path) else {}
    verdicts, passed = {}, 0
    for r in runs:
        key = f"{r['name']}-{r['rep']}"
        report, why = report_of(os.path.join(a.runs, key + ".txt"))
        if report and UNABLE.search(report):
            why = "report says it couldn't: " + UNABLE.search(report).group(0)
        want = WANT.search(r.get("say", ""))
        rows = [l for l in report.splitlines() if l.startswith("|") and not re.match(r"^\|[\s:|-]+\|$", l)][1:]
        if report and not why and want and rows and len(rows) < int(want.group(1)):
            why = f"asked for {want.group(1)}, the table has {len(rows)}"
        if report and not why:
            shown = norm(" ".join(seen[id(r)]))
            missing = sorted({f for f in FIGURE.findall(report) if norm(f) not in shown})
            if missing:
                why = "not on any page: " + ", ".join(missing[:5])
        if not why and key in over:
            why = "override: " + over[key]
        verdicts[key] = not why
        passed += not why
        print(f"{'PASS' if not why else 'fail'}  {key:32} {why}")
    print(f"{passed}/{len(runs)} pass", file=sys.stderr)
    if a.write:
        json.dump(verdicts, open(os.path.join(a.runs, "verdicts.json"), "w"), indent=1)


if __name__ == "__main__":
    main()
