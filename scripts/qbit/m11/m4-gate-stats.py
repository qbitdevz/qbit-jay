#!/usr/bin/env python3
"""Statistics of scripts/qbit/m4-gate.sh (M4 T6, S10).

Usage: python3 -I scripts/qbit/m11/m4-gate-stats.py <out-dir> [size]

Reads m11-{upstream,fork-off,fork-auto}-r<round>-n<size>.json. For the rounds in
which all three variants finished it prints, for the p95 and the p50 of the MCP
handler's mem_search ("mcp/search") and mem_save ("mcp/save"): the median
(min-max) of each variant over the rounds, and the paired per-round difference
of the variants (auto against upstream, off against upstream, auto against off)
with its median, mean and a bootstrap 95 % interval (10,000 resamples of the
rounds with replacement, fixed seed 20261204, percentile method; for the median
and for the mean). Gates (S10):
  mem_search: p95 of auto at least 50 % below Engram, the whole interval below -50 %.
  mem_save:   p95 of auto against off unchanged within noise: the interval of the
              paired difference contains 0 (and its width is printed).
It also prints the process memory of each variant (the eval test binary, so the
absolute numbers include the harness; the difference between variants is what
the semantic mode adds) and the time until the model and index were ready.
"""
import glob
import json
import os
import random
import re
import statistics
import sys

NAMES = ["upstream", "fork-off", "fork-auto"]
DIAG = ["fork-off", "fork-semdb-off", "fork-auto"]


def boot(xs, fn, n=10000, seed=20261204):
    rng = random.Random(seed)
    k = len(xs)
    vals = sorted(fn([xs[rng.randrange(k)] for _ in range(k)]) for _ in range(n))
    return vals[int(0.025 * n)], vals[int(0.975 * n) - 1]


