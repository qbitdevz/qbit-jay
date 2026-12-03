#!/usr/bin/env python3
"""Joins the per-pair files that scripts/qbit/e4-heldout.sh wrote (TestE4HeldoutPairs)
and prints the held-out tables of BASELINE ("M9 held-out"): per group and sub-kind,
duplicates left against upstream, wrong merges, lost facts, warnings (the topic-change warning was removed in L7, so 0 in every tree),
likely_duplicate marks, candidate recall and precision, the rule behind every merge,
and every pair where the fork after does worse than upstream.

Usage: python3 scripts/qbit/e4-heldout-report.py <out-dir> [--fixture e4_heldout2.json] [--verbatim h097,h121,...]
Files read: up.json, pre.json, post.json, post-def.json, post-off.json. up and one of post / post-def are required;
post-def (the product default since M9 T4) is the "fork after" when present. --fixture names the fixture under
internal/qbit/eval/testdata (default e4_heldout.json). With post-def the report ends with every wrong
likely_duplicate mark and every missed twin, verbatim (M9 T4 held-out 2).
"""
import json
import os
import sys
from collections import defaultdict

TREES = [("up", "Upstream"), ("pre", "Fork before"), ("post", "Fork after"), ("post-def", "Fork after, default"), ("post-off", "Fork after, off")]
SUBS = ["translation", "retitle", "paraphrase", "update", "lookalike", "two_keys", "personal", "cross_project_twin"]
CMP = ("dup_left", "wrong_merges", "lost", "displaced", "warn_right", "warn_false", "silent_foreign")


def load(d):
    out = {}
    for k, _ in TREES:
        p = os.path.join(d, k + ".json")
        if os.path.exists(p):
            with open(p, encoding="utf-8") as f:
                out[k] = json.load(f)
    return out


def idx(r):
    return {p["id"]: p for p in r["pairs"]}


def pct(a, b):
    return "n/a" if b == 0 else "%+.1f %%" % ((a - b) * 100.0 / b)


def totals(rows):
    t = defaultdict(int)
    for p in rows:
        t["pairs"] += 1
        for k in ("dup_left", "wrong_merges", "lost", "displaced", "warn_right", "warn_false", "silent_foreign"):
            t[k] += p[k]
        for w in ("first", "second"):
            t["marks_right"] += p[w]["marks_same_memory"]
            t["marks_wrong"] += p[w]["marks_other_memory"]
            t["merged"] += int(p[w]["merged"])
        if p["relation"] != "different":
            t["strays"] += p["dup_left"]
            t["stray_hit"] += int(p["dup_left"] > 0 and p["twin_in_candidates"])
            c = p["second"].get("candidates") or []
            t["cand_entries"] += len(c)
            t["cand_same"] += sum(1 for x in c if x == p["first"]["row"] and p["first"]["row"] != p["second"]["row"])
    return t


def cell(t):
    return "dup %d, wrong %d, lost %d, warn right %d / false %d, silent %d, recall %d/%d, precision %d/%d, marks %d right / %d wrong" % (
        t["dup_left"], t["wrong_merges"], t["lost"], t["warn_right"], t["warn_false"], t["silent_foreign"],
        t["stray_hit"], t["strays"], t["cand_same"], t["cand_entries"], t["marks_right"], t["marks_wrong"])


def table(title, groups, data):
    ks = [(k, n) for k, n in TREES if k in data]
    print("\n#### " + title + "\n")
    print("| Group | " + " | ".join(n for _, n in ks) + " |")
    print("|---|" + "---|" * len(ks))
    for gname, pred in groups:
        print("| " + gname + " | " + " | ".join(cell(totals([p for p in data[k]["pairs"] if pred(p)])) for k, _ in ks) + " |")


def rule(p):
    out = []
    for w in ("first", "second"):
        s = p[w]
        if s["merged"]:
            out.append("%s save merged `%s`" % (w, s.get("merged_kind", "")))
        if s["topic_changed"]:
            out.append("%s save carried the removed topic-change warning" % w)
    return "; ".join(out) or "none fired"


def worse(up, post):
    r = []
    for key, label in (("dup_left", "duplicate left"), ("wrong_merges", "wrong merge"), ("lost", "lost facts"),
                       ("displaced", "latest facts not in the current text"), ("silent_foreign", "silent landing on another memory's row")):
        if post[key] > up[key]:
            r.append("%s (%d against %d)" % (label, post[key], up[key]))
    return r


