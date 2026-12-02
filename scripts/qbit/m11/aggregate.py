#!/usr/bin/env python3
"""Aggregate the JSON written by scripts/qbit/m11-profile.sh into Markdown.

Usage: python3 -I scripts/qbit/m11/aggregate.py <out-dir> [label-a label-b]

Prints, per corpus size and operation, the median over rounds of the p50 and
p95 of each label (and the lowest-highest), and the difference of the medians.
By default it compares "fork" with "upstream". Startup and relevance files,
when present, get their own tables.
"""
import glob
import json
import os
import re
import statistics
import sys


def med(xs):
    return statistics.median(xs)


def fmt(xs):
    return "%.2f (%.2f-%.2f)" % (med(xs), min(xs), max(xs))


def main():
    out = sys.argv[1]
    a, b = (sys.argv[2], sys.argv[3]) if len(sys.argv) >= 4 else ("fork", "upstream")
    runs = {}
    for path in sorted(glob.glob(os.path.join(out, "m11-*-r*-n*.json"))):
        name = os.path.basename(path)
        if "-rel-" in name or "startup" in name or "trace" in name:
            continue
        with open(path) as f:
            d = json.load(f)
        runs.setdefault((d["label"], d["size"]), []).append(d)

    sizes = sorted({k[1] for k in runs})
    ops = ["store/save", "store/search", "store/context", "mcp/save", "mcp/search", "mcp/context"]
    for size in sizes:
        ra, rb = runs.get((a, size), []), runs.get((b, size), [])
        print("\n### n=%d (rounds: %s %d, %s %d)\n" % (size, a, len(ra), b, len(rb)))
        print("| Operation | %s p50 | %s p50 | p50 diff | %s p95 | %s p95 | p95 diff |" % (a, b, a, b))
        print("| --- | --- | --- | --- | --- | --- | --- |")
        for op in ops:
            if not ra or not rb or op not in ra[0]["ops"] or op not in rb[0]["ops"]:
                continue
            row = [op]
            for key in ("p50_ms", "p95_ms"):
                xa = [r["ops"][op][key] for r in ra]
                xb = [r["ops"][op][key] for r in rb]
                row += [fmt(xa), fmt(xb), "%+.1f %%" % ((med(xa) / med(xb) - 1) * 100)]
            print("| " + " | ".join(row) + " |")
        for label, rs in ((a, ra), (b, rb)):
            if rs:
                print("\n%s: open store %.0f ms (median), database %.1f MiB, errors %d" % (
                    label, med([r["open_ms"] for r in rs]), rs[0]["db_bytes"] / 1048576,
                    sum(s["errors"] for r in rs for s in r["ops"].values())))
        for label, rs in ((a, ra), (b, rb)):
            for op in ("store/save", "mcp/save"):
                if rs and op in rs[0]["ops"]:
                    e = rs[0]["ops"][op].get("extra", {})
                    print("%s %s: %s" % (label, op, e))

    rel = {}
    for path in sorted(glob.glob(os.path.join(out, "m11-*-rel-n*.json"))):
        if "trace" in os.path.basename(path):
            continue
        with open(path) as f:
            d = json.load(f)
        m = re.search(r"-r(\d+)-rel", path)
        rel.setdefault((d["label"], d["size"]), []).append(d)
    for (label, size), rs in sorted(rel.items()):
        print("\n### relevance, %s, n=%d (%d runs)\n" % (label, size, len(rs)))
        print("| Strategy | p50 ms | p95 ms | round p95 ms |")
        print("| --- | --- | --- | --- |")
        for name in rs[0]["latency"]["p50_ms"]:
            p50 = [r["latency"]["p50_ms"][name] for r in rs]
            p95 = [r["latency"]["p95_ms"][name] for r in rs]
            rounds = [x for r in rs for x in r["latency"]["round_p95_ms"][name]]
            print("| %s | %s | %s | %s |" % (name, fmt(p50), fmt(p95), ", ".join("%.1f" % x for x in rounds)))

    st = {}
    for path in sorted(glob.glob(os.path.join(out, "m11-startup-*.json"))):
        with open(path) as f:
            d = json.load(f)
        m = re.search(r"startup-([\w-]+?)-n(\d+)-r", path)
        st.setdefault((m.group(1), int(m.group(2))), []).append(d)
    if st:
        print("\n### startup (30 starts per run, ms)\n")
        print("| Tree | Size | MCP start p50 | MCP start p95 | CLI version p50 | CLI version p95 | RSS after initialize (kB) |")
        print("| --- | --- | --- | --- | --- | --- | --- |")
        for (tree, size), rs in sorted(st.items()):
            print("| %s | %d | %s | %s | %s | %s | %s |" % (
                tree, size,
                fmt([r["mcp_startup"]["p50_ms"] for r in rs]), fmt([r["mcp_startup"]["p95_ms"] for r in rs]),
                fmt([r["cli_version_startup"]["p50_ms"] for r in rs]), fmt([r["cli_version_startup"]["p95_ms"] for r in rs]),
                "%d" % med([r["rss_peak_kb_after_initialize"] for r in rs])))


if __name__ == "__main__":
    main()
