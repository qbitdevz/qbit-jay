#!/usr/bin/env python3
"""Summarize the JSON files written by e4-baseline.sh.

Usage: e4-aggregate.py <work-dir>/out

Per label (fork, upstream) and stream: the outcome counters (they must be
identical in every run; a difference is printed) and the median of the per-run
mem_save p50 and p95 with the range over runs.
"""
import glob
import json
import os
import statistics
import sys


def main(out):
    runs = {}
    for path in sorted(glob.glob(os.path.join(out, "e4-*.json"))):
        for res in json.load(open(path, encoding="utf-8")):
            runs.setdefault((res["label"], res["stream"]), []).append(res)
    keys = [
        "saves", "groups", "possible_merges", "background_rows", "fts_compaction", "errors", "stored_rows",
        "duplicates_left", "wrong_merges", "lost_groups", "strays", "strays_with_hit",
        "dup_save_candidates", "dup_save_candidates_same_memory", "first_save_candidates",
        "first_save_candidates_to_lookalike", "saves_with_candidates",
    ]
    for (label, stream), rs in sorted(runs.items()):
        print(f"== {label} / {stream}: {len(rs)} run(s), {rs[0]['rounds']} replay(s) each")
        for k in keys:
            vals = {json.dumps(r.get(k)) for r in rs}
            print(f"  {k}: {', '.join(sorted(vals))}" + ("   <-- DIFFERS BETWEEN RUNS" if len(vals) > 1 and not k.startswith("fts") else ""))
        for k in ("left_by_kind", "left_by_key_mode", "merged_by_kind", "wrong_merges_by_look", "lost_by_look"):
            vals = {json.dumps(r.get(k), sort_keys=True) for r in rs}
            print(f"  {k}: {' | '.join(sorted(vals))}")
        for q in ("p50_ms", "p95_ms", "mean_ms"):
            v = [r["latency"][q] for r in rs]
            print(f"  mem_save {q}: median {statistics.median(v):.2f} (runs {', '.join(f'{x:.2f}' for x in v)})")


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    main(sys.argv[1])