def main():
    d = sys.argv[1]
    verb = sys.argv[sys.argv.index("--verbatim") + 1].split(",") if "--verbatim" in sys.argv else []
    fixture_name = sys.argv[sys.argv.index("--fixture") + 1] if "--fixture" in sys.argv else "e4_heldout.json"
    data = load(d)
    here = os.path.dirname(os.path.abspath(__file__))
    with open(os.path.join(here, "..", "..", "internal", "qbit", "eval", "testdata", fixture_name), encoding="utf-8") as f:
        fixture = {x["id"]: x for x in json.load(f)["pairs"]}
    for k, r in data.items():
        print("%s: label %s, commit %s, save_dedupe %s, %d background rows, fingerprint %s" % (
            k, r["label"], r["commit"], r["save_dedupe"], r["background_rows"], r["fingerprint"][:12]))
    post_key = "post-def" if "post-def" in data else "post"
    up, post = data["up"], data[post_key]
    n_of = lambda pred: sum(1 for p in up["pairs"] if pred(p))

    groups = [("same (%d)" % n_of(lambda p: p["relation"] == "same"), lambda p: p["relation"] == "same"),
              ("update (%d)" % n_of(lambda p: p["relation"] == "update"), lambda p: p["relation"] == "update"),
              ("different (%d)" % n_of(lambda p: p["relation"] == "different"), lambda p: p["relation"] == "different"),
              ("all (%d)" % len(up["pairs"]), lambda p: True)]
    table("Per group", groups, data)
    subs = [("%s (%d)" % (s, n_of(lambda p, s=s: p["sub"] == s)), (lambda s: lambda p: p["sub"] == s)(s)) for s in SUBS]
    table("Per sub-kind", subs, data)
    keys = []
    for rel in ("same", "update"):
        for km, name in (("none", "no topic_key"), ("same_key", "same topic_key"), ("other_key", "other topic_key"),
                         ("first_only", "key on the first save only"), ("second_only", "key on the second save only")):
            n = n_of(lambda p, rel=rel, km=km: p["relation"] == rel and p["key_mode"] == km)
            if n:
                keys.append(("%s, %s (%d)" % (rel, name, n), (lambda rel, km: lambda p: p["relation"] == rel and p["key_mode"] == km)(rel, km)))
    for label, pred in (("same+update, no topic_key", lambda p: p["relation"] != "different" and p["key_mode"] == "none"),
                        ("same+update, a topic_key on at least one save", lambda p: p["relation"] != "different" and p["key_mode"] != "none")):
        keys.append(("%s (%d)" % (label, n_of(pred)), pred))
    table("Per topic_key behaviour", keys, data)

    print("\n#### Duplicates left against upstream (target: at least 50 % fewer)\n")
    print("| Group | Upstream | Fork before | Fork after | Fork after, default | Fork after, off | " + post_key + " against upstream |")
    print("|---|---|---|---|---|---|---|")
    for gname, pred in groups[:2] + [("same+update (%d)" % n_of(lambda p: p["relation"] != "different"), lambda p: p["relation"] != "different")] + subs[:4] + keys[-2:]:
        v = [totals([p for p in data[k]["pairs"] if pred(p)])["dup_left"] if k in data else None for k, _ in TREES]
        print("| %s | %s | %s |" % (gname, " | ".join("-" if x is None else str(x) for x in v), pct(v[[k for k, _ in TREES].index(post_key)], v[0])))

    print("\n#### Totals (the dev-stream scorer, whole stream of 300 saves)\n")
    ks = [(k, n) for k, n in TREES if k in data]
    print("| Metric | " + " | ".join(n for _, n in ks) + " |")
    print("|---|" + "---|" * len(ks))
    T = lambda r, k: r["total"][k]
    for name, fn in [
        ("Stored rows", lambda r: str(T(r, "stored_rows"))),
        ("Duplicates left", lambda r: "%d (%.1f %% of %d)" % (T(r, "duplicates_left"), T(r, "duplicate_rate") * 100, T(r, "possible_merges"))),
        ("Rows holding two memories (wrong merges)", lambda r: "%d %s" % (T(r, "wrong_merges"), json.dumps(T(r, "wrong_merges_by_look"), sort_keys=True))),
        ("Memories whose latest keep facts are lost", lambda r: "%d %s (not in their row's current text: %d)" % (T(r, "lost_groups"), json.dumps(T(r, "lost_by_look"), sort_keys=True), T(r, "displaced_groups"))),
        ("Saves landing on another memory's row (warned / silent)", lambda r: "%d (%d / %d)" % (T(r, "foreign_landings"), T(r, "foreign_warned"), T(r, "foreign_silent"))),
        ("removed topic-change warnings (L7; 0 expected) (false: row the same memory wrote)", lambda r: "%d (%d false %s)" % (T(r, "warnings"), T(r, "false_warnings"), json.dumps(T(r, "false_warnings_by_kind"), sort_keys=True))),
        ("Saves the response says joined a memory", lambda r: str(T(r, "merged_saves"))),
        ("likely_duplicate on repeat saves (same memory / other)", lambda r: "%d (%d / %d); strays with a marked twin %d" % (T(r, "marked_candidates"), T(r, "marked_candidates_same_memory"), T(r, "marked_candidates_other_memory"), T(r, "strays_with_marked_twin"))),
        ("Candidate recall (strays shown their twin)", lambda r: "%d / %d" % (T(r, "strays_with_hit"), T(r, "strays"))),
        ("Candidate precision (entries on repeat saves)", lambda r: "%d / %d" % (T(r, "dup_save_candidates_same_memory"), T(r, "dup_save_candidates"))),
        ("Candidates on first saves (lookalike / other)", lambda r: "%d (%d / %d)" % (T(r, "first_save_candidates"), T(r, "first_save_candidates_to_lookalike"), T(r, "first_save_candidates_to_other"))),
    ]:
        print("| " + name + " | " + " | ".join(fn(data[k]) for k, _ in ks) + " |")

    print("\n#### likely_duplicate marks on any save, fork after\n")
    print("| Pairs | marks on the same memory | marks on another memory | pairs with a mark |")
    print("|---|---|---|---|")
    for gname, pred in groups:
        rows = [p for p in post["pairs"] if pred(p)]
        t = totals(rows)
        m = sum(1 for p in rows if sum(p[w]["marks_same_memory"] + p[w]["marks_other_memory"] for w in ("first", "second")) > 0)
        print("| %s | %d | %d | %d |" % (gname, t["marks_right"], t["marks_wrong"], m))

    print("\n#### Merges by rule, fork after (right: a same or update pair; wrong: a different pair)\n")
    print("| Rule | right | wrong |")
    print("|---|---|---|")
    mc = defaultdict(lambda: [0, 0])
    for p in post["pairs"]:
        for w in ("first", "second"):
            if p[w]["merged"]:
                mc[p[w].get("merged_kind") or "?"][0 if p["relation"] != "different" else 1] += 1
    for k in sorted(mc):
        print("| %s | %d | %d |" % (k, mc[k][0], mc[k][1]))

    print("\n#### Every pair where a merge rule fired, fork after\n")
    print("| Pair | Relation / sub | Key mode | Fired | Outcome |")
    print("|---|---|---|---|---|")
    for p in post["pairs"]:
        if any(p[w]["merged"] or p[w]["topic_changed"] for w in ("first", "second")):
            out = ["one row" if p["dup_left"] == 0 else "two rows"] if p["relation"] != "different" else ["WRONG MERGE" if p["wrong_merges"] else "two rows"]
            if p["lost"]:
                out.append("LOST FACTS")
            elif p["displaced"]:
                out.append("replaced text kept in history")
            if p["warn_false"]:
                out.append("false warning")
            print("| %s | %s / %s | %s | %s | %s |" % (p["id"], p["relation"], p["sub"], p["key_mode"], rule(p), ", ".join(out)))

    u, a = idx(up), idx(post)
    pre = idx(data["pre"]) if "pre" in data else u
    print("\n#### Pairs where the fork after does worse than upstream\n")
    n = 0
    for pid in sorted(a):
        rs = worse(u[pid], a[pid])
        if rs:
            n += 1
            p = a[pid]
            print("- **%s** (%s / %s, key mode %s): %s. Fired: %s. Upstream: dup %d, wrong %d, lost %d." % (
                pid, p["relation"], p["sub"], p["key_mode"], "; ".join(rs), rule(p), u[pid]["dup_left"], u[pid]["wrong_merges"], u[pid]["lost"]))
    print("\n%d pairs." % n)
    print("False topic-change warnings, removed in L7 (second save on a row the same memory wrote): %s" % (", ".join(pid for pid in sorted(a) if a[pid]["warn_false"]) or "none"))
    print("Pairs with fewer duplicates than upstream: %d" % sum(1 for pid in a if a[pid]["dup_left"] < u[pid]["dup_left"]))
    if "post-off" in data:
        o = idx(data["post-off"])
        diff = lambda x, y: [pid for pid in a if any(x[pid][k] != y[pid][k] for k in CMP)
                             or any(x[pid][w].get("candidates") != y[pid][w].get("candidates") or x[pid][w]["merged"] != y[pid][w]["merged"]
                                    or x[pid][w]["row"] != y[pid][w]["row"] or x[pid][w].get("marks") != y[pid][w].get("marks") for w in ("first", "second"))]
        print("Pairs where the fork after with off differs from %s: %s" % ("the fork before" if "pre" in data else "upstream", ", ".join(diff(o, pre)) or "none"))
        if "pre" in data:
            print("Pairs where the fork before differs from upstream: %s" % (", ".join(diff(pre, u)) or "none"))

    if post_key == "post-def":
        owners = defaultdict(list)
        for pid, p in a.items():
            for w in ("first", "second"):
                owners[p[w]["row"]].append(pid)
        show = lambda pid, w: "title `%s`, topic_key `%s`, content: %s" % (fixture[pid][w]["title"], fixture[pid][w].get("topic_key", ""), fixture[pid][w]["content"])
        print("\n#### Every wrong likely_duplicate mark, fork after (default)\n")
        nw = 0
        for pid in sorted(a):
            for w in ("first", "second"):
                sv = a[pid][w]
                for c, m in zip(sv.get("candidates") or [], sv.get("marks") or []):
                    if m and (a[pid]["relation"] == "different" or c not in {a[pid]["first"]["row"], a[pid]["second"]["row"]}):
                        nw += 1
                        own = owners.get(c, ["?"])
                        print("- **%s** %s save (%s / %s) marked row %d, owned by pair %s:" % (pid, w, a[pid]["relation"], a[pid]["sub"], c, ", ".join(own)))
                        print("  - this save: %s" % show(pid, w))
                        for o in own:
                            if o in fixture:
                                print("  - marked memory (%s first): %s" % (o, show(o, "first")))
        print("\n%d wrong marks (the scorer counts %d)." % (nw, sum(a[x][w]["marks_other_memory"] for x in a for w in ("first", "second"))))
        print("\n#### Every stray (same / update pair left as two rows) whose twin the second save did not list, fork after (default)\n")
        nm = 0
        for pid in sorted(a):
            p = a[pid]
            if p["relation"] != "different" and p["dup_left"] > 0 and not p["twin_in_candidates"]:
                nm += 1
                print("- **%s** (%s / %s, key mode %s, lang %s, project %s)" % (pid, p["relation"], p["sub"], p["key_mode"], p["lang"], p["project"]))
                print("  - first: %s" % show(pid, "first"))
                print("  - second: %s" % show(pid, "second"))
                print("  - second save response: `%s`" % p["second"]["response"])
        print("\n%d misses (%d translations)." % (nm, sum(1 for pid in a if a[pid]["sub"] == "translation" and a[pid]["dup_left"] > 0 and not a[pid]["twin_in_candidates"])))

    for pid in verb:
        if pid not in a:
            continue
        p, fx = a[pid], fixture[pid]
        print("\n#### Verbatim %s\n" % pid)
        print("%s / %s, project `%s`, scope `%s`, lang %s, key mode %s" % (p["relation"], p["sub"], p["project"], p["scope"], p["lang"], p["key_mode"]))
        for w in ("first", "second"):
            s = fx[w]
            print("- %s: title `%s`, topic_key `%s`, content: %s; keep: %s" % (w, s["title"], s.get("topic_key", ""), s["content"], json.dumps(s["keep"], ensure_ascii=False)))
        for label, r in (("upstream", u[pid]), ("fork after", p)):
            print("- %s: rows %d / %d, dup %d, wrong %d, lost %d, displaced %d; fired: %s" % (label, r["first"]["row"], r["second"]["row"], r["dup_left"], r["wrong_merges"], r["lost"], r["displaced"], rule(r)))
        print("- fork after, first save response: `%s`" % p["first"]["response"])
        print("- fork after, second save response: `%s`" % p["second"]["response"])


if __name__ == "__main__":
    main()
