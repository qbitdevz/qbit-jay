#!/usr/bin/env python3
"""Statistics of scripts/qbit/m11-gate.sh (M9 T4 speed gate).

Usage: python3 -I scripts/qbit/m11/gate-stats.py <out-dir> [size]

Reads m11-{upstream,fork-def,fork-off}-r<round>-n<size>.json, takes the mem_save
p95 and p50 of the MCP handler (op "mcp/save") and prints, for the rounds all
three variants finished: the median (min-max) of each, the difference of the
medians, and the paired per-round differences (def against upstream, off against
upstream, def against off) with their median, mean and a bootstrap 95 % interval
(10,000 resamples of the rounds with replacement, fixed seed 20261203, percentile
method; for the median and for the mean). The gate (M11): at least 15 % faster
than Engram, read as "the interval of the paired difference lies entirely below
-15 %".
"""
import glob
import json
import os
import random
import re
import statistics
import sys

OP = "mcp/save"


def boot(xs, fn, n=10000, seed=20261203):
    rng = random.Random(seed)
    k = len(xs)
    vals = sorted(fn([xs[rng.randrange(k)] for _ in range(k)]) for _ in range(n))
    return vals[int(0.025 * n)], vals[int(0.975 * n) - 1]


def main():
    out = sys.argv[1]
    size = int(sys.argv[2]) if len(sys.argv) > 2 else 10000
    data = {}
    for path in glob.glob(os.path.join(out, "m11-*-r*-n%d.json" % size)):
        m = re.match(r"m11-(upstream|fork-def|fork-off)-r(\d+)-n%d\.json$" % size, os.path.basename(path))
        if not m:
            continue
        with open(path) as f:
            d = json.load(f)
        if d["ops"][OP]["errors"]:
            print("round %s %s has %d errors, skipped" % (m.group(2), m.group(1), d["ops"][OP]["errors"]))
            continue
        data.setdefault(int(m.group(2)), {})[m.group(1)] = d["ops"][OP]
    rounds = sorted(r for r, v in data.items() if len(v) == 3)
    print("rounds with all three variants: %d (%s)\n" % (len(rounds), ",".join(map(str, rounds))))
    names = ["upstream", "fork-def", "fork-off"]
    for key in ("p95_ms", "p50_ms"):
        print("mem_save %s through MCP at %d memories (%d samples per round)\n" % (key[:3], size, data[rounds[0]]["upstream"]["n"]))
        print("| Variant | median of rounds ms | min-max | mean ms |")
        print("|---|---|---|---|")
        for n in names:
            xs = [data[r][n][key] for r in rounds]
            print("| %s | %.2f | %.2f-%.2f | %.2f |" % (n, statistics.median(xs), min(xs), max(xs), statistics.mean(xs)))
        print()
        print("| Comparison | difference of the medians | paired rounds: median | mean | bootstrap 95 % CI of the median | of the mean | rounds faster |")
        print("|---|---|---|---|---|---|---|")
        for a, b in (("fork-def", "upstream"), ("fork-off", "upstream"), ("fork-def", "fork-off")):
            xa = [data[r][a][key] for r in rounds]
            xb = [data[r][b][key] for r in rounds]
            dl = [(x / y - 1) * 100 for x, y in zip(xa, xb)]
            lo, hi = boot(dl, statistics.median)
            mlo, mhi = boot(dl, statistics.mean)
            print("| %s against %s | %+.1f %% | %+.1f %% | %+.1f %% | %+.1f to %+.1f %% | %+.1f to %+.1f %% | %d of %d |" % (
                a, b, (statistics.median(xa) / statistics.median(xb) - 1) * 100, statistics.median(dl), statistics.mean(dl),
                lo, hi, mlo, mhi, sum(1 for x in dl if x < 0), len(dl)))
        print()
    # gate verdict on p95
    xa = [data[r]["fork-def"]["p95_ms"] for r in rounds]
    xb = [data[r]["upstream"]["p95_ms"] for r in rounds]
    dl = [(x / y - 1) * 100 for x, y in zip(xa, xb)]
    lo, hi = boot(dl, statistics.median)
    mlo, mhi = boot(dl, statistics.mean)
    print("Gate (p95, fork-def against upstream, interval entirely below -15 %%): median CI upper %+.1f %% -> %s; mean CI upper %+.1f %% -> %s" % (
        hi, "PASS" if hi < -15 else "NOT PROVEN", mhi, "PASS" if mhi < -15 else "NOT PROVEN"))


if __name__ == "__main__":
    main()
