#!/usr/bin/env python3
"""Base vs adapter on the held-out set: report.py BASE_DIR ADAPTER_DIR > report.json

Each DIR holds summary.json (`pipeline run --json`) and runs/ (`--out`). The report has both scores,
every scenario the adapter passed less often than the base did (regressions), and the median turn
time of each, which is the slowdown the admin sees next to the scores (TM7).
"""
import glob, json, os, statistics, sys


def side(d):
    sums = [s for s in json.load(open(os.path.join(d, "summary.json"))) if not s.get("skipped")]
    secs = [t["seconds"] for f in glob.glob(os.path.join(d, "runs", "*.json")) for t in json.load(open(f))["turns"]]
    return {s["name"]: s for s in sums}, (statistics.median(secs) if secs else 0.0)


def main():
    (base, bsec), (adap, asec) = side(sys.argv[1]), side(sys.argv[2])
    names = sorted(base.keys() & adap.keys())
    score = lambda d: {"passed": sum(d[n]["passed"] for n in names), "runs": sum(d[n]["runs"] for n in names)}
    out = {
        "scenarios": len(names),
        "base": score(base) | {"median_turn_seconds": round(bsec, 2)},
        "adapter": score(adap) | {"median_turn_seconds": round(asec, 2)},
        "regressions": [{"name": n, "base": f"{base[n]['passed']}/{base[n]['runs']}",
                         "adapter": f"{adap[n]['passed']}/{adap[n]['runs']}", "failures": adap[n].get("failures", [])[:3]}
                        for n in names if adap[n]["passed"] < base[n]["passed"]],
        "improved": sum(adap[n]["passed"] > base[n]["passed"] for n in names),
    }
    json.dump(out, sys.stdout, indent=1)
    print()


if __name__ == "__main__":
    main()
