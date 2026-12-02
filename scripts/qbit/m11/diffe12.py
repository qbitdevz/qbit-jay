#!/usr/bin/env python3
"""Compare E1 and E2 of two evaluator reports (TestEval JSON).

Everything that is not a timing must be identical: E1 rows (hit rate, recall,
bytes) and E2 metrics. Prints IDENTICAL or the first differences; exit 1 when
they differ. E3 (latency) and load_seconds are timings and are ignored.

Usage: python3 -I scripts/qbit/m11/diffe12.py a.json b.json
"""
import json
import sys


def strip(o):
    if isinstance(o, dict):
        return {k: strip(v) for k, v in o.items() if k != "load_seconds"}
    if isinstance(o, list):
        return [strip(v) for v in o]
    return o


def walk(a, b, path, out):
    if len(out) >= 20:
        return
    if type(a) != type(b):
        out.append(f"{path}: {a!r} != {b!r}")
    elif isinstance(a, dict):
        for k in sorted(set(a) | set(b)):
            if k not in a or k not in b:
                out.append(f"{path}.{k}: only in one report")
            else:
                walk(a[k], b[k], f"{path}.{k}", out)
    elif isinstance(a, list):
        if len(a) != len(b):
            out.append(f"{path}: {len(a)} entries != {len(b)}")
        for i, (x, y) in enumerate(zip(a, b)):
            walk(x, y, f"{path}[{i}]", out)
    elif a != b:
        out.append(f"{path}: {a!r} != {b!r}")


def main():
    a = json.load(open(sys.argv[1], encoding="utf-8"))
    b = json.load(open(sys.argv[2], encoding="utf-8"))
    diffs = []
    for key in ("e1", "e2"):
        walk(strip(a.get(key)), strip(b.get(key)), key, diffs)
    n1 = sum(len(r.get("rows") or []) for r in a.get("e1") or [])
    n2 = len(a.get("e2") or [])
    if diffs:
        print("DIFFERENT")
        print("\n".join(diffs))
        sys.exit(1)
    print(f"IDENTICAL (E1: {len(a.get('e1') or [])} results, {n1} rows; E2: {n2} results; sizes {a['meta']['sizes']})")


main()