def main():
    out = sys.argv[1]
    size = int(sys.argv[2]) if len(sys.argv) > 2 else 10000
    data = {}
    for path in glob.glob(os.path.join(out, "m11-*-r*-n%d.json" % size)):
        m = re.match(r"m11-(upstream|fork-off|fork-semdb-off|fork-auto)-r(\d+)-n%d\.json$" % size, os.path.basename(path))
        if not m:
            continue
        with open(path) as f:
            d = json.load(f)
        bad = [op for op in ("mcp/search", "mcp/save") if d["ops"][op]["errors"]]
        if bad:
            print("round %s %s has errors in %s, skipped" % (m.group(2), m.group(1), ",".join(bad)))
            continue
        data.setdefault(int(m.group(2)), {})[m.group(1)] = d
    rounds = sorted(r for r, v in data.items() if r < 100 and all(n in v for n in NAMES))
    drounds = sorted(r for r, v in data.items() if r > 100 and all(n in v for n in DIAG))
    print("rounds with all three variants: %d (%s)\n" % (len(rounds), ",".join(map(str, rounds))))
    verdicts = []
    for op, label in (("mcp/search", "mem_search"), ("mcp/save", "mem_save")):
        for key in ("p95_ms", "p50_ms"):
            n = data[rounds[0]]["upstream"]["ops"][op]["n"]
            print("%s %s through MCP at %d memories (%d samples per round)\n" % (label, key[:3], size, n))
            print("| Variant | median of rounds ms | min-max | mean ms |")
            print("|---|---|---|---|")
            for v in NAMES:
                xs = [data[r][v]["ops"][op][key] for r in rounds]
                print("| %s | %.2f | %.2f-%.2f | %.2f |" % (v, statistics.median(xs), min(xs), max(xs), statistics.mean(xs)))
            print()
            print("| Comparison | difference of the medians | paired rounds: median | mean | bootstrap 95 % CI of the median | of the mean | rounds lower |")
            print("|---|---|---|---|---|---|---|")
            for a, b in (("fork-auto", "upstream"), ("fork-off", "upstream"), ("fork-auto", "fork-off")):
                xa = [data[r][a]["ops"][op][key] for r in rounds]
                xb = [data[r][b]["ops"][op][key] for r in rounds]
                dl = [(x / y - 1) * 100 for x, y in zip(xa, xb)]
                lo, hi = boot(dl, statistics.median)
                mlo, mhi = boot(dl, statistics.mean)
                print("| %s against %s | %+.1f %% | %+.1f %% | %+.1f %% | %+.1f to %+.1f %% | %+.1f to %+.1f %% | %d of %d |" % (
                    a, b, (statistics.median(xa) / statistics.median(xb) - 1) * 100, statistics.median(dl), statistics.mean(dl),
                    lo, hi, mlo, mhi, sum(1 for x in dl if x < 0), len(dl)))
                if op == "mcp/search" and key == "p95_ms" and (a, b) == ("fork-auto", "upstream"):
                    verdicts.append("mem_search gate (p95, auto against Engram, interval entirely below -50 %%): median CI upper %+.1f %% -> %s; mean CI upper %+.1f %% -> %s" % (
                        hi, "PASS" if hi < -50 else "NOT MET", mhi, "PASS" if mhi < -50 else "NOT MET"))
                if op == "mcp/save" and key == "p95_ms" and (a, b) == ("fork-auto", "fork-off"):
                    verdicts.append("mem_save gate (p95, auto against off, unchanged within noise = interval contains 0): median CI %+.1f to %+.1f %% -> %s; mean CI %+.1f to %+.1f %% -> %s" % (
                        lo, hi, "UNCHANGED" if lo <= 0 <= hi else "CHANGED", mlo, mhi, "UNCHANGED" if mlo <= 0 <= mhi else "CHANGED"))
            print()
    print("process memory of the eval test binary at the end of a run (kB), median over rounds, and time until the model and the index answered\n")
    print("| Variant | RSS at end MB | peak RSS MB | semantic ready ms | open ms |")
    print("|---|---|---|---|---|")
    for v in NAMES:
        rss = [data[r][v].get("counters", {}).get("rss_kb", 0) for r in rounds]
        hwm = [data[r][v].get("counters", {}).get("hwm_kb", 0) for r in rounds]
        rdy = [data[r][v].get("counters", {}).get("semantic_ready_ms", 0) for r in rounds]
        opn = [data[r][v].get("open_ms", 0) for r in rounds]
        print("| %s | %.0f | %.0f | %.0f | %.1f |" % (v, statistics.median(rss) / 1024, statistics.median(hwm) / 1024, statistics.median(rdy), statistics.median(opn)))
    print()
    for v in verdicts:
        print(v)
    if drounds:
        print()
        print("Diagnostic (rounds %s): the mode off on the database that holds the vectors (fork-semdb-off) against the plain fork and against auto" % ",".join(map(str, drounds)))
        print()
        for op, label in (("mcp/search", "mem_search"), ("mcp/save", "mem_save"), ("mcp/context", "mem_context")):
            for key in ("p95_ms", "p50_ms"):
                print("%s %s" % (label, key[:3]))
                print()
                print("| Variant | median of rounds ms | min-max |")
                print("|---|---|---|")
                for v in DIAG:
                    xs = [data[r][v]["ops"][op][key] for r in drounds]
                    print("| %s | %.2f | %.2f-%.2f |" % (v, statistics.median(xs), min(xs), max(xs)))
                print()
                print("| Comparison | paired rounds: median | bootstrap 95 % CI of the median |")
                print("|---|---|---|")
                for a, b in (("fork-semdb-off", "fork-off"), ("fork-auto", "fork-semdb-off")):
                    dl = [(data[r][a]["ops"][op][key] / data[r][b]["ops"][op][key] - 1) * 100 for r in drounds]
                    lo, hi = boot(dl, statistics.median)
                    print("| %s against %s | %+.1f %% | %+.1f to %+.1f %% |" % (a, b, statistics.median(dl), lo, hi))
                print()


main()
