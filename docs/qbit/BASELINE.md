# Performance baseline (E3)

Every change in qbit-jay is compared against this baseline. This first version
measures **upstream Engram unchanged**, before any rename.

- Measured: 2026-11-26
- Commit: `11521f4f3776db6d94dc17c11731bad35b71c7bc` (`v3.7.2-92-g11521f4`)
- Status: **complete for E3 on Linux**. Test suite and race suite green on
  2026-11-27 after installing `jq` and `build-essential` in WSL; see
  [Test suite](#test-suite). Items outside E3 on Linux are listed in
  [Not measured or not passing](#not-measured-or-not-passing).

## Environment

| Item | Value |
| --- | --- |
| Host | Windows 11 with WSL2, distro Ubuntu 26.04, kernel `6.18.58.1-microsoft-standard-WSL2` |
| CPU | AMD Ryzen 7 7435HS, 16 threads |
| Memory | 15.5 GiB visible to WSL |
| Go | `go1.26.11 linux/amd64`, `GOTOOLCHAIN=local` |
| File system | ext4 inside WSL (the clone and the data directory are not on a Windows mount) |
| C compiler | none on 2026-11-26; GCC 15.2.0 (`build-essential`) from 2026-11-27 |

Numbers from another machine are not comparable with these. Compare a change
only against a baseline measured on the same machine in the same session.

## Build

| Measure | Value |
| --- | --- |
| Release binary (`CGO_ENABLED=0`, `-trimpath -ldflags '-s -w'`) | 22,962,338 bytes (21.9 MiB) |
| Default-flags binary (`CGO_ENABLED=0`) | 32,573,032 bytes (31.1 MiB) |
| Cold build, empty caches | 50.2 s |

The release binary is the reference for the size gate (growth of at most 10 %:
25,258,571 bytes).

## Test suite

Reference run, 2026-11-27 (`jq` 1.8.1, GCC 15.2.0, `make` 4.4.1 installed):

| Measure | Value |
| --- | --- |
| `go test -count=1 ./...` | exit 0 after 97.7 s |
| Packages passing | 35 |
| Packages failing | 0 |
| Failing tests | 0 |
| Packages without test files | 5 |
| `go test -race -count=1 ./...` | exit 0 after 741.7 s, 35 packages passing, 0 failing |

First run, 2026-11-26, without `jq` or a C compiler: `go test ./...` exited 1
after 112.7 s with 30 failing tests, all in `plugin` (the Claude Code and Codex
hook scripts need `jq`). With `jq` installed all of them pass, including the
Windows hook tests whose cause was not confirmed then.

GCC needs the C headers of `libc6-dev`: with `gcc` alone, cgo is enabled and
`runtime/cgo` fails to compile (`stdint.h: No such file or directory`).
Install `build-essential`, not just `gcc`.

## Store benchmarks

The benchmark expression of the upstream performance ratchet
(`scripts/perf-ratchet.sh`), `-benchtime=1s -count 10`, summarized by
`benchstat`. The corpus is the one the benchmarks build themselves.

| Benchmark | Time per operation | Memory per operation | Allocations |
| --- | --- | --- | --- |
| `ScanProject_Page5000` | 939.7 ms ± 15 % | 79.09 MiB | 428.1 k |
| `Search_AllMode_Hit` | 48.63 ms ± 7 % | 45.50 KiB | 478 |
| `Search_AnyMode_Hit` | 39.61 ms ± 3 % | 45.41 KiB | 481 |
| `Search_NoHit` | 574.3 µs ± 8 % | 11.14 KiB | 120 |
| `Search_TypeFilter` | 36.07 ms ± 5 % | 46.05 KiB | 481 |
| `Search_Limit20` | 48.23 ms ± 8 % | 79.69 KiB | 829 |
| `SearchContext_AllMode_Hit` | 47.77 ms ± 4 % | 45.47 KiB | 478 |

The table is the 2026-11-26 run. The 2026-11-27 run, same commit and machine,
gave `ScanProject_Page5000` 925.1 ms ± 5 %, `Search_AllMode_Hit` 53.06 ms,
`Search_AnyMode_Hit` 42.32 ms, `Search_NoHit` 672.3 µs, `Search_TypeFilter`
41.55 ms, `Search_Limit20` 55.57 ms and `SearchContext_AllMode_Hit` 52.72 ms,
with identical memory per operation. Up to 17 % apart between days: another
reason to compare candidate and baseline in the same session.

## Latency, startup and memory through MCP

Measured from outside the binary by `scripts/qbit/e3latency`, which speaks MCP
over stdio to `engram mcp --tools=agent`, as an agent does. One long-lived
server receives the whole workload; startup is timed on fresh processes
against the seeded database.

Workload: 2,300 saved memories (4,716,010 bytes of content, mean 2,050
bytes, 79 % with a `topic_key`), then 300 searches of one to three words (a
quarter with `match_mode=any`), then 100 context requests. The corpus is
synthetic and deterministic (seed `20261126`); it imitates the size and shape
of the audited database, not its language or its real queries. No call failed
in any run.

Three complete runs. The table shows the median of the three and, in
parentheses, the lowest and highest.

| Operation | Samples per run | p50 (ms) | p95 (ms) |
| --- | --- | --- | --- |
| `mem_save` | 2,300 | 42.7 (42.5–43.7) | 104.8 (65.0–108.6) |
| `mem_search` | 300 | 31.0 (29.0–31.2) | 43.1 (38.9–45.3) |
| `mem_context` | 100 | 56.3 (51.1–107.6) | 65.5 (59.7–128.2) |
| MCP startup, spawn to `initialize` response | 30 | 19.8 (19.8–38.7) | 25.0 (24.6–50.7) |
| CLI startup, `engram version` | 30 | 5.0 (4.8–6.9) | 8.2 (6.5–12.7) |

| Measure | Value |
| --- | --- |
| Peak resident memory after `initialize` (seeded database) | 19.9 MB |
| Peak resident memory after the workload | 35.6 MB |
| Data directory after the workload | 27.7 MB (5.9 times the saved content) |
| `mem_context` response | 7,658 bytes, about 1,914 tokens at 4 bytes per token |
| Mean `mem_search` response | 10,495 bytes |
| Tools in the `agent` profile | 23 |
| `tools/list` response | 30,063 bytes |

On an empty database, MCP startup was 11.6 ms p50 and 15.3 ms p95, with
16.0 MB of peak resident memory (one run of 30 starts).

### Run-to-run variation

The spread between runs is far larger than the 5 % of the latency and startup
gates. The first run was about twice as slow as the other two for
`mem_context` and MCP startup, and the p95 of `mem_save` ranged from 65 ms to
109 ms. A single run of the candidate compared against the numbers above
cannot show a 5 % difference. To decide a gate, measure baseline and candidate
alternately in the same session, several runs each, and compare the medians.

## Evaluators E1, E2 and E3 (task T0.8)

Run by `scripts/qbit/eval-baseline.sh` (the `internal/qbit/eval` package,
`-tags eval`), alternating fork and upstream, two rounds, in one session on the
same machine as above (Ryzen 7 7435HS, WSL2 Ubuntu 26.04, Go 1.26.11, ext4,
both trees built from WSL-native clones with `core.autocrlf=false`).

- Upstream: `11521f4` unchanged. It has no eval package, so a temporary clone
  received a copy of it with two mechanical edits: the store import path
  (`github.com/qbitdevz/qbit-jay/` to `github.com/Gentleman-Programming/engram/v3/`)
  and `store.DatabaseFile` replaced by the literal `"engram.db"`. Nothing else.
- Fork: branch `feat/t08-evaluators` at `878b57e` (evaluators and script; the
  later merge of `origin/main` changes no code the evaluators call).
- Corpus: synthetic, deterministic, seed `20261128`, sizes 1,000 and 10,000
  memories (project filter, 100 k not run, see below). No real data.
- Same-session caveat: the numbers are comparable only with each other; run
  to run the latency varied by up to about 10 %.

### E1: context (audit method)

Hit rate is the share of sessions whose context contains at least one memory
the session needed; recall is the share of needed memories included.

| Size | Budget | Sessions | Hit rate | Recall | Mean bytes |
| --- | --- | --- | --- | --- | --- |
| 1,000 | 4,096 | 83 | 44.6 % | 36.7 % | 4,084 |
| 1,000 | 16,384 | 83 | 74.7 % | 65.7 % | 6,956 |
| 1,000 | unbounded | 83 | 74.7 % | 65.7 % | 6,956 |
| 10,000 | 4,096 | 842 | 30.4 % | 22.3 % | 4,095 |
| 10,000 | 16,384 | 842 | 61.4 % | 49.3 % | 7,040 |
| 10,000 | unbounded | 842 | 61.4 % | 49.3 % | 7,040 |

Fork and upstream are identical in every cell, in both rounds: the fork has
not yet changed retrieval. These are the numbers a change to `mem_context`
must beat.

### E2: search

450 queries (150 memories, three each: `same` paraphrase, `kw` keywords,
`cross` other language) through the real `SearchPreviewsContext`, limit 10.
Fixture: `internal/qbit/eval/testdata/e2_queries.json`, written once by an LLM
(Claude, as the coding agent of this task) after reading the 150 synthetic
memories, not from templates; `testdata/README.md` explains how to
regenerate it. Fork and upstream give identical results.

| Size | Mode | recall@5 | recall@10 | MRR | Zero results |
| --- | --- | --- | --- | --- | --- |
| 1,000 | all | 49.3 % | 49.3 % | 0.487 | 48.7 % |
| 1,000 | any | 39.3 % | 40.2 % | 0.377 | 0.0 % |
| 10,000 | all | 49.3 % | 49.3 % | 0.449 | 44.0 % |
| 10,000 | any | 37.1 % | 37.3 % | 0.329 | 0.0 % |

By kind at 10,000, `all` mode: `kw` 100 % recall@5 (MRR 0.906), `same` 43.3 %,
`cross` 4.7 % (76 % zero results). Spanish query against English memory:
0.0 % recall and 72.5 % zero results. The `any` mode never returns nothing
but ranks worse. Cross-language retrieval is the weak spot.

### E3: performance

Store level (`internal/qbit/eval`), median of two rounds is not meaningful at
two samples, so both rounds are shown (fork / upstream, ms):

| Size | Load s | DB MiB | Search p50 | Search p95 | Context p50 | Context p95 |
| --- | --- | --- | --- | --- | --- | --- |
| 1,000, round 1 | 3.1 / 3.5 | 5.0 / 5.0 | 5.00 / 5.35 | 9.55 / 10.28 | 2.12 / 2.52 | 3.42 / 3.96 |
| 1,000, round 2 | 3.2 / 3.4 | 5.0 / 5.0 | 5.60 / 5.31 | 11.40 / 10.56 | 2.12 / 2.14 | 3.59 / 3.16 |
| 10,000, round 1 | 42.9 / 38.4 | 38.3 / 38.3 | 17.63 / 16.94 | 36.44 / 32.90 | 14.30 / 12.77 | 21.21 / 19.24 |
| 10,000, round 2 | 35.2 / 37.6 | 38.3 / 38.3 | 17.75 / 17.11 | 37.67 / 35.20 | 12.93 / 13.17 | 19.77 / 19.54 |

Through MCP (`scripts/qbit/e3latency`, one run each, alternating fork then
upstream, 10,000 memories, 20,349,822 bytes of content, 300 searches, 100
contexts; the first sequential run in the session, so one sample per tree):

| Measure | Fork (`878b57e`) | Upstream (`11521f4`) |
| --- | --- | --- |
| `mem_save` p50 / p95 (ms) | 91.7 / 188.1 | 96.3 / 179.2 |
| `mem_search` p50 / p95 (ms) | 90.8 / 133.0 | 84.8 / 124.1 |
| `mem_context` p50 / p95 (ms) | 198.0 / 230.7 | 185.9 / 204.8 |
| MCP startup p50 / p95 (ms) | 32.7 / 40.3 | 32.8 / 35.3 |
| CLI startup p50 / p95 (ms) | 4.06 / 4.74 | 4.05 / 5.09 |
| Peak RSS after `initialize` | 19.7 MiB (20,220 kB) | 19.4 MiB (19,820 kB) |
| Peak RSS after workload | 36.7 MiB (37,592 kB) | 36.1 MiB (36,932 kB) |
| Data directory | 113,881,121 B | 113,860,641 B |
| `mem_context` response | 7,711 B | 7,709 B |
| `tools/list` response | 30,115 B | 30,063 B |

The differences between fork and upstream are within the run-to-run
variation already documented; they show no regression, and they do not prove
the absence of a 5 % one (see Run-to-run variation).

## M3: context by relevance (S8), after the latency and query fixes

Second measurement, 2026-12-01, same evaluator (`TestEvalM3`), same corpus,
same signal worlds and same ground truth as the first one (next section, kept
unchanged as "before"). Code under test: `ba65ead` plus the slimmer mirror
statement of the commit that adds this section. Same Windows machine; each
latency table compares rows of one run, and the 10,000 run was slower overall
than the first one (recency p95 83.5 ms against 71.7 ms), so only the
percentages are comparable between runs.

**Result: S8 is still not met.** Bytes hold. The latency gate now holds for the
path without signals (+3.0 % and +4.1 %) and still fails when signals are
present (+24 % to +67 %). The hit-rate gate holds at 1,000 memories and fails at
10,000 (+6.8 points without `query`, +4.6 with it), where the first measurement
passed it by 0.1 point.

### Where the time went (10,000 memories, ms per `mem_context`, before the fix)

Temporary per-stage timers in the store, removed afterwards, 120 calls per row,
projects rotated, signals injected.

| Stage | recency | relevance, no signals | git signals | git signals + query |
| --- | --- | --- | --- | --- |
| Recent Sessions (`recentSessions`) | 13.8 | 14.0 | 16.0 | 14.6 |
| Pinned | 10.2 | 10.4 | 11.4 | 10.5 |
| Recent window | 21.9 | 21.5 | 23.8 | 22.6 |
| Prompts | 2.0 | 2.0 | 2.3 | 2.2 |
| ODD mirror lookup | - | 10.8 | 12.3 | 11.7 |
| Topic-key `LIKE` scan | - | - | 13.9 | 21.6 |
| Full-text candidate searches | - | - | 75.0 | 170.9 |
| Scoring and selection | - | 0.1 | 0.5 | 0.8 |
| Total per call | 48.0 | 58.9 | 155.3 | 255.2 |

The extra cost was entirely candidate gathering. The ODD lookup scanned every
project row (`LIKE` is case-insensitive, so SQLite could not use the topic-key
index); the `LIKE` scan read every row of the project; the full-text searches
used the trigram index in `any` mode and ranked every match. There is no
rescan of the Recent Sessions data (it is read once and reused to free bytes);
the Sessions, Pinned, Recent window and Prompts queries are upstream's, cost
the same in both paths, and are about 48 ms by themselves at this size.

Measured on the way (same machine): a bounded lookup costs about 3 ms fixed
plus 8 microseconds per row examined (4.1 ms at a 100-row window, 7.6 ms at 300,
18 ms at 2,000); full-text terms cost about 3 ms each cold and grow with the
number of matches.

### What changed

- No signals, no extra queries: the active ODD mirrors are read in the same
  statement as the recent window (topic-key range on `idx_obs_topic`), so the
  fallback runs exactly recency's queries (a test counts them). The compaction
  context with no signals skips its candidate pool too.
- Candidates for the signals: one statement over the title and topic key of the
  newest 500 memories of the project, groups (`query`, git signals) capped
  apart, at most 6 terms per group, longest first. The full-text searches and
  the `LIKE` scan are gone. The branch's own mirror (`odd/<slug>/tasks`) is
  found by exact key whatever its age.
- `query` evidence: no promotion on a single body-only token; title and topic
  key outweigh the body; query-only evidence may replace at most a quarter of
  the window (was half). Each rule has a unit test.
- ODD clock seam: `RelevanceContextRanker{Now: ...}`; the evaluator passes the
  replayed session start.

### Before and after

Hit rate and points over recency, realistic world, 16,384 bytes (4,096 in
brackets); "before" is the first measurement.

| Size | Strategy | Before | After |
| --- | --- | --- | --- |
| 1,000 | git signals | 92.8 % **+18.1** (83.1 %) | 92.8 % **+18.1** (83.1 %) |
| 1,000 | git signals + query | 88.0 % **+13.3** (80.7 %) | 89.2 % **+14.5** (80.7 %) |
| 1,000 | query only | 71.1 % -3.6 (47.0 %) | 75.9 % +1.2 (49.4 %) |
| 10,000 | git signals | 71.5 % **+10.1** (54.9 %) | 68.2 % **+6.8** (55.5 %) |
| 10,000 | git signals + query | 69.4 % **+8.0** (47.7 %) | 66.0 % **+4.6** (47.0 %) |
| 10,000 | query only | 54.9 % -6.5 (33.6 %) | 57.1 % -4.3 (36.9 %) |
| 10,000 | ideal world, git signals | 85.4 % +24.0 | 81.0 % +19.6 |
| 10,000 | ideal world, git signals + query | 81.5 % +20.1 | 77.4 % +16.0 |

Recency and the signals-removed fallback are unchanged in every cell (74.7 % and
61.4 % at 16,384; 0 contexts differ in the observations section). One signal at
a time, 16,384 bytes, realistic (before in brackets): 10,000 branch +3.0 (+3.2),
files +0.0 (+0.0), folder +5.2 (+7.1); 1,000 branch +8.4, files +0.0, folder
+18.1 (same).

Latency of `FormatContextWithOptions`, 16,384 bytes, p95 and p95 against
recency in the same run (before in brackets):

| Size | Strategy | p50 ms | p95 ms | p95 vs recency | Round p95 ms |
| --- | --- | --- | --- | --- | --- |
| 1,000 | recency | 19.27 | 26.45 | - | 26.3 / 27.1 / 25.8 |
| 1,000 | relevance, signals removed | 20.58 | 27.24 | **+3.0 %** (+9.5 %) | 27.6 / 28.1 / 26.2 |
| 1,000 | relevance, git signals | 26.20 | 36.65 | +38.6 % (+165.2 %) | 37.2 / 36.8 / 35.7 |
| 1,000 | relevance, git signals + query | 29.66 | 44.17 | +67.0 % (+346.3 %) | 44.6 / 44.5 / 42.6 |
| 10,000 | recency | 62.03 | 83.48 | - | 78.2 / 85.3 / 85.8 |
| 10,000 | relevance, signals removed | 63.70 | 86.89 | **+4.1 %** (+24.2 %) | 81.6 / 89.1 / 87.2 |
| 10,000 | relevance, git signals | 75.66 | 103.87 | +24.4 % (+199.8 %) | 94.3 / 106.4 / 105.0 |
| 10,000 | relevance, git signals + query | 87.72 | 119.03 | +42.6 % (+382.9 %) | 108.0 / 121.4 / 121.2 |

The signals-removed rows are inside the +5 % gate, but the margin is thin: at
10,000 one round is +4.4 %, +4.6 %, +1.6 %, and the run-to-run spread of the
recency p95 is about 10 %. Three rounds of 200 calls do not prove an absence of
a 5 % regression.

Injected bytes: mean at or below recency in every row; 0 of 83 and 0 of 842
sessions larger than recency at 16,384 and unbounded; at 4,096, 6 of 842
sessions slightly larger (inside the cap), as before.

Git signal cost, cold cache, temporary repository of 300 files, 30 calls: p50
24.8 to 27.6 ms; at the shipping 50 ms limit 29 and 30 of 30 calls got signals
(26 of 30 in the first measurement).

### Why the gates still fail, and options

- **Latency with signals.** The remaining cost is one statement that reads up
  to 500 rows (about 12 ms at 10,000 memories and 6 ms at 1,000, p50 over the
  signals-removed row) plus the scoring. It is bounded by the window, not by the store, but it is not within
  5 %: a 5 % budget on a 62 ms call is 3 ms, which is the fixed cost of one
  extra statement on this driver. Options: accept an absolute budget for the
  path with signals (for example +15 ms at p95) and keep +5 % for the path
  without; or give the lookup its own small index (a covering index on project,
  title and topic key measured about 15 % faster here, not adopted: it is a
  schema change); or cache per signal set (no help for one call per session).
- **Hit rate at 10,000.** The bound that buys the latency also limits recall: a
  project of 3,000 memories has most of them outside its newest 500, and only
  title and topic-key matches are fetched. At 1,000 memories (projects under 500
  rows) nothing is lost. The window is a latency knob: a larger one trades
  milliseconds for recall at about 8 microseconds per row. Hit rate at other
  window sizes was not measured; the first measurement (full-text over all ages,
  no bound) reached +10.1 at 10,000 at +200 % latency.
- **`query`.** The rules removed single-word body matches and halved the damage
  (-6.5 to -4.3 at 10,000, -3.6 to +1.2 at 1,000) but a query alone still lowers
  the hit rate at the default budget at 10,000, and it still changes 840 of 842
  contexts. In this world half of the first prompts name a memory unrelated to
  what the session revises; a title match on such a prompt is real evidence of
  the wrong thing. Suggested, not applied: do not let a query alone replace
  recent memories (require another signal to agree with it), or only when two of
  its tokens match a title. The `query` is the only signal with this property,
  and it is the only one an agent supplies on purpose, so the right default is
  an open question for the user.
- **ODD mirrors.** The clock seam works and is unit-tested (13 and 15 day cases
  around the window, an exact-key mirror outside it). The evaluator now replays
  the corpus dates, but the generator's mirrors are `odd/tasks/<slug>-<n>`, not
  `odd/<feature>/tasks`, so the corpus still gives the signal nothing to find;
  changing that would change the world (and the E2 fixture fingerprint).

### Reproduce

`BenchmarkContextRank` (10,000 memories; `-cpuprofile` for a profile) times the
four strategies; `TestEvalM3` is as in the first measurement (about 3.5 minutes
at 1,000 memories and 35 minutes at 10,000).

## M3: context by relevance (S8), first measurement (before the fixes)

Acceptance of spec M3 (S8): at least +10 points of E1 hit rate over recency,
injected bytes at most recency's, `mem_context` p95 at most recency's + 5 %.
Measured by `TestEvalM3` (`internal/qbit/eval`, `-tags eval`), 2026-12-01, on
the code of M3 T1-T3 (`104dfbf`, `0843eab`) plus the evaluator of T5 (`92c1f6b`).
The previous section is the second measurement, after the fixes.

**Result: S8 is not met.** The hit-rate and byte gates hold on the synthetic
corpus (with the assumptions below); the latency gate fails by a wide margin.

- Machine: native Windows 11 (not the WSL of the sections above), Go
  `go1.27.4 windows/amd64`, git `2.56.1.windows.1`, `GOTOOLCHAIN=local`. CPU
  not re-read. Latencies are not comparable with the WSL tables; only the rows
  of this section are comparable with each other (interleaved in one run).
- Corpus: the E1 one (seed `20261128`, 1,000 and 10,000 memories, 83 and 842
  audited sessions). Same audit, same needed memories, same hit-rate
  definition (share of sessions whose context contains at least one needed
  memory). The recency rows reproduce the WSL numbers above to the digit
  (44.6 / 74.7 % and 30.4 / 61.4 %), so the corpus and the audit are unchanged.
- The context is the real `FormatContextWithOptions` (what `mem_context`
  calls) on the database replayed to its state at each session start. The
  signals are injected through `ContextOptions.Signals`, the ranker's own input,
  built with `ctxrank.SignalsFromStatus` (the derivation live git output also
  goes through). Git is not involved in the hit-rate and latency runs.

### How the signals are derived (assumptions of the synthetic world)

A session works on one feature: the component of the first memory it revises.
From it, `SignalsFor` builds what a person on that feature would have: branch
`feat/<component-slug>` (in the session's language), modified files
`src/<slug>/handler.ts`, `handler.test.ts`, `package.json`, working folder
`src/<slug>`, and, separately, the `query` = the session's first prompt (the
generator's own prompt text, half of which is about an unrelated memory). The
ids, keys and titles of the needed memories never appear; a test checks it.

Each of branch, files and folder is independently absent or stale (naming a
random other component). Two worlds, parameters of the world like the corpus'
`recencyBias`, not measurements of real behaviour:

| World | Signal present | Stale when present | Sessions with branch / files / folder (10,000) |
| --- | --- | --- | --- |
| realistic (headline) | 70 % | 25 % | 67.0 % / 70.4 % / 68.1 % |
| ideal (upper bound) | 100 % | 0 % | 100 % / 100 % / 100 % |

This measures the ranker's mechanism given signals of that quality. It does
not measure how often real working state looks like this.

### E1 with signals: hit rate

Hit rate (and delta vs recency, in points) at the 16,384-byte default budget
and at 4,096. The unbounded budget equals 16,384 in every row.

| Size | Strategy | Hit 4,096 | Hit 16,384 | vs recency | Recall 16,384 | Mean bytes 16,384 |
| --- | --- | --- | --- | --- | --- | --- |
| 1,000 | recency | 44.6 % | 74.7 % | - | 65.7 % | 6,956 |
| 1,000 | relevance, signals removed | 44.6 % | 74.7 % | +0.0 | 65.7 % | 6,956 |
| 1,000 | relevance, realistic, query only | 47.0 % | 71.1 % | -3.6 | 60.2 % | 6,890 |
| 1,000 | relevance, realistic, git signals | 83.1 % | 92.8 % | **+18.1** | 83.1 % | 6,873 |
| 1,000 | relevance, realistic, git signals + query | 80.7 % | 88.0 % | **+13.3** | 76.5 % | 6,884 |
| 1,000 | relevance, ideal, git signals | 97.6 % | 100.0 % | +25.3 | 88.6 % | 6,870 |
| 1,000 | relevance, ideal, git signals + query | 94.0 % | 97.6 % | +22.9 | 84.3 % | 6,882 |
| 10,000 | recency | 30.4 % | 61.4 % | - | 49.3 % | 7,040 |
| 10,000 | relevance, signals removed | 30.4 % | 61.4 % | +0.0 | 49.3 % | 7,040 |
| 10,000 | relevance, realistic, query only | 33.6 % | 54.9 % | -6.5 | 43.1 % | 6,952 |
| 10,000 | relevance, realistic, git signals | 54.9 % | 71.5 % | **+10.1** | 57.4 % | 6,948 |
| 10,000 | relevance, realistic, git signals + query | 47.7 % | 69.4 % | **+8.0** | 54.9 % | 6,952 |
| 10,000 | relevance, ideal, git signals | 76.2 % | 85.4 % | +24.0 | 68.8 % | 6,942 |
| 10,000 | relevance, ideal, git signals + query | 64.8 % | 81.5 % | +20.1 | 65.0 % | 6,952 |

One signal at a time, 16,384 bytes (vs recency, points):

| Size | World | Branch only | Files only | Folder only |
| --- | --- | --- | --- | --- |
| 1,000 | realistic | +8.4 | +0.0 | +18.1 |
| 1,000 | ideal | +19.3 | +0.0 | +25.3 |
| 10,000 | realistic | +3.2 | +0.0 | +7.1 |
| 10,000 | ideal | +16.7 | +0.0 | +25.5 |

Fallback: with the signals removed the ranker selects the same observations as
recency in every audited session (0 of 83 and 0 of 842 differ in the "Recent
Observations" section) and has the same hit rate and recall; the only
difference is the omitted empty sessions (H13), which never makes the context
larger.

Reading it:

- With git signals and no `query`, the +10 gate holds in the realistic world:
  +18.1 (83 sessions) and +10.1 (842 sessions) at 16,384 bytes. The 10,000
  margin is 0.1 points, inside the sampling noise of 842 sessions (roughly
  +-3 points); do not read it as a pass with room to spare.
- With the `query` added the 10,000 corpus falls to +8.0, under the gate, and
  the `query` alone is worse than recency at the default budget (-3.6, -6.5).
  It is better only at the 4,096 budget (+2.4, +3.2).
- Files alone do nothing here (0 contexts change). The ranker credits a
  modified file only when its path or file name appears in a memory, and the
  synthetic memories never mention paths (real ones do, in their "Where"
  line). This corpus cannot evaluate the file signal.
- The ideal world is an upper bound, not a forecast.

### Injected bytes

Mean bytes are at or below recency in every row and budget (table above). Per
session, 0 of 83 and 0 of 842 contexts are larger than recency's at 16,384 and
unbounded. At 4,096, 6 of 842 sessions (10,000 corpus, the strategies that use
git signals or a query) receive a slightly larger context than recency, still
within the 4,096 cap: recency's last bullet did not fit and the ranker found
smaller ones.

### Latency of `mem_context` (store level, 16,384 bytes)

`FormatContextWithOptions` on the flat corpus, three rounds of 200 calls per
strategy, strategies interleaved call by call and rotated, 20 warm-up calls
per round dropped. Signals are injected, so this is the ranker's own cost
without git. "Round p95" shows the spread between rounds.

| Size | Strategy | p50 ms | p95 ms | p95 vs recency | Round p95 ms |
| --- | --- | --- | --- | --- | --- |
| 1,000 | recency | 21.03 | 27.27 | - | 27.5 / 27.8 / 26.6 |
| 1,000 | relevance, signals removed | 23.61 | 29.85 | +9.5 % | 30.4 / 29.1 / 29.7 |
| 1,000 | relevance, git signals | 50.81 | 72.32 | +165.2 % | 70.8 / 73.1 / 69.0 |
| 1,000 | relevance, git signals + query | 91.01 | 121.68 | +346.3 % | 117.3 / 129.6 / 113.5 |
| 10,000 | recency | 52.57 | 71.67 | - | 70.1 / 74.6 / 70.8 |
| 10,000 | relevance, signals removed | 65.52 | 88.98 | +24.2 % | 87.3 / 91.7 / 88.7 |
| 10,000 | relevance, git signals | 148.50 | 214.87 | +199.8 % | 213.7 / 221.6 / 211.0 |
| 10,000 | relevance, git signals + query | 266.40 | 346.13 | +382.9 % | 343.5 / 348.5 / 344.2 |

The +5 % gate fails in every row, including the fallback without signals
(every round is above recency's). The mean context size in this run is 5.4 KB
for all strategies, so the cost is candidate gathering, not rendering.

### Cost of the git signal (this machine)

`ctxrank.Collect` with a cold cache against a temporary repository (300
tracked files, 5 modified, 1 untracked, branch `feat/website-v2`), 30 calls per
setting, once per size run:

| Run | Timeout | Calls with signals | p50 ms | p95 ms |
| --- | --- | --- | --- | --- |
| 1,000 | 50 ms (shipping default) | 26 of 30 | 27.6 | 51.5 |
| 1,000 | 2,000 ms | 30 of 30 | 24.6 | 64.5 |
| 10,000 | 50 ms (shipping default) | 29 of 30 | 25.2 | 29.2 |
| 10,000 | 2,000 ms | 30 of 30 | 24.5 | 26.5 |

A call inside the 5-second cache costs under a microsecond. So a cold
`mem_context` pays about 25 ms of git on top of the ranker's own cost, at most
once per 5 s and directory, and the 50 ms limit fails sometimes (4 of 30 in the
first run) even on a small repository. The earlier note that `git status` takes
about 100 ms on this machine (M3 log L7) refers to a larger repository (the
working tree of this project); it was not re-measured here, and there the 50 ms
limit always falls back to recency.

### What limits the score, and suggested changes

Not applied: the scoring was not tuned to this evaluator.

1. **Latency (the gate that fails).** The candidate gathering is SQL work on
   every call: the active-mirror query, `LIKE` scans over topic keys, and up to
   two full-text searches (query, git terms). The fallback already pays
   +9.5 % / +24.2 % although nothing is searched, which points at work that
   runs without signals (the ODD-mirror query and the Recent Sessions scan);
   that attribution was read from the code, not profiled. Suggested: run no
   candidate query when there are no signals and no active mirrors; fold the
   candidate sources into one query; cache the result per project and signal set
   for a few seconds like the git signals; profile before choosing.
2. **`query`.** A natural-language prompt carries generic words ("continue",
   "sigamos"). A content-only match is worth 0.75 per token, and any memory with
   a signal score outranks a recent one, up to half of the window. So the
   `query` replaces recent memories that were needed with ones that merely share
   a common word (it changed 840 of 842 contexts). Suggested: do not promote on
   content-only matches of a single token; require a title or topic-key match
   or at least two distinct tokens; add inverse-frequency weighting; cap the
   replacements when the evidence is query-only.
3. **Folder and branch are strong because the corpus names the component in
   every title.** Real titles may not; the real gain is unmeasured.
4. **Files.** Needs memories that mention paths. Suggested: add a "Where" line
   to a fixture variant of the corpus, or evaluate on a real database copy.

### Not measured in this section

- ODD-mirror signal: not exercised. The ranker's mirror query matches topic
  keys `odd/*/tasks` updated within 14 days of the wall clock; the synthetic
  mirrors use `odd/tasks/<slug>-<n>` and are dated January to July 2026. Fixing
  it needs a clock seam in `internal/store` and a generator change that would
  invalidate the E2 fixture fingerprint; both outside this task's surfaces.
- Real database with signals: E1 on `QBIT_JAY_EVAL_DB` has no branch or file
  history, so signals cannot be replayed on it. Not run.
- Session-start hooks do not send `cwd` or `query` yet (M3 log L8), so at
  session start the git signals above would be absent until the plugins send
  `cwd`; the gain applies to calls that provide it.
- Latency through MCP (`scripts/qbit/e3latency`) and with git included end to
  end; one machine, one run per size; Linux/WSL not repeated; 100,000 memories.

### Reproduce

```sh
QBIT_JAY_EVAL_M3=1 QBIT_JAY_EVAL_SIZES=1000,10000 QBIT_JAY_EVAL_M3_JSON=m3.json \
  GOTOOLCHAIN=local go test -tags eval -count=1 -run TestEvalM3 -timeout 240m -v ./internal/qbit/eval/
```

About 5 minutes at 1,000 memories and 55 minutes at 10,000 on this machine
(the replay writes through the store). Without `QBIT_JAY_EVAL_M3=1` the test is
skipped. `TestRankStrategiesOnASmallCorpus` and
`TestSignalsForIsDeterministicAndDoesNotLeakTheAnswer` run by default under
`-tags eval` and check the fallback, the byte bound and the absence of leakage.

## M11: speed profile (T1), fork against upstream

Measure only; no product code changed. 2026-12-01, same Windows 11 / WSL2 Ubuntu
machine and toolchain as above (16 threads, ext4, `go1.26.11`, `GOTOOLCHAIN=local`).
Fork `ec68056` (M3 merged, ranker default recency) against upstream `11521f4`
unchanged, interleaved fork then upstream, 3 rounds, fresh copy of the database
per run. Every binary ran with a temporary HOME, `QBIT_JAY_DATA_DIR`,
`PI_CODING_AGENT_DIR` and `QBIT_JAY_NO_IMPORT=1`.

How it was measured (`scripts/qbit/m11-profile.sh`, `internal/qbit/eval/m11*.go`,
`-tags eval`): the E3 flat corpus (seed `20261126`, 10,000 and 100,000
memories, one session per project, loaded through the store, timestamps
patched, planner statistics dropped, so the database has none, like a real
one). Per run and operation: 500 `mem_search` (the E3 workload: 1-3 title
words, a quarter `any`, limit 10), 240 `mem_context` (16,384 bytes, 20 pinned,
projects rotated) and 200 `mem_save` (new memories from the generator, 79 %
with a topic key, all inserts), each after 30 untimed warm-up calls. "Store"
calls `SearchPreviewsContext`, `FormatContextWithOptions` and `AddObservation`.
"MCP" sends a `tools/call` JSON-RPC message to the server's `HandleMessage` in
the same process (decode, project resolution, handler, formatting, response JSON
encoding; no stdio). Stdio latency was not re-measured here; the stdio numbers
of E3 above stand. Percentiles are nearest-rank per run; the tables show the
median of the 3 rounds and, in brackets, the lowest and highest round.

### Latency, p50 and p95 (ms), flat corpus

10,000 memories (database 38.3 MiB, store open 19 ms):

| Operation | Fork p50 | Upstream p50 | p50 diff | Fork p95 | Upstream p95 | p95 diff |
| --- | --- | --- | --- | --- | --- | --- |
| store `mem_save` | 1.94 (1.83-2.53) | 1.99 (1.93-2.02) | -2.6 % | 9.49 (9.28-15.87) | 8.93 (8.71-9.26) | +6.3 % |
| store `mem_search` | 20.62 (20.21-23.13) | 19.46 (18.73-23.97) | +6.0 % | 42.15 (39.59-46.41) | 37.02 (36.89-47.27) | +13.8 % |
| store `mem_context` | 14.38 (13.90-15.68) | 13.74 (13.72-15.54) | +4.7 % | 21.75 (20.36-24.63) | 20.76 (20.23-25.05) | +4.7 % |
| MCP `mem_save` | 77.12 (76.92-77.28) | 71.86 (66.69-79.58) | +7.3 % | 113.41 (108.97-208.89) | 111.71 (99.96-120.51) | +1.5 % |
| MCP `mem_search` | 22.18 (20.74-24.06) | 21.13 (19.62-22.71) | +5.0 % | 40.39 (40.11-47.00) | 40.87 (36.35-43.29) | -1.2 % |
| MCP `mem_context` | 23.19 (22.78-23.57) | 22.81 (22.20-25.67) | +1.7 % | 34.66 (33.93-34.80) | 34.17 (32.51-40.53) | +1.4 % |

100,000 memories (database 391.7 MiB, store open 92 ms):

| Operation | Fork p50 | Upstream p50 | p50 diff | Fork p95 | Upstream p95 | p95 diff |
| --- | --- | --- | --- | --- | --- | --- |
| store `mem_save` | 1.83 (1.80-1.85) | 1.90 (1.71-2.12) | -3.6 % | 8.47 (8.23-8.72) | 9.04 (8.43-9.06) | -6.3 % |
| store `mem_search` | 75.83 (74.58-79.59) | 79.78 (72.11-81.44) | -5.0 % | 186.46 (182.32-200.07) | 195.40 (176.33-201.83) | -4.6 % |
| store `mem_context` | 137.18 (133.33-139.25) | 146.14 (135.56-147.63) | -6.1 % | 199.06 (198.04-207.17) | 208.26 (187.75-217.96) | -4.4 % |
| MCP `mem_save` | 357.10 (340.09-386.96) | 363.11 (335.67-389.09) | -1.7 % | 537.54 (514.44-574.38) | 549.64 (510.22-615.42) | -2.2 % |
| MCP `mem_search` | 77.14 (73.80-79.47) | 78.81 (70.95-84.30) | -2.1 % | 186.18 (184.49-186.82) | 192.12 (181.01-197.48) | -3.1 % |
| MCP `mem_context` | 226.78 (221.33-231.96) | 236.16 (215.81-246.97) | -4.0 % | 315.04 (291.33-329.51) | 348.68 (300.41-351.02) | -9.6 % |

Reading: fork and upstream are the same speed. The differences are inside the
round-to-round spread (the p95 of a round varies by 5-25 %; one 10,000
`mem_save` round has a 209 ms p95), and the sign flips between sizes, so none
of these gaps is a regression or a gain. **The fork is not faster than Engram
anywhere yet; S3 needs real work.** `mem_save` through MCP is 40 times the store
call: most of it is candidate detection (below), not the insert.

Same comparison on the E1-style database (`QBIT_JAY_M11_LOAD=sessions`: many
sessions per project, prompts, revisions; 3 rounds; 32.5 MiB at 10,000 and
310 MiB at 100,000). p95, fork / upstream, ms:

| Operation | 10,000 | 100,000 |
| --- | --- | --- |
| store `mem_save` | 8.45 / 8.47 | 8.16 / 8.30 |
| store `mem_search` | 19.08 / 19.04 | 108.44 / 105.74 |
| store `mem_context` | 34.98 / 36.07 | 352.88 / 354.61 |
| MCP `mem_save` | 85.03 / 82.19 | 335.26 / 333.04 |
| MCP `mem_search` | 19.29 / 19.09 | 106.25 / 107.59 |
| MCP `mem_context` | 45.02 / 45.38 | 440.44 / 450.33 |

Equal again (largest p50 gap +3.9 %). `mem_context` is 1.6 to 1.8 times slower on
this shape than on the flat one.

### Where the time goes (pprof, fork, 100,000 memories; 10,000 in brackets when different)

CPU and allocation profiles per operation (`QBIT_JAY_M11_PROF`); upstream was
profiled the same way and has the same shape within 2 points per stage.
Everything is inside SQLite: `Xsqlite3_step` is 98 % of CPU (85-94 % at 10,000)
for every path. JSON encoding, formatting, MCP decoding, the generation fence and
the garbage collector are each at or under 2 % of CPU.

| Operation | Stage | Share of CPU | Where |
| --- | --- | --- | --- |
| `mem_search` | FTS5 match: merge of segment iterators (`_fts5MultiIterNext` 52 %, `_fts5SegIterNext`, `_fts5MultiIterDoCompare` 15 %), bm25 over every match, then sort | 66 % (52 % at 10,000) | `store.go:6577` (`SearchPreviewsContext`: one statement, 78.3 of 78.7 ms per call) |
| | row fetch by rowid (`BtreeTableMoveto`) | 17 % | same statement |
| | page reads (`pread`) | 11 % | |
| `mem_context`, store | `recentSessions` (GROUP BY over all observations of the project's sessions) | 43 % (52 ms) | `store.go:4456` |
| | recent unpinned window (reads and sorts every project row) | 33 % (39 ms) | `store.go:5018` (`recentUnpinnedObservations`) |
| | pinned lookup (same scan, 0 rows) | 23 % (27 ms) | `store.go:4966` (`pinnedObservationsLimit`) |
| | table-row seeks (`BtreeTableMoveto`) 53 %, `pread` syscalls 35 % | | page-cache misses |
| `mem_context`, MCP | the three above | 61 % | `mcp.go:2318` |
| | context stats: `GROUP BY project ORDER BY MAX(created_at)` 52 ms + `COUNT(*)` 28 ms | 38 % | `mcp.go:2295` -> `mcp.go:97` -> `store.go:6826` / `6830` (`statsForProject`) |
| `mem_save`, MCP | `FindCandidates`: FTS5 candidate search ordered by rank, materialized | 95 % (82 % at 10,000: 50.8 of 59.7 ms) | `relations.go:441`, called from `mcp.go:1801` |
| | of it FTS5 segment merge | 57 % | |
| | allocations: `engram_save_candidate_relevant` is called per row from SQL: 297 MB of `libc.GoString` and 84 MB of `functionArgs` in 60 calls | 82 % of all allocated bytes | `candidate_relevance.go:24` (`funcTrampoline`) |
| `mem_save`, store | `COMMIT` (WAL) 2.1-4.3 ms, `INSERT` 0.3 ms, `UPDATE review_after` 0.2-0.5 ms | 18-33 % of 0.5 s | `store.go:4890`, `store.go:1097`, `store.go:11042-11050` |

Statements by time, ms per call (SQL tracing shim
`scripts/qbit/m11/store_sqltrace.go.txt`, copied into scratch trees only):

| Operation | 10,000 | 100,000 |
| --- | --- | --- |
| `mem_search` | FTS select 19.1 of 19.4 | FTS select 78.3 of 78.7; relation lookups 0.2; project exists 0.15 |
| `mem_context` | sessions 4.7, window 4.6, pinned 2.6, stats 4.3 + 2.6 | sessions 53.4, stats 51.9, window 40.2, pinned 28.1, count 27.7 |
| `mem_save`, MCP | candidates 50.8, relation insert 4.3 (3 stmts), commit 1.8 (3), insert 0.43, session upsert 0.19 | candidates 323.2, commit 2.8, relation insert 2.2, insert 0.42 |
| `mem_save`, store | commit 4.3, insert 0.3, review_after 0.2-0.4, dedupe select 0.16 | commit 3.9, review_after 0.39, insert 0.34, dedupe 0.16 |

On the E1-style database at 100,000 (traced): window 128-133 ms, `recentSessions`
69-82 ms (5 sessions), stats 49 ms, pinned 21 ms, **recent prompts 11 ms**
(`user_prompts WHERE project = ? ORDER BY created_at DESC`: no index orders by
it), candidates 225 ms, search 50 ms.

Allocations (`alloc_space`, per 60-500 call window): `os.statNolog` is the top
site in every read path (23-27 %: the generation fence stats the database file on
every query, `generation_fence.go:61`), then `truncate` (10 %) and
`strings.Builder` in `mem_context`, and `encoding/json.Marshal` (21 %) in
`mem_search`. They total 26-75 MB per window and do not move latency.

### EXPLAIN QUERY PLAN of the hot statements

Same plans with and without `ANALYZE`; statistics change nothing here.

| Statement | Plan | Note |
| --- | --- | --- |
| search (`buildSearchPreviewFTSQuery`) | `SCAN fts VIRTUAL TABLE INDEX 0:M6`, `SEARCH o USING INTEGER PRIMARY KEY`, `USE TEMP B-TREE FOR ORDER BY` | every match is ranked and sorted before `LIMIT 10` |
| context window and pinned | `SEARCH o USING INDEX idx_obs_project_lower (<expr>=?)`, `USE TEMP B-TREE FOR ORDER BY` | the order is `datetime(created_at) DESC, id DESC` filtered by `pinned`: no index provides it, so every project row is read and sorted. **Missing index** |
| `recentSessions` | `SEARCH s USING INDEX idx_sessions_project_lower`, `SEARCH o USING INDEX idx_obs_session LEFT-JOIN`, TEMP B-TREE for GROUP BY and ORDER BY | reads every observation of the project's sessions to count them |
| stats | `SEARCH observations USING INDEX idx_obs_project (project>?)` / `idx_obs_project_lower`, TEMP B-TREE for GROUP BY and ORDER BY; `COUNT(*)` walks `idx_obs_project_lower` and the table (needs `deleted_at`) | **missing covering index** |
| `FindCandidates` | `MATERIALIZE ranked`, `SCAN fts`, `SEARCH o`, correlated subquery on `idx_memrel_status_created`, TEMP B-TREE | one row per FTS match |
| M3 relevance lookup | `MERGE (UNION)` over `w` (materialized, 500 rows from `idx_obs_project_lower`), `SEARCH o USING INTEGER PRIMARY KEY`; ODD mirrors by `idx_obs_topic (topic_key>? AND topic_key<?)` | bounded by the window |
| save: topic key, dedupe, session | `idx_obs_topic`, `idx_obs_dedupe`, session by primary key | 0.05-0.2 ms each |
| project exists, relations | covering `idx_*_project_lower`, `idx_memrel_source/target` | 0.15 ms |

Unused on the hot paths: `idx_obs_created` (`created_at DESC`; every query orders
by `datetime(created_at)`) and `idx_obs_project` (only the stats `GROUP BY`
reads it).

### Index experiments (scratch copies, nothing committed)

Applied to a copy of the database before each run (`QBIT_JAY_M11_DDL`). `idxall`
is the four indexes below, `idxcand` only the last one. Fork binary unchanged,
interleaved with `ref` (no index), 3 rounds, flat corpus.

```sql
CREATE INDEX m11_ctx   ON observations(LOWER(project), pinned, datetime(created_at) DESC, id DESC) WHERE deleted_at IS NULL;
CREATE INDEX m11_sess  ON observations(session_id, created_at) WHERE deleted_at IS NULL;
CREATE INDEX m11_stats ON observations(LOWER(project), project, created_at) WHERE deleted_at IS NULL;
CREATE INDEX m11_cand  ON observations(LOWER(project), pinned, id, title, topic_key) WHERE deleted_at IS NULL;
```

p95 (ms), `idxall` / `ref`:

| Operation | 10,000 | 100,000 |
| --- | --- | --- |
| store `mem_context` | 9.82 / 19.38 (**-49.3 %**) | 99.64 / 184.10 (**-45.9 %**) |
| MCP `mem_context` | 13.53 / 30.70 (**-55.9 %**) | 121.06 / 288.36 (**-58.0 %**) |
| store / MCP `mem_search` | 36.39 / 34.44, 37.31 / 35.63 (+5.7 %, +4.7 %) | 170.37 / 172.11, 165.83 / 168.91 (-1.0 %, -1.8 %) |
| store / MCP `mem_save` | 9.17 / 8.38, 117.23 / 106.33 (+9.5 %, +10.2 %) | 8.76 / 8.26, 493.11 / 497.03 (+6.1 %, -0.8 %) |
| database size | 40.2 / 38.3 MiB (+5 %) | 414.5 / 391.7 MiB (+5.8 %) |

The write cost is inside the noise at 100,000 and about +10 % p95 at 10,000
(round spread 103-153 ms); it was not isolated. Remaining at 100,000 with the
indexes: `recentSessions` 54-60 ms (`m11_sess` does not help: the statement
counts and takes `MAX(datetime(...))` over all rows of a session, thousands per
session in this corpus), stats 7.3 + 2.8 ms, windows 0.26 ms each. The E1-style
database was not re-run with the indexes.

M3 relevance lookup (`TestM11Relevance`, store level, 16,384 bytes, signals
injected as the M3 evaluator does, 3 runs x 3 rounds x 100 calls, strategies
interleaved call by call). p95 ms. "Upstream recency" is the upstream
`mem_context` p95 of the first table (20.76 at 10,000, 208.26 at 100,000):

| Index set | Size | Fork recency | Relevance, signals removed | Git signals | Git signals + query | Git + query vs upstream recency |
| --- | --- | --- | --- | --- | --- | --- |
| none (`ref`) | 10,000 | 20.18 | 21.04 | 23.89 | 25.76 | +24.1 % |
| `idxcand` | 10,000 | 15.93 | 16.81 | 19.22 | 21.03 | +1.3 % |
| `idxall` | 10,000 | 9.95 | 11.10 | 13.41 | 15.96 | **-23.1 %** |
| none (`ref`) | 100,000 | 185.96 | 189.41 | 192.22 | 193.03 | -7.3 % |
| `idxcand` | 100,000 | 145.13 | 146.60 | 150.33 | 151.71 | -27.2 % |
| `idxall` | 100,000 | 100.89 | 103.64 | 106.53 | 107.66 | **-48.3 %** |

Relevance costs over recency in the same run (`idxall`, 10,000, p95): +1.2 ms
(signals removed), +3.5 ms (git signals), +6.0 ms (git signals + query). The
candidate statements themselves are 0.3-1.0 ms per call at 10,000 (about 0.3
statements per call); the rest is the shared Sessions/Pinned/Window/Prompts
queries, which the indexes cut. The covering index of M3 L12 (`m11_cand`) alone
is -21 % at 10,000 and -22 % at 100,000 on recency itself and on every
relevance path (it also serves `COUNT(*)`), so its gain is not specific to the
candidate lookup. **E1 hit rate was not re-measured** in this task: the indexes
do not change which rows a statement returns, but byte-identical output is
unverified until E1/E2 run on a build that has them (S4). The L12 numbers stand
(+6.8 and +4.6 points at 10,000).

### FTS5 segment merge (scratch, 10,000, flat, 3 rounds)

After `INSERT INTO observations_fts(observations_fts) VALUES('optimize')` on a
copy (`ftsopt`) against the same database without it (`ftsref`), p95 ms:

| Operation | `ftsopt` | `ftsref` | Diff |
| --- | --- | --- | --- |
| store / MCP `mem_search` | 10.58 / 11.52 | 36.62 / 36.88 | **-71.1 % / -68.8 %** |
| MCP `mem_save` | 84.12 | 101.09 | **-16.8 %** (p50 -24.6 %) |
| store `mem_save` | 8.38 | 8.68 | -3.4 % |
| store / MCP `mem_context` | 19.89 / 31.62 | 19.97 / 31.53 | 0 |
| database size | 41.8 MiB | 38.3 MiB | +9 % |

A database written one save at a time has many small FTS segments; the merge
leaves one. 230 further saves after the merge did not bring the cost back within
the run. Not measured: how fast it returns with use, the time of `optimize` at
100,000, and whether `automerge` / `usermerge` settings give the same effect
without a manual step.

### Startup and size (release binaries, `-trimpath -ldflags '-s -w'`, `CGO_ENABLED=0`)

| Measure | Fork | Upstream | Diff |
| --- | --- | --- | --- |
| Binary | 23,781,538 B | 22,962,338 B | +3.6 % |
| MCP start, 10,000 memories, p50 / p95 ms (3 runs x 30) | 21.89 (21.14-22.10) / 24.81 | 21.75 (21.56-22.00) / 23.79 | +0.6 % / +4.3 % |
| MCP start, 100,000 memories | 86.30 (85.48-88.51) / 93.90 | 87.50 (86.92-95.85) / 104.78 | -1.4 % / -10.4 % |
| `version` CLI, 10,000 | 4.12 (4.01-4.16) / 5.13 | 3.95 (3.86-4.13) / 4.57 | +4.3 % / +12.3 % |
| `version` CLI, 100,000 | 4.32 (4.26-4.45) / 5.39 | 4.15 (3.94-4.15) / 4.60 | +4.1 % / +17.2 % |
| RSS after `initialize` | 22.3 MB (22,052-22,444 kB) | 19.9 MB (19,840-20,396 kB) | +12 % |
| `tools/list` | 30,328 B | 30,063 B | +0.9 % |
| `store.New` in process, 10,000 / 100,000, p50 | 13.1 / 74.3 ms | 12.7 / 76.9 ms | equal |

MCP start grows with the database in both trees (22 ms at 10,000, 86 ms at
100,000) and `store.New` is most of it; the statement was not traced. Against
Engram the fork is already larger (+3.6 % binary, +12 % RSS, +4 % CLI start
p50): inside the old 10 % size gate, but "not worse" cannot mean "not worse than
Engram" without a decision (see L2).

### Opportunities, ranked

Gain is p95 at 10,000 against upstream unless stated, from the experiments
above. "Results" says whether returned data could change.

| # | Opportunity | Estimated gain | Cost and risk | Results could change |
| --- | --- | --- | --- | --- |
| 1 | Indexes for the context path (`m11_ctx`, `m11_stats`, `m11_cand`) | `mem_context` -49 % store / -56 % MCP at 10,000, -46 % / -58 % at 100,000; relevance with signals then -23 % against upstream at 10,000 | +5-6 % database; a migration builds them on existing databases (time at 100,000 not measured); writes +0-10 % p95 (unresolved); low risk | No: same statements, same order; the index expression must match `datetime(created_at)` exactly. Verify byte-identical with E1/E2 |
| 2 | FTS5 segment merge (`optimize`, or `automerge` settings) | `mem_search` -69 to -71 %, MCP `mem_save` -17 % (p50 -25 %) | +9 % database; when to run it and its cost at 100,000 unmeasured; medium (a policy more than code) | No: same index content, different layout; rank ties are by rowid. Verify with E2 |
| 3 | Rewrite `recentSessions` to take the five newest sessions first and count afterwards | at 100,000 removes 50-80 ms of the ~100 ms left; at 10,000 about 4.7 of 9 ms | medium: count and `MAX(datetime(...))` ordering must stay identical | Only if the rewrite is wrong; tests exist |
| 4 | `FindCandidates` in `mem_save`: per-row Go function called from SQL (82 % of allocations), `ORDER BY rank` over all matches | `mem_save` is 85 % this at 10,000: up to -50 % beyond #2 | high: it is the conflict-detection contract | Yes if candidates are cut early; a cost-only version with the same candidates would not |
| 5 | Index `user_prompts(project, created_at DESC)` | 11 of 217 ms at 100,000 on the E1-style database; 0.1 ms on the flat one | low | No |
| 6 | Page cache / `mmap_size`: 34 % of `mem_context` CPU at 100,000 is `pread` | unknown (hypothesis, not tested) | low; more memory | No |
| 7 | Generation-fence `stat` on every query (23-27 % of allocated bytes) | under 2 % CPU: not worth it alone | low | No |
| - | JSON, formatting, GC | under 2 % | - | - |

### Reproduce

From WSL, on the Linux filesystem: `scripts/qbit/m11-profile.sh
setup|build|measure|rel|prof|trace|startup <upstream-repo> 11521f4
<fork-checkout> <work-dir>`; `python3 -I scripts/qbit/m11/aggregate.py
<work-dir>/out [label-a label-b]` prints the tables. Building the databases takes
10 minutes (flat) and 35 minutes (E1-style) per tree at 100,000; the measure phase
is about 11 minutes per round and tree. `QBIT_JAY_M11_DDL` adds scratch indexes
or the FTS merge to each copy, `QBIT_JAY_M11_TAG` labels a variant. Start long
phases with `nohup` and read their log: one tool call must not wait for them.

## Not measured or not passing

| Item | State | What it needs |
| --- | --- | --- |
| `make perf-check`, `make perf-baseline` | Not run through `make` | Nothing; `make` is now installed. The same benchmarks were run directly |
| Corpus of 100,000 memories | Not measured | One tree takes about 5 minutes at 10,000 (E1+E2+E3 store level, mostly loading and E1), so 100,000 is an hour or more per tree; opt in with `QBIT_JAY_EVAL_SIZES=1000,10000,100000` |
| E1 on a real database | Not measured | A copy at `QBIT_JAY_EVAL_DB`; never committed |
| MCP latency at 10,000 repeated | One run per tree | More alternating runs to decide a 5 % gate |
| Real database of the user | Not measured | A copy at `QBIT_JAY_EVAL_DB`; never committed |
| Windows and macOS | Not measured | CI |

## How to reproduce

From the repository, inside WSL:

```sh
# Build size, test suite and store benchmarks on a clean clone
bash scripts/qbit/baseline.sh "$PWD" <commit> "$HOME/qbit-jay-baseline/<name>"

# Latency, startup and memory through MCP
go run ./scripts/qbit/e3latency -bin "$HOME/qbit-jay-baseline/<name>/out/engram-release"
```

For the renamed fork, pass `-env-prefix QBIT_JAY` to `e3latency`.

```sh
# E1, E2 and E3 on upstream and fork, alternating (from WSL, not under /mnt/c)
bash scripts/qbit/eval-baseline.sh <upstream-repo> 11521f4 <fork-checkout> "$HOME/qbit-jay-baseline/eval"
```
