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

## M11: speed after the indexes and the FTS compaction (T2, T3)

2026-12-02, same machine, toolchain and databases as the profile above (WSL2
Ubuntu, ext4, 16 threads, `go1.26.11`, `GOTOOLCHAIN=local`; the databases of the
profile, built by the pre-M11 fork `ec68056`, were copied per run). Trees: the
fork with the M11 changes (`31d2025`: indexes `74dce38` and `af8515d`,
compaction `50e41b8`), the fork before M11 (`ec68056`, "pre-M11") and upstream
`11521f4`. (The startup section was re-run on `204e088`, which differs from `31d2025`
only by the failure-path fix of the compaction.) Every binary and test binary ran with a temporary HOME,
`QBIT_JAY_DATA_DIR`, `PI_CODING_AGENT_DIR` and `QBIT_JAY_NO_IMPORT=1`; nothing
touched the real `~/.engram`, `~/.qbit-jay` or `~/.pi`. One machine, one
session: the numbers show size and direction, not a guarantee elsewhere.

What was measured:

- `fork-c`: the fork **with the indexes and the FTS index compacted**, the state
  a long-running process reaches a few seconds after it starts
  (`QBIT_JAY_M11_COMPACT=1`: the copy is compacted by `CompactFTS`, closed and
  reopened cold). This is what S3 compares with Engram.
- `fork-i`: the fork with the indexes only (the state of a process in its first
  seconds, or with `QBIT_JAY_FTS_COMPACT=off`).
- `upstream`: Engram unchanged.

Three rounds, interleaved fork-c, fork-i, upstream, on a fresh copy of the
database per run; MCP rows are the in-process handler (`HandleMessage`: decode,
project resolution, handler, formatting, response JSON). The aggregate is the
median of the three rounds, the lowest and highest round in brackets. The
harness now counts a failed call from the encoded response (R3-001 of the T1
review); every run had 0 errors.

### Result against Engram, p95 (ms), flat corpus

10,000 memories (database 40.0 MiB against 38.4):

| Operation | fork-c p95 | upstream p95 | diff | fork-i p95 | diff |
| --- | --- | --- | --- | --- | --- |
| MCP `mem_save` | 101.75 (94.61-105.78) | 127.49 (106.06-136.06) | **-20.2 %** | 109.36 (105.94-143.53) | -14.2 % |
| MCP `mem_search` | 14.55 (12.84-17.26) | 42.26 (41.96-51.15) | **-65.6 %** | 39.17 (37.99-41.47) | -7.3 % |
| MCP `mem_context` | 12.93 (11.65-13.70) | 35.49 (35.45-39.34) | **-63.6 %** | 12.84 (12.07-14.62) | -63.8 % |
| store `mem_save` | 11.37 (9.17-12.88) | 9.03 (8.68-15.24) | +26.0 % (p50 +8.9 %) | 9.14 (8.98-9.60) | +1.3 % (p50 +11.2 %) |
| store `mem_search` | 13.73 (13.56-13.99) | 39.87 (39.61-50.98) | -65.6 % | 40.01 (39.34-40.98) | +0.4 % |
| store `mem_context` | 9.66 (8.86-10.44) | 22.55 (21.97-26.67) | -57.1 % | 10.12 (10.04-11.05) | -55.1 % |

p50, same order: MCP `mem_save` 59.05 / 74.43 (-20.7 %), `mem_search` 7.36 /
22.08 (-66.7 %), `mem_context` 8.46 / 24.22 (-65.1 %).

100,000 memories (database 410.8 MiB against 391.6; not gated):

| Operation | fork-c p95 | upstream p95 | diff | fork-i p95 | diff |
| --- | --- | --- | --- | --- | --- |
| MCP `mem_save` | 356.27 (323.81-358.70) | 558.01 (549.96-583.12) | -36.2 % | 569.09 (561.18-726.30) | +2.0 % |
| MCP `mem_search` | 102.51 (95.39-107.66) | 194.24 (182.84-195.16) | -47.2 % | 189.31 (186.38-257.13) | -2.5 % |
| MCP `mem_context` | 113.99 (105.33-114.44) | 331.01 (317.02-340.88) | -65.6 % | 120.07 (118.19-165.64) | -63.7 % |
| store `mem_search` | 103.62 (90.62-105.03) | 205.25 (201.16-211.65) | -49.5 % | 191.87 (183.68-194.07) | -6.5 % |
| store `mem_context` | 90.69 (85.53-95.26) | 212.64 (208.18-225.83) | -57.4 % | 97.17 (96.92-98.28) | -54.3 % |

Reading:

- `mem_context` is the indexes (fork-i and fork-c are the same); `mem_search`
  and the candidate search inside `mem_save` are the compaction (fork-i is the
  same as upstream there, within noise).
- The store-level `mem_save` is a little slower with the indexes: the insert
  maintains four more indexes (p50 +0.15 to +0.2 ms at 10,000, +5 % at 100,000);
  the p95 gaps in that row are inside the round spread (upstream alone ranges
  8.7-15.2). Through MCP the save is dominated by the candidate search, so the
  net effect is the gain above.
- `mem_save` at 10,000 has the thinnest margin and a noisy upstream (its
  round p95 ranged 106-136 ms, 111.7 in the profile). Five more interleaved
  rounds with 500 saves each (fork-c against upstream, 10,000 only): fork-c p95
  100.91 (91.1-116.6) against 120.11 (111.7-124.1), **-16.0 %**, p50 -16.5 %;
  fork-c was lower in four of the five paired rounds. Pooling all eight rounds:
  101.3 against 120.3, -15.8 %. The p50 is lower in every round (58-66 against
  72-77 ms).
- E1-style database (many sessions and prompts), MCP `mem_context` p95 at
  100,000 was 440 ms in the profile; with the three observation indexes 162.6 ms
  (rounds 162.6, 163.2, 162.1) and with the prompts index too 145.8 ms (140.8,
  145.8, 172.2: one slow round), medians of three interleaved rounds of 300
  calls, -10 %; at 10,000, 17.0 to 15.6 ms (-8 %). Store level -17 % and -15 %.

### S3 verdict

| Target (p95, 10,000, MCP handler, median of 3 interleaved rounds) | Result | Met |
| --- | --- | --- |
| `mem_context` at least 40 % below Engram | -63.6 % | yes |
| `mem_search` at least 50 % below Engram | -65.6 % (with the compaction done; -7.3 % before it) | yes |
| `mem_save` at least 15 % below Engram | -20.2 % (3 rounds); -16.0 % (5 more rounds, 500 saves); -15.8 % pooled | yes, by about one point against a noisy upstream |
| E1 and E2 unchanged | byte-identical (below) | yes |
| Startup and binary size not worse than before M11, within +10 % of Engram | binary +24,576 B (+0.10 %) over pre-M11 and +3.7 % over Engram; MCP start p50 +5.7 % (10,000) and +1.7 % (100,000) over pre-M11, +9.7 % and +2.9 % over Engram (8 rounds, below) | partly: inside +10 % of Engram (10,000 by 0.3 point), but "not worse than before M11" is not shown (+2 to +6 %, 0.5-1.4 ms, near the noise) |

The `mem_search` and `mem_save` gains exist only after the compaction has run
(below); `QBIT_JAY_FTS_COMPACT=off` keeps them at the fork-i column.

**A workload where the compaction does not help.** The stdio `e3latency`
(10,000 memories saved one by one through MCP, content drawn from a small
vocabulary, so every query word matches thousands of memories; one run per
tree, fork then upstream, the fork with the automatic compaction on):

| Measure | Fork | Upstream | Diff |
| --- | --- | --- | --- |
| `mem_save` p50 / p95 (ms) | 117.1 / 199.9 | 116.9 / 202.4 | +0.2 % / -1.2 % |
| `mem_search` p50 / p95 (ms) | 97.5 / 137.2 | 97.0 / 139.1 | +0.5 % / -1.4 % |
| `mem_context` p50 / p95 (ms) | 64.0 / 71.6 | 213.1 / 261.6 | -70.0 % / -72.6 % |
| MCP startup p50 / p95 (ms, 10 starts) | 32.3 / 38.3 | 37.8 / 43.8 | single sample |
| Peak RSS after `initialize` / after the workload | 22.5 / 44.8 MB | 19.9 / 37.2 MB | +13 % / +20 % |
| Data directory | 118,816,801 B | 114,118,689 B | +4.1 % |

The signs agree with the handler-level numbers (lower or equal in all three),
but the search and save gains do not appear here: with thousands of matches per
query the cost is ranking the matches, not merging segments, and the compaction
does not change that. The database was compacted during the run (a separate
1,600-save run through the same binary ended with 9 segments and `usermerge`
2). The gain of `mem_search` and `mem_save` therefore depends on how many
memories a query matches: the E3 corpus (a few dozen matches per query) is the
favourable case and this vocabulary the unfavourable one. Real databases were
not measured. The RSS after the workload is higher (+7.6 MB): not isolated
(second connection, FTS pages, or the larger heap of a longer run); it is a cost
to know about.

### Indexes: migration cost and plans

`CREATE INDEX IF NOT EXISTS` in `migrate()`, no `user_version` change, no data
rewritten. First open of an existing database (`TestM11Migrate`, a copy of the
profile databases, two runs each; a background evaluation was running during
these runs, so the 100,000 times are an upper bound; 2.1 s was seen once):

| Database | First open (includes the normal open of 16-20 ms, 90-120 ms at 100,000) | Added size |
| --- | --- | --- |
| flat 10,000 | 102 and 165 ms | +1.42 MiB (+3.7 %) |
| flat 100,000 | 5.0 and 5.7 s | +18.52 MiB (+4.7 %) |
| E1-style 10,000 | 103 and 137 ms | +0.45 MiB (+1.4 %) |
| E1-style 100,000 | 4.9 and 5.1 s | +19.59 MiB (+6.3 %) |

At 100,000: `idx_obs_ctx_cand` 10.40 MiB, `idx_obs_ctx_recent` 4.23,
`idx_obs_ctx_stats` 4.91, `idx_prompts_ctx_recent` 1.19 (E1-style; a flat
corpus has almost no prompts). The first start of an upgraded 100,000-memory
database therefore takes about 5 s longer, once, while holding the migration
lock. Later opens: traced at 100,000, `store.New` took 91 ms with the indexes
and 100 ms without (p50 of 15 opens); the one statement that dominates both,
upstream's `SELECT EXISTS(... scope IS NULL OR ...)` full scan, took 85 and
94 ms, and the new indexes add no per-open statement of note.

`EXPLAIN QUERY PLAN` of the statements the store really runs (asserted by
`TestContextPathStatementsUseTheIndexes`): the recent window and the pinned
lookup `SEARCH o USING INDEX idx_obs_ctx_recent (<expr>=? AND pinned=?)` with
no `USE TEMP B-TREE FOR ORDER BY`; the context footer's project list
`idx_obs_ctx_stats`; the M3 candidate window `idx_obs_ctx_cand`; the recent
prompts `idx_prompts_ctx_recent`. The catalog check of database copies treats
these indexes as optional but exact.

### FTS5 compaction: cost, persistence, interference

`CompactFTS` as `auto` runs it: 64-page `merge` steps with a pause as long as
each step, own connection, 100 ms busy timeout. `TestM11CompactPersist` (MCP
search p95 on the same 300 queries, one run per size):

| Database | Segments | Duration | Database size | MCP `mem_search` p95 |
| --- | --- | --- | --- | --- |
| 10,000, fresh | 26 | - | 39.76 MiB | 39.7 ms |
| 10,000, compacted | 3 | 3.6 s (100 steps) | 40.02 MiB (+0.7 %) | 15.3 ms (-61 %) |
| + 500 saves | 10 | - | 40.02 MiB | 19.5 ms |
| + 1,000 saves | 10 | - | 40.02 MiB | 20.3 ms (-49 % from fresh) |
| second compaction | 10 to 3 | 0.49 s (15 steps) | 40.02 MiB | 17.3 ms |
| 100,000, fresh | 24 | - | 410.20 MiB | 174.1 ms |
| 100,000, compacted | 4 | 32.2 s (715 steps) | 410.82 MiB (+0.15 %) | 98.0 ms (-44 %) |
| + 500 saves | 9 | - | 410.82 MiB | 108.3 ms |
| + 1,000 saves | 15 | - | 410.82 MiB | 108.1 ms (-38 % from fresh) |
| second compaction | 15 to 2 | 0.95 s (27 steps) | 410.82 MiB | 98.2 ms |

The gain persists with continued writes (1,000 saves give back about 5 ms at
10,000 and 10 ms at 100,000) and a new run after every 500 saves costs half a
second to one second. For comparison, `optimize` (one transaction, scratch copy,
Python SQLite 3.46) took 0.63 s at 10,000 and 9.07 s at 100,000, longer than
the 5 s busy timeout, which is why the compaction is stepped; the stepped merge
leaves 3-4 segments instead of 1.

Interference (`TestM11CompactInterfere`, one MCP client doing saves and
searches back to back, p95 ms and the worst call; "during" is the whole
compaction, 39 and 61 rounds):

| Database | Phase | `mem_save` p95 (max) | `mem_search` p95 (max) |
| --- | --- | --- | --- |
| 10,000 | before | 101.1 (244.6) | 30.6 (43.9) |
| 10,000 | during (3.5 s) | 108.5 (126.1) | 20.8 (27.0) |
| 10,000 | after | 107.6 (205.1) | 21.6 (29.5) |
| 100,000 | before | 461.3 (666.6) | 166.5 (261.6) |
| 100,000 | during (28.5 s) | 563.8 (645.5) | 155.5 (315.3) |
| 100,000 | after | 372.7 (519.4) | 89.4 (195.6) |

A save during the compaction waits for a merge step (p50 +17 % at 10,000 and
+16 % at 100,000; no errors, the worst save 645 ms); searches are not blocked
(WAL readers). The automatic mode starts after every 500 saves, so at 100,000
the first run is a 30 s window of about +17 % on saves, then about 1 s each
time. Tests (store package, `-race` clean on Linux): no overlapping runs, saves
and searches during a run, a held write lock ends the run as contention,
`Close` during a run returns and leaves a sound index, no run after `Close`.

### Results unchanged

`TestM11OutputDigest` hashes, for a fixed workload on a copy of the database
(500 `mem_search` cases, the context of every project, the full MCP responses of
both tools), the search ids, the search ids and ranks at full precision, the
contexts, and the MCP `mem_search` and `mem_context` responses:

| Build | Digests at 10,000 and 100,000 (first 8 hex digits) |
| --- | --- |
| fork before M11 (`ec68056`) | `5fa467dc 8e22afc9 8e2bc1b1 63a00f61 bf128eb6` and `52fdb357 d54733e4 70d1583f 1fa1dec9 eebb519e` |
| fork with the indexes | identical in all ten |
| fork with the indexes and the compaction | identical in all ten |
| upstream | search ids and ranks identical; the context and MCP digests differ, as they do for the pre-M11 fork, so the cause is not M11 (not investigated) |

E1 and E2 (`TestEval`, 1,000 and 10,000; `scripts/qbit/m11/diffe12.py`): the
reports of the pre-M11 fork and of the fork with the M11 changes are
**IDENTICAL** (E1: 2 results, 6 rows; E2: 4 results; only timings differ). The
E1 and E2 runs use the store without the compaction (library default off); the
digests above cover the compacted state.

### Startup and size

Release binaries (`-trimpath -ldflags '-s -w'`, `CGO_ENABLED=0`), 8 interleaved
rounds of 30 cold starts each against a fresh copy of the database (the first
start of the fork's copy creates the indexes; median of the round values, range
in brackets):

| Tree | Size | MCP start p50 | MCP start p95 | CLI `version` p50 | RSS after `initialize` |
| --- | --- | --- | --- | --- | --- |
| fork (M11) | 10,000 | 26.02 (24.35-28.09) | 30.85 | 4.91 (4.49-5.51) | 22,168 kB |
| fork before M11 | 10,000 | 24.61 (23.46-25.73) | 28.24 | 4.69 (4.56-6.34) | 22,212 kB |
| upstream | 10,000 | 23.72 (22.33-25.50) | 27.53 | 4.48 (4.03-5.05) | 19,862 kB |
| fork (M11) | 100,000 | 99.56 (94.10-108.95) | 121.77 | 4.67 (4.24-5.97) | 22,274 kB |
| fork before M11 | 100,000 | 97.89 (95.56-105.72) | 110.46 | 5.03 (4.50-5.44) | 22,334 kB |
| upstream | 100,000 | 96.79 (90.58-98.58) | 106.49 | 4.65 (4.09-5.26) | 19,842 kB |

| Binary | Bytes | Against pre-M11 | Against Engram |
| --- | --- | --- | --- |
| fork (M11) | 23,806,114 | +24,576 (+0.10 %) | +843,776 (+3.7 %) |
| fork before M11 | 23,781,538 | - | +819,200 (+3.6 %) |
| upstream | 22,962,338 | - | - |

The fork's MCP start is 1.4 ms (+5.7 %) over the pre-M11 fork at 10,000 and
1.7 ms (+1.7 %) at 100,000; the first measurement of this session (3 rounds)
gave +4.9 % and +4.2 %, and a finer check at 10,000 on a copy that already has
the indexes (6 rounds, fork with the compaction on / off / pre-M11: 24.57 /
25.07 / 24.1 ms) gave +2 % and +4 %. So the cost is real but small, of the
order of a millisecond, and not caused by the compaction timer (off is not
faster). `store.New` itself traced no slower (previous section). The CLI
`version` does not open the store; its spread is noise. RSS after `initialize`
is unchanged from before M11 (22.2 MB) and still +12 % over Engram.

### S4: the opt-in relevance ranker with the new indexes

The M3 spec's S8 asks for three things: at least +10 points of E1 hit rate over
recency, injected bytes not above recency's, and `mem_context` p95 at most
Engram's +5 %. Re-measured with the indexes (`TestEvalM3` for hit rate, bytes
and the latency of its own harness; `TestM11Relevance` for the latency against
Engram, as in the profile).

**Hit rate and bytes: unchanged, as expected (the indexes return the same rows).**
Realistic world, 16,384-byte budget, same corpus and signals as M3 L12:

| Memories | Sessions | Git signals | Git signals + query | `query` only | Bytes above recency |
| --- | --- | --- | --- | --- | --- |
| 1,000 | 83 | +18.1 points | +14.5 | +1.2 | 0 |
| 10,000 | 842 | **+6.8** | **+4.6** | -4.3 | 0 |

Ideal world at 10,000: +19.6 and +16.0. The numbers equal L12's to the decimal.
The 10,000 hit-rate gate (+10) **still fails** in the realistic world; it holds
at 1,000.

**Latency against Engram: now met.** Store level, 16,384 bytes, signals injected
(no `git` run), p95 ms, median of 3 runs x 3 rounds x 100 calls; upstream
recency is the `store mem_context` p95 of the matrix above (22.55 at 10,000,
212.64 at 100,000):

| Strategy | 10,000 | against Engram | 100,000 | against Engram |
| --- | --- | --- | --- | --- |
| fork, recency | 10.50 | -53.4 % | 98.75 | -53.6 % |
| relevance, signals removed | 11.15 | -50.6 % | 101.77 | -52.1 % |
| relevance, git signals | 14.60 | -35.3 % | 103.44 | -51.4 % |
| relevance, git signals + query | 16.50 | **-26.8 %** | 103.92 | **-51.1 %** |

The `TestEvalM3` harness (its own run, same store level) gives at 10,000: recency
11.61, signals removed 13.07, git signals 16.01, git signals + query 18.70, i.e.
-17 % against Engram's 22.55 for the heaviest strategy. Against the fork's own
recency the ratios are worse than in L12 (+12.5 %, +37.9 %, +61 % at 10,000; L12:
+4.1 %, +24.4 %, +42.6 %) because the recency path itself became twice as fast
while the candidate lookup (6 ms) did not; against Engram they are all negative.
One caveat the injected signals hide: the real `git status` collection costs
6.0 ms p50 and 7.5 ms p95 on a 300-file repository on this machine (cached for
5 s, 0.001 ms) and about 100 ms on the Windows development machine (M3 L7). Added
to the 16.50 ms above it puts the heaviest strategy at about 24 ms on a cold
cache at 10,000, +6 % over Engram's 22.55, so the "+5 %" bound holds with
signals injected and is borderline when git collection is on the request.
MCP-level `mem_context` with the ranker on, and git on a large repository, were
not measured.

**S4 verdict: the relevance ranker is not ready to be the default.** The latency
obstacle recorded in M3 L12 is gone (the covering index and the context indexes
removed it), but the hit-rate gate at 10,000 memories is not met (+6.8 and +4.6
points against +10), and nothing in M11 changes what the ranker selects: M3 L12
ties the shortfall to recall (the bounded 500-row candidate window) and to the
evidence rules, not to speed. By M3's own rule (an improvement that does not beat Engram stays
opt-in) it stays opt-in; the default was not changed. Open questions for the
parent: a wider candidate window now that rows are cheaper (hit rate at other
window sizes was never measured), and whether to accept the 1,000-memory result
plus the latency as sufficient.

### Not verified here

- Real databases: every number is on the synthetic corpus; the compaction gain
  depends on matches per query (see the stdio run), and the first-open
  migration was measured on the profile databases only.
- Windows and macOS: not run for the measurements; the FTS5 step cost and
  `busy_timeout` behaviour are Linux numbers. The store tests of the compaction
  ran on Windows and the race detector on Linux.
- The write cost of the four indexes on a database written for years (the
  store-level save above is on a fresh corpus).
- RSS after a long workload (+7.6 MB against upstream in the stdio run) was not
  attributed to a cause.
- One stdio round per tree; no stdio run at 100,000 memories.
- The pre-M11 fork was not run through the latency matrix (it equals upstream
  within noise in the profile above); the comparisons with it are the digests,
  E1/E2, startup and binary size.

### Reproduce

From WSL on the Linux filesystem, work directory outside the repository:
`scripts/qbit/m11-profile.sh setup|setuppre|digest|e12|measure|rel|startup|stdio`
(`QBIT_JAY_M11_COMPACT=1` for the compacted state, `QBIT_JAY_M11_TAG` to label
a variant, `QBIT_JAY_M11_ROUND_OFFSET` to interleave variants), then
`python3 -I scripts/qbit/m11/aggregate.py <work>/out fork-c upstream`;
`TestM11Migrate`, `TestM11CompactPersist`, `TestM11CompactInterfere` and
`TestM11Open` through the eval test binary with `QBIT_JAY_M11_DB` set. Start
long phases with `nohup` and poll them from short calls.

## M11: FindCandidates cost (T5)

2026-12-02, WSL2 Ubuntu (ext4, 16 threads, `go1.26.11`, `GOTOOLCHAIN=local`), the
10,000-memory flat database of the profile above (built by the pre-M11 fork),
product code at `0054a72`. Every run used a temporary HOME, `QBIT_JAY_DATA_DIR`,
`PI_CODING_AGENT_DIR` and `QBIT_JAY_NO_IMPORT=1`.

**Outcome: the candidates are pinned; no optimization was applied.** Every
change that keeps the results byte-identical is worth at most 1 to 4 % of the
call, which is below the 5-14 % spread between rounds, so none was made.

### Pinned contract

`TestFindCandidatesGolden` (`internal/store/find_candidates_golden_test.go`,
recorded text in `internal/store/testdata/find_candidates_golden.txt`, 1,429 lines)
builds three deterministic corpora (40, 300 and 1,500 adds; 34, 245
and 1,095 rows live after the deletions) over four projects, two scopes, topic keys, near-duplicates
(case, accents, reordered words, an extra word), English and Spanish titles,
bodies that name unrelated subjects (incidental FTS matches), about 8 % soft-deleted
rows, and judged and pending relations. For about 40 sources per corpus it records
eleven option sets (broad, limit 50, save relevance with limit 3 and 10, BM25 floor
and max rank, query override in both languages, project and scope overrides, an
unknown project): candidate id, score to 12 digits, type, topic key and title in
order, and the rows read. It then runs 24 saves per corpus the way the MCP handler
does (insert mode, relevance on) twice each, and records every relation row
(source id, target id, status, relation). 601 of the 1,429 lines are "no
candidate"; none is an error. It passes on the unchanged code on Windows (44 s) and
Linux (9 s) from the same golden text. Regenerate it only on purpose:
`QBIT_JAY_UPDATE_GOLDEN=1 go test ./internal/store -run TestFindCandidatesGolden`.

### Where the time goes

`BenchmarkFindCandidates` (`find_candidates_bench_test.go`, store level, the golden
generator at 1,000 and 10,000 rows; `-benchtime=1000x`): save mode 2.28 ms and
11.30 ms, broad mode 2.28 ms and 11.85 ms per call, 479 and 2,298 allocations
against 248 and 247 for broad. `BenchmarkSaveCandidateRelevant`: 340-660 ns and one
44 B allocation per row.

`TestM11FindCandidatesStages` (`internal/qbit/eval/m11fc_test.go`, 280 saves of the
E3 generator on the 10,000 database, store level, fork only), three rounds, medians
of the per-round p50 / p95 in ms:

| Variant | Not compacted p50 / p95 | Compacted p50 / p95 |
| --- | --- | --- |
| MCP save path: lookup + inserts (insert mode, relevance on) | 48.2 / 73.2 | 37.0 / 55.7 |
| of it, lookup | 47.5 / 72.7 | 36.4 / 55.0 |
| of it, 3 pending-relation inserts (autocommit) | 0.6 / 1.1 | 0.6 / 0.9 |
| lookup only, `SkipInsert`, relevance function | 46.1 / 68.2 | 33.1 / 48.2 |
| lookup only, `SkipInsert`, **no function at all** (results differ) | 46.8 / 67.3 | 34.7 / 47.6 |

- Removing the per-row SQL function entirely does not make the lookup faster
  (46.8 against 46.1 ms p50 not compacted, 34.7 against 33.1 compacted: no faster, within the
  round spread). Any change to the function is bounded by that.
- The CPU profile of the `mem_save` phase (fork, 10,000, MCP handler): `FindCandidates`
  is 83 % of its samples (12.3 s). Inside those 12.3 s: FTS5 `bm25` 4.7 s (38 %, the
  corpus-wide statistics, computed once per statement), FTS5 match iteration 4.6 s
  (38 %; it overlaps with the phrase queries `bm25` runs), row fetch by rowid 1.6 s
  (13 %), the generation-fence `stat` 0.5 s (4 %), the relevance function with its
  argument conversion (`funcTrampoline`) 0.35 s (2.8 %), `saveCandidateRelevant`
  itself 0.13 s (1.1 %). The L2 finding that the function is 82 % of the allocated
  bytes holds, but GC is about 1 % of the CPU, so those bytes are not time.
- The inserts are 0.6 ms of 37-47 ms (1.3-1.6 %); one transaction for the three
  would also change the documented partial-persistence behavior.

### Why nothing was optimized

The cost is FTS5 itself: matching an OR query of all the title words (stop words
included) over every project's rows, and `bm25` computing corpus-wide statistics
once per statement. Both are the definition of the score, which is part of the
contract (`Candidate.Score` and the order). What would make it cheaper changes the
results: dropping stop words from the query, restricting the match to the
project (an FTS column adds a phrase to the score), cutting candidates early, or
capping the matches. Those need a decision on the contract, not a cost-only fix.
Cost-only options left, with their bound: the function (at most about 3 % of the
call, 82 % of its allocations), the generation-fence `stat` (about 4 % of the call,
shared by every operation, L2 opportunity 7), page-cache sizing (not tried).

### Not re-measured

`mem_save` p95 against Engram at 10,000 and 100,000 was not repeated: no product
code changed, so the numbers of "M11: speed after the indexes and the FTS
compaction" stand (-20.2 % at 10,000, pooled -15.8 % over eight rounds, target 15 %).

### Reproduce

```sh
go test ./internal/store -run TestFindCandidatesGolden -count=1
go test ./internal/store -run '^$' -bench 'BenchmarkFindCandidates$|BenchmarkSaveCandidateRelevant$' -benchmem
# from WSL, on the Linux filesystem, with the databases of the profile built:
scripts/qbit/m11-profile.sh setup <upstream-repo> 11521f4 <fork-checkout> <work-dir>
cd <work-dir>/fork/internal/qbit/eval && QBIT_JAY_M11_DB=<work-dir>/db/fork QBIT_JAY_EVAL_SIZES=10000 \
  [QBIT_JAY_M11_COMPACT=1] ../../../../bin/fork.eval.test -test.run TestM11FindCandidatesStages -test.v
```

## M4.1: query expansion, options measured (T1)

Measurement only: nothing in the product changed. The experiment code is in
`internal/qbit/eval/m41_*.go` (build tag `eval`); the E2 fixture and its
fingerprint are untouched (`TestM41FixtureStable` pins them). Same 450 queries,
same corpus (seed `20261128`), same store ranking. Date 2026-12-02.

### What was compared

- **Control.** `SearchPreviewsContext` as it is. Run on the fork and on
  upstream `11521f4` (the eval files adapted as in T0.8): identical in every
  group, at 1,000 and at 10,000 (recall@5 and MRR per direction equal to four
  decimals). "Current fork" below is also "upstream".
- **(a) Protocol only.** The agent step is a fixture,
  `testdata/m41_agent_expansions.json` (fingerprinted; see
  `testdata/README.md`): for each of the 231 Spanish queries, English
  equivalents of the key terms and a few synonyms, written once by an LLM
  (Claude, the agent of this task) acting as an agent that had just read the
  description, from the query text alone (no memory text, no corpus generator
  or lexicon, no search result), never regenerated. English queries are sent as
  they are. Variants:
  - **a1** description `expand`: query = Spanish text + English terms +
    synonyms, `match_mode "any"` as the text asks.
  - **a2** same text, the agent ignores the match-mode hint (default `all`).
  - **a1k** description `expand_keywords` (adds "search with keywords, not
    sentences"): as a1 with the Spanish function words left out.
  - **a2k** a1k and the hint ignored.
  - **a3** description `translate`: the agent writes the query in English only.
- **(b) Local server expansion** (`m41_expand.go`, `m41_vocab.go`): drop Spanish
  and English function words, trim punctuation, shorten words to a stem
  (Spanish and English suffix rules, never under 4 letters), and OR each word
  with the English words of a 218-entry Spanish to English software vocabulary
  (embedded text; some entries are multi-word idioms such as
  `mensajes fallidos = dead letter`, 166 matches in the E2 queries). Accent
  folding is already done by the index (`trigram remove_diacritics 1`), so the
  code only folds for table lookup. FTS5 has no per-term weights in `MATCH`, so
  "originals weigh more" is done by policy:
  - **append**: the store's own result first, untouched; expansion-only hits
    fill the remaining slots up to 10.
  - **sparse append**: append, but only when the original returned fewer than
    five results (anything appended after five could not reach the top 5, so
    recall@5 is the same and the second query is saved).
  - **blend**: the expanded query alone, one bm25 ranking.
  - **tiered**: append, then a third tier that fills with the expanded query as
    an OR.
- **(c) Both.** a1/a1k through the server expansion (c1/c4 blend, c5 append) and
  a3 through stopwords and stems only (c3).

The SQL of the experiment is a copy of the store's ranking with the `MATCH`
expression as a parameter; `TestM41RawEquivalence` shows it returns the same
ids in the same order as the store for 900 query/mode pairs.

### E2, 10,000 memories, `match_mode` default (`all`)

Cells are recall@5 / MRR. Direction is query language to memory language:
69 queries es→en, 162 es→es, 138 en→en, 81 en→es.

| Variant | es→en | es→es | en→en | en→es | Zero results |
| --- | --- | --- | --- | --- | --- |
| Current fork = upstream | 0.0 % / 0.000 | 73.5 % / 0.672 | 69.6 % / 0.640 | 8.6 % / 0.058 | 44.0 % |
| (a1) description `expand`, any | 0.0 % / 0.000 | 43.8 % / 0.372 | 69.6 % / 0.640 | 8.6 % / 0.058 | 23.3 % |
| (a2) same, hint ignored | 0.0 % / 0.000 | 8.0 % / 0.063 | 69.6 % / 0.640 | 8.6 % / 0.058 | 71.1 % |
| (a1k) `expand_keywords`, any | 71.0 % / 0.496 | 90.1 % / 0.774 | 69.6 % / 0.640 | 8.6 % / 0.058 | 23.3 % |
| (a2k) a1k, hint ignored | 0.0 % / 0.000 | 9.3 % / 0.074 | 69.6 % / 0.640 | 8.6 % / 0.058 | 70.4 % |
| (a3) `translate`, English only | 63.8 % / 0.592 | 13.6 % / 0.105 | 69.6 % / 0.640 | 8.6 % / 0.058 | 52.9 % |
| (b) stopwords only, append | 0.0 % / 0.000 | 93.2 % / 0.863 | 84.1 % / 0.781 | 13.6 % / 0.083 | 29.1 % |
| (b) full, append (= sparse) | 79.7 % / 0.582 | 96.3 % / 0.897 | 84.1 % / 0.781 | 18.5 % / 0.133 | 19.8 % |
| (b) full, blend | 79.7 % / 0.647 | 95.7 % / 0.876 | 84.1 % / 0.789 | 18.5 % / 0.133 | 19.8 % |
| (b) full without idioms, append | 58.0 % / 0.410 | 96.3 % / 0.897 | 84.1 % / 0.781 | 18.5 % / 0.133 | 21.6 % |
| (b) full without idioms, blend | 58.0 % / 0.473 | 96.3 % / 0.883 | 84.1 % / 0.789 | 18.5 % / 0.133 | 21.6 % |
| (b) full, tiered | 94.2 % / 0.665 | 98.8 % / 0.912 | 99.3 % / 0.905 | 45.7 % / 0.347 | 0.2 % |
| (c4 = c1) a1k + (b) full, blend | 71.0 % / 0.521 | 87.7 % / 0.737 | 84.1 % / 0.789 | 18.5 % / 0.133 | 17.3 % |
| (c5) a1k + (b) full, append | 71.0 % / 0.496 | 90.1 % / 0.774 | 84.1 % / 0.781 | 18.5 % / 0.133 | 17.3 % |
| (c3) a3 + stopwords and stems, blend | 68.1 % / 0.635 | 20.4 % / 0.173 | 84.1 % / 0.789 | 18.5 % / 0.133 | 43.1 % |

At 1,000 memories the shape is the same: current fork es→en 0.0 %, es→es
73.5 % / 0.728, en→en 69.6 % / 0.685; (b) full append 79.7 % / 0.744, 96.3 % /
0.957, 84.1 % / 0.826; (b) full blend 79.7 % / 0.761, 96.3 % / 0.960, 84.1 % /
0.830; without idioms 58.0 % es→en; tiered 98.6 % / 0.900 es→en; a1k 97.1 % /
0.816 es→en and 98.1 % / 0.941 es→es; a3 63.8 % / 0.630 es→en and 13.6 % es→es.
Default `any` mode at 10,000: the current fork gives es→es 49.4 % / 0.448 and
en→en 60.1 % / 0.536; (b) full blend gives 88.3 % / 0.749 and 99.3 % / 0.908,
es→en 69.6 %; append and tiered change nothing there because the original
query already fills ten slots.

### Same-language check, query by query

Counting, among the 300 same-language queries, how many the control found in
the top 5 that a variant no longer does ("lost") and the reverse ("gained"),
at 10,000, default mode:

| Variant | Lost | Gained | Sub-groups worse than the control |
| --- | --- | --- | --- |
| (b) append, sparse | 0 | 57 | none (the original results are a prefix of the output) |
| (b) tiered | 0 | 82 | none |
| (b) blend | 1 | 57 | es `kw`: recall@5 100 % to 98.8 %, MRR 0.901 to 0.865 |
| (a1) | 48 | 0 | es→es 73.5 % to 43.8 % |
| (a1k) | not counted | not counted | es `kw`: recall@5 100 % to 87.7 %, MRR 0.901 to 0.745 (es `same` 46.9 % to 92.6 %) |
| (a3) | 102 | 5 | es→es 73.5 % to 13.6 % |
| (c4) blend | 18 | 61 | es→es 73.5 % to 87.7 % in aggregate, es `kw` as in a1k |

### Findings behind the numbers

- **Short words send the query to a different search.** `mem_search` runs a
  `LIKE` scan ordered by recency, not FTS5 with bm25, when any word of the
  query is shorter than three letters (`de`, `la`, `el`, `en`, `un`, `y`, and
  English `we`, `in`, `of`). 536 of the 900 E2 query/mode pairs (59.6 %) take
  that path: every natural Spanish sentence does. That is why a1 (the agent
  keeps the Spanish sentence and adds English terms) scores 0.0 % es→en: its
  query still carries `de la en el`.
- **Function words also have to match.** With the default AND, `what did we
  find about ...` requires `what` and `did` in the memory. Dropping function
  words alone, with no translation, lifts same-language search at 10,000:
  es→es 73.5 % to 93.2 % (MRR 0.672 to 0.863) and en→en 69.6 % to 84.1 % (MRR
  0.640 to 0.781), 52 queries gained, none lost. It is the largest
  same-language gain and has nothing to do with language.
- **The trigram index already does most of what a stemmer would**, in one
  direction: a query word matches any text that contains it, so a longer query
  word misses a shorter memory word (`mensajes` against `mensaje`). The stemmer
  shortens the query word; on top of stopwords it adds 0.6 points on es→es and
  4.9 on en→es at 1,000, nothing on en→en.
- **Protocol-only works only when the agent follows three instructions at
  once** (keywords instead of a sentence, English terms added, `match_mode
  "any"`): a1k 71.0 %, a1 0.0 %, a2 and a2k 0.0 %, a3 63.8 % but at the price
  of Spanish memories (es→es 13.6 %). The result swings from 0 % to 71 % with
  the agent's compliance, which this experiment can only simulate.
- **Adding the agent to the server does not add recall at 10,000** (c4 71.0 %
  against 79.7 % for (b) alone): the agent's English terms and synonyms make a
  long OR that ranks noise ahead of the target. At 1,000 it does add (98.6 %
  against 79.7 %).

### S5: description tokens

`tools/list` is 30,362 bytes for 23 tools; the `mem_search` definition is 1,743
bytes. No Claude tokenizer is available offline: tokens below are characters
divided by four, an estimate.

| Description text | Chars | ≈ tokens | Description growth | `mem_search` tool growth | `tools/list` growth |
| --- | --- | --- | --- | --- | --- |
| Current | 171 | 43 | 0 % | 0 % | 0 % |
| `expand`, appended sentence | 346 | 87 | +102.3 % | +10.0 % (10.04 %) | +0.58 % |
| `expand`, tightened rewrite | 180 | 45 | +5.3 % | +0.5 % | +0.03 % |
| `expand_keywords`, appended | 383 | 96 | +124.0 % | +12.2 % | +0.70 % |
| `expand_keywords`, tightened rewrite | 185 | 46 | +8.2 % | +0.8 % | +0.05 % |
| `translate`, appended | 250 | 63 | +46.2 % | +4.5 % | +0.26 % |
| `translate`, tightened rewrite | 145 | 36 | -15.2 % | -1.5 % | -0.09 % |

Read literally ("the description"), any appended sentence is far over 10 %,
because the description is only about 43 tokens; only a rewrite that shortens
the existing sentence stays under it, and then the agent behaviour measured
above is an assumption about a shorter text. Read as the cost of the tool
definition or of `tools/list`, every variant is at or under 10 % (the appended
`expand` sentence by 0.04 points over). The exact texts are `DescCurrent`,
`DescExpand*` and `DescTranslate*` in `m41_agent.go`.

### S4: latency of `mem_search`, 10,000 memories, store level

WSL2 Ubuntu on ext4, Go 1.26.11, FTS compacted as in M11 (26 to 3 segments),
fork variants interleaved over 3 rounds after a warm-up, upstream run in the
same session right after (Engram `11521f4`, its store call, no compaction).
p95 in ms, the last of three sessions; the other two differ by 0.1 to 1 ms for
every row (append on the M11 workload: 16.58, 17.13, 17.04; Engram 35.46,
34.51, 35.08). "vs Engram" is the M11 gate: at least 50 % below.

| Variant | M11 workload p95 (300 queries) | vs Engram | E2 workload p95 (450 queries) | vs Engram |
| --- | --- | --- | --- | --- |
| Engram `11521f4` | 35.08 | | 43.36 | |
| Current fork | 12.43 | -64.6 % | 13.31 | -69.3 % |
| (b) full, blend | 12.80 | -63.5 % | 18.97 | -56.2 % |
| (b) full, append | 17.04 | -51.4 % | 29.07 | -32.9 % |
| (b) full, sparse append | 15.54 | -55.7 % | 28.35 | -34.6 % |
| (b) full, tiered | 17.18 | -51.0 % | 29.38 | -32.2 % |
| (c4) a1k + blend | 12.53 | -64.3 % | 30.71 | -29.2 % |
| (c5) a1k + append | 17.05 | -51.4 % | 42.72 | -1.5 % |
| (a1k) store call only | 12.54 | -64.3 % | 42.11 | -2.9 % |

The M11 workload is English one-to-three-word queries (a quarter in `any`
mode), the one the gate was measured on. The E2 workload is not a gate: it is
the realistic mix, 44 % of it Spanish or sentence queries that today return
nothing quickly. Append pays for the second query; sparse append saves it when
the first one already fills five slots. a1k alone costs 3.2 times the fork on
the E2 workload because the agent's long OR queries are slow in the store
itself: protocol-only is not free in latency either. On Windows (where the
experiment was developed) the ratios are similar with larger absolute numbers
(fork 35.4 ms p95 on the M11 workload). Through MCP and at 100,000 memories:
not measured.

### Verdict per option

| Option | S2 (es→en at least 50 %) | S3 (same language not worse) | S4 (gate) | S5 (description) |
| --- | --- | --- | --- | --- |
| (a) a1, a2, a2k | No: 0.0 % | No: es→es 73.5 % to 43.8 / 8.0 / 9.3 % | Same as the fork on the M11 workload | Over 10 % unless rewritten shorter |
| (a) a1k | Yes: 71.0 % (97.1 % at 1,000), only if the agent follows three hints | Aggregate yes (90.1 %); es `kw` MRR 0.901 to 0.745 | M11 yes; E2 workload -2.9 % | +8.2 % rewritten, +124 % appended |
| (a) a3 | Yes: 63.8 % | No: es→es 13.6 % | M11 yes | -15.2 % rewritten |
| (b) append, sparse | Yes: 79.7 % (58.0 % without idioms) | Yes, by construction and measured (0 lost; every same-language sub-group equal or better) | M11: -51.4 % / -55.7 % | 0 % (no change) |
| (b) blend | Yes: 79.7 %, better MRR (0.647) | Aggregate yes; es `kw` MRR -0.036, 1 query lost | M11 -63.5 %, E2 -56.2 % | 0 % |
| (b) tiered | Yes: 94.2 % | Yes (0 lost) | M11 -51.0 % | 0 %; but zero results fall from 44.0 % to 0.2 % |
| (c) | Yes: 71.0 % at 10,000, less than (b) alone | As a1k | E2 workload -1.5 % to -29 % | As (a) |

### Recommendation

**(b), server side, with the sparse-append policy; no change to the `mem_search`
description for now.** It is the only option that meets S2 to S5 without
depending on the agent:

- S2: es→en recall@5 goes from 0 % to 79.7 % (58.0 % with single-word entries
  only).
- S3: the original results stay a prefix of the output, so same-language
  recall@5 and MRR cannot drop (measured: 0 lost, 57 gained). Dropping function
  words alone adds 19.7 points es→es and 14.5 points en→en at 10,000.
- S4: -55.7 % against Engram on the M11 workload where the gate is -50 %.
- S5: the description does not grow.

Protocol-only is cheaper to build but ranges from 0 % to 71 % with the agent's
compliance, hurts Spanish memories when the agent writes English (a3), and
fails S5 if the description is read literally. Both together is slower and, at
10,000 memories, no better than (b) alone.

Why not blend, which has the better MRR across (0.647 against 0.582 es→en) and
the best latency: it can rank a table or stem alternative above the exact hit
(es `kw` MRR 0.901 to 0.865), which S3 forbids for same-language queries. It is
the fallback if the latency of append becomes a problem. Tiered adds 14.5
points of es→en recall@5 over append and lifts en→es to 45.7 %, but it changes
what a miss looks like (an agent that today reformulates after an empty result
would now always receive something): it needs the user's decision, not a quiet
default.

Cheap and measured, worth doing first whatever else is chosen: apply the
function-word removal and punctuation trimming to every query.

### Not verified here

- **The vocabulary is not held out.** It was written once, from general
  software vocabulary, after the 231 Spanish queries had been read (to write the
  agent expansions), and without opening the generator or its lexicon. The 218
  entries cover 83.4 % of the Spanish content words of the E2 queries (946 of
  1,134; the rest are mostly names spelled the same in both languages, plus
  `gestión`, `ciclo`, `salud`, `política`, `invalidación`, `manejo`, which the
  table lacks). Without the multi-word idioms the es→en score is 58.0 %, still
  over the target but with 8 points of margin. The real recall on real Spanish
  memories, and on vocabulary the table did not see, is unknown; the E2 corpus
  is synthetic and uses a closed lexicon.
- **The agent is simulated by the same model family that wrote the E2
  fixture.** A real agent may ignore the hints (a2, a2k) or follow them better
  or worse; no real agent was run.
- **Only the store level was timed**, on one machine, for 10,000 memories; not
  through MCP, not at 100,000, not on a real database. The gate comparison uses
  Engram measured in a separate process a few minutes apart; run-to-run
  variation is up to 10 %, so append at -51.4 % on the M11 workload is at the
  edge of the gate, sparse append (-55.7 %) is less so.
- **Tokens are characters divided by four**, not a tokenizer count.
- The en→es direction was measured but not designed for: the table only goes
  Spanish to English, and the gains there (8.6 % to 18.5 %) come from function
  words and stems.
- Eval and experiment code only: no test of the product binary, no MCP change.

### Reproduce

From the repository root, with `HOME`, `USERPROFILE`, `QBIT_JAY_DATA_DIR` and
`PI_CODING_AGENT_DIR` pointing at a temporary directory and
`QBIT_JAY_NO_IMPORT=1`:

```sh
go test -tags eval -run 'TestM41FixtureStable|TestM41Plan|TestM41RawEquivalence|TestM41Tokens|TestM41Coverage' -v ./internal/qbit/eval/
QBIT_JAY_EVAL_SIZES=1000,10000 go test -tags eval -run 'TestM41Compare|TestM41Agent|TestM41Both|TestM41Lean' -v -timeout 6000s ./internal/qbit/eval/
# latency, from WSL on the Linux filesystem (about 6 minutes at 10,000):
QBIT_JAY_M41_LAT=1 go test -tags eval -run TestM41Latency -v ./internal/qbit/eval/
```

`TestM41Compare` at 10,000 takes about 30 minutes on Windows (the `LIKE` path
is slow): start it with `nohup` and read the log. The upstream control and the
upstream latency used the same eval files with the store import path rewritten
and only `corpus.go`, `lexicon*.go`, `load.go`, `e2.go` plus a small test.

### M4.1 gate: held-out validation of the vocabulary (2026-12-02)

User condition: implement (b) only if it gives at least 50 % recall@5 on Spanish
queries over English memories that the table had not seen. The set is
`testdata/e2_heldout_queries.json` (commit `8e2d14f`, written by an independent
worker without seeing the table: 150 es→en, 50 es→es, 50 en→en, memories
outside the 150 of the E2 fixture, pinned by `TestHeldoutFixture`). The table
and the expansion code are exactly those of `17d1f23` (`git diff` empty);
measured once with `TestM41Heldout`, 10,000 memories, default match mode, same
store ranking as the other M4.1 runs.

| Variant | es→en recall@5 / MRR | es→es | en→en | Overall | Zero results |
| --- | --- | --- | --- | --- | --- |
| Current fork = upstream | 0.0 % / 0.000 | 40.0 % / 0.372 | 52.0 % / 0.520 | 18.4 % / 0.178 | 74.0 % |
| (b) function words only, sparse append | 2.0 % / 0.017 | 58.0 % / 0.496 | 54.0 % / 0.540 | 23.6 % / 0.217 | 68.4 % |
| **(b) full, sparse append** | **46.0 % / 0.402** | 74.0 % / 0.636 | 68.0 % / 0.670 | 56.0 % / 0.503 | 37.6 % |
| (b) full, blend | 46.0 % / 0.418 | 80.0 % / 0.720 | 68.0 % / 0.660 | 57.2 % / 0.527 | 37.6 % |
| (b) full, tiered | 84.7 % / 0.658 | 80.0 % / 0.700 | 98.0 % / 0.950 | 86.4 % / 0.725 | 1.2 % |

**The gate fails: 46.0 % is under 50 %** (E2 had 79.7 %). No query lost its
previous top-5 result in any variant. The upstream control was not re-run on
this set; on E2 it is identical to the fork.

Why: of the 666 Spanish content words in the 150 cross queries the table
covers 340 (51.1 %). Part of the rest is not a gap (English loanwords such as
`router`, `webhook`, `widget`, `cron`, `callback`, `tenant`, `oauth`, `sync`,
which already match the English memory). The real gaps are everyday Spanish
words and inflections the table had no entry for: `lenta/lento`, `muertos`,
`rechazo`, `buscador`, `renderizador`, `credenciales`, `horario(s)/huso(s)`,
`enmascarar`, `desactualizados/desincronizados`, `intermitentes`, `invalidar`,
`limpiar`, `llave`, `montos`, `reseteo`, `rotar`, `rompen/roto`, `saturada`,
`tope`, `transacciones`, `valores`, `viejos`, `ciclo`, `salud`, `política`,
`manejar`, `recuperar`, `presión`, `optimista`, `suave`, `tiempo`, `dinero`,
`cobro`, `cierre`, `vida`. Under AND one missing concept loses the query.

Options (not implemented):

1. Grow the table from these words and validate on a **new** held-out set
   (this one becomes a development set once its words are used). Expect more
   table, same maintenance cost, and a number that again has to be measured.
2. Sparse append with the OR tier (tiered): **84.7 %** on the same set with the
   same table, because one unknown word no longer kills the query. Cost: an
   empty result becomes a filled one (zero results 74.0 % to 1.2 %); needs the
   user's decision, recall@5 and MRR of same-language queries also rise (en→en
   52.0 % to 98.0 %), no query lost its top 5.
3. Protocol hint plus keywords (a1k): not measured on this set (it needs agent
   expansions written for it, and the agent's compliance is the risk found at
   T1).
4. Embeddings (Fase 2 M4 option 2): out of scope for M4.1.
5. Ship only the function-word fix (separate, measured commit the user already
   approved): es→es 40.0 % to 58.0 %, en→en 52.0 % to 54.0 % on this set, but
   es→en stays about 0 %.

### M4.1 implemented: function words (A) and tiered expansion (B)

User decision L5: tiered expansion with every appended result marked, together
with the function-word fix, then measure speed and validate on a second
held-out set (the parent runs it). Commits on `feat/m41-query-expansion`:
`ac19ecf` (A), `cb0e527` and `b34ad72` (B). Vocabulary: exactly the table of
`17d1f23` (`internal/qbit/queryexpand/vocab_es_en.txt`, hash pinned in
`TestVocabIsTheMeasuredOne`; `TestM41ProductMatchesTheMeasuredExperiment`
compares the product's expansion with the measured experiment on all 700 E2
and held-out queries).

What shipped:

- **(A)** `queryexpand.Clean` drops Spanish and English function words and the
  punctuation around words before the query is built, in `SearchContext` and
  `SearchPreviewsContext`. A word under three letters that is not a function
  word (`go`, `db`) still takes the substring fallback; a topic-key lookup keeps
  the query as written; a query with nothing to clean is built exactly as before.
- **(B)** `store.SearchExpandMode` (`QBIT_JAY_SEARCH_EXPAND=auto|off`,
  `ENGRAM_SEARCH_EXPAND` fallback, default auto): when the query as written
  returns no result or one, up to the limit: tier 2 `match: expanded` (only if
  the vocabulary translated a word; all words stemmed and with their English
  alternatives, required; with `match_mode any` the OR form), tier 3
  `match: approximate` (any of those words; `all` mode only). Original results
  first and untouched, appended ones never repeat them. Marker: `match` in the
  HTTP search JSON (full and compact) and the structured MCP results, a
  `| match: ...` suffix and a closing explanation in the MCP text, a suffix on
  the CLI line. `off`: no appended result, no marker anywhere. Tool description
  and input schema unchanged; the agent contract gained one guarantee line and
  was regenerated.

#### Before and after, 10,000 memories, `match_mode` all, recall@5 / MRR

Fork before M4.1 = upstream (identical, T0.8/T1). Held-out set: `e2_heldout_queries.json`,
150 es→en, 50 es→es, 50 en→en. "Zero" is the share of queries with no result.

| Set / group | Before (upstream) | (A) function words | (A) + (B) |
| --- | --- | --- | --- |
| E2 es→en (69) | 0.0 % / 0.000 | 0.0 % / 0.000 | **78.3 % / 0.591** |
| E2 es→es (162) | 73.5 % / 0.672 | 93.2 % / 0.869 | 98.8 % / 0.915 |
| E2 en→en (138) | 69.6 % / 0.640 | 84.1 % / 0.785 | 99.3 % / 0.908 |
| E2 en→es (81) | 8.6 % / 0.058 | 13.6 % / 0.083 | 45.7 % / 0.347 |
| E2 overall (450) | 49.3 % / 0.449 | 61.8 % / 0.569 | 86.2 % / 0.761 |
| E2 zero results | 44.0 % | 29.1 % | 0.2 % |
| Held-out es→en (150) | 0.0 % / 0.000 | 2.0 % / 0.017 | **82.7 % / 0.642** |
| Held-out es→es (50) | 40.0 % / 0.372 | 66.0 % / 0.620 | 88.0 % / 0.823 |
| Held-out en→en (50) | 52.0 % / 0.520 | 54.0 % / 0.530 | 98.0 % / 0.940 |
| Held-out overall (250) | 18.4 % / 0.178 | 25.2 % / 0.240 | 86.8 % / 0.738 |
| Held-out zero results | 74.0 % | 68.0 % | 0.8 % |

Both the E2 es→en (78.3 %) and the held-out es→en (82.7 %) clear the 50 % of
S2. Share of the returned results that carry a marker (all queries of the set,
`all` mode): E2 4.0 % expanded and 77.3 % approximate, held-out 10.1 % and
82.4 %. Once the expansion runs it fills to the limit, so most of what it
appends is the loose tier. `match_mode any`: E2 and held-out unchanged by (B)
(the original `any` query already returns two or more results), (A) alone
takes E2 from 37.1 % / 0.329 to 70.9 % / 0.643 and the held-out set from
12.4 % / 0.119 to 51.6 % / 0.463.

**No query lost its top-5 result**, per query, both modes: before to (A), 0 of
450 E2 and 0 of 250 held-out queries, in `all` and in `any` mode; (A) to (A)+(B),
0 of the same 1,400 query/mode pairs; before to (A)+(B), 0 (gained: E2 166
`all` and 152 `any`, held-out 171 and 98). Dumps compared with
`TestM41DumpRanks` on the tree before (A) (`2080842`) and after.

#### Why the expansion runs only for 0 or 1 results

First implementation (fill up to the limit whenever the original returned
fewer results than the limit): **the S4 gate failed**. WSL, 10,000 memories,
compacted, store level, M11 workload (300 queries), p95 in ms, Engram `11521f4`
measured in the same session:

| Tree | p95 | vs Engram |
| --- | --- | --- |
| Before M4.1 (`2080842`) | 13.61 / 13.43 | -64 % |
| (A) only (`QBIT_JAY_SEARCH_EXPAND=off`) | 12.28 / 12.44 | -67 % |
| (A) + (B), every search under the limit, first version | 25.44 / 24.74 | -33 % (fail) |
| same, tier queries select ids only, no stem-only expanded tier, one bm25 | 18.41 / 18.20 | -46 % / -45 % (fail) |

Profile (pprof, 2 rounds): 38.5 s of the 56 s spent in `SearchPreviewsContext`
were the tier queries; inside them FTS5 iteration of the union of the loose
terms (`_fts5ExprNodeNext`, 27 s) and `bm25` (22 s). A tier costs about as much
as the query itself (compacted index, queries returning fewer than five
results: original p50/p95 5.98 / 11.33 ms, AND tier 5.62 / 13.51, OR tier
7.29 / 16.49); 21 % of the M11 queries return one to four results, so the
slowest 5 % are all tiered. Tried and rejected: filtering by the FTS `project`
column (slower, 17.5 / 18.7 ms), `ORDER BY bm25` only (-7 % on the OR tier),
`ORDER BY rank` (-14 %), neither enough. The remaining lever is how often the
tiers run, so the trigger was made a floor:

| Expand when the original returned fewer than | M11 p95 (Engram 35.30) | vs Engram | E2 es→en / held-out es→en recall@5 | E2 / held-out overall |
| --- | --- | --- | --- | --- |
| 1 (none) | 12.09 | -65.8 % | 52.2 % / 76.7 % | 82.0 % / 82.8 % |
| **2 (none or one), shipped** | 13.79 | -60.9 % | 78.3 % / 82.7 % | 86.2 % / 86.8 % |
| 3 | 18.26 | -48.3 % (fail) | 85.5 % / 83.3 % | 87.3 % / 87.2 % |
| 5 | 19.74 | -44.1 % (fail) | 92.8 % / 84.0 % | 88.4 % / 87.6 % |

#### S4, final, shipped code

WSL2 Ubuntu, ext4, Go 1.26.11, 10,000 memories, FTS compacted (26 to 3 segments),
3 interleaved rounds after a warm-up, two sessions, upstream measured right
after each (its own store call, no compaction). p95 in ms.

| Workload | Session | Engram | (A) only | (A) + (B) | (A) + (B) vs Engram |
| --- | --- | --- | --- | --- | --- |
| M11 (300 queries; gate) | 1 | 33.81 | 11.86 | 13.53 | **-60.0 %** |
| M11 | 2 | 37.62 | 13.31 | 15.51 | **-58.8 %** |
| E2 (450 queries) | 1 | 41.62 | 13.15 | 54.90 | +31.9 % |
| E2 | 2 | 44.41 | 13.50 | 59.77 | +34.6 % |

The gate (M11 workload, at least 50 % below Engram) holds with 9 to 10 points
of margin. The E2 workload is not a gate, but it is the realistic Spanish mix:
many of its queries trigger the expansion (up to three queries each),
so its p95 is above Engram's, whose search returns nothing quickly for them.
That is the price of the 0.2 % zero-result rate; `QBIT_JAY_SEARCH_EXPAND=off`
removes it (E2 p95 13.2 ms).

#### Checks

- `GOTOOLCHAIN=local go build ./...` and `go vet ./...`: clean (Windows and WSL).
- WSL (Ubuntu, Linux-fs copy with a git repository): `internal/qbit/...`,
  `internal/mcp`, `internal/server`: all pass. `internal/store`: all pass but
  `TestStartupCancellationOwnedLockEOF`; `cmd/qbit-jay`: all pass but
  `TestDoctorClosedSpaceSeverity`, `TestDoctorHostSessionLifecycle`,
  `TestDoctorHostSessionLeavesUninitializedDirectoryUntouched`,
  `TestHostBindingDataDirHonorsEnvOverride`,
  `TestClaudeSessionContextConfirmedBinding` and
  `TestClaudeSessionContextEscapesIdentityAndSkipsPi`. The same seven fail on
  the tree before (A) in the same environment, so they are not caused by M4.1.
- Deadcode ratchet (`scripts/deadcode-ratchet.sh`, WSL): no newly unreachable
  functions.
- Existing tests changed: the topic-key preview test queried `without topic`
  (a function word); it now queries `nil topic`. `TestPiInputDependencyCopy`
  copies the vocabulary file with the Go sources.

#### Not verified

- The second held-out set (`e2_heldout2_queries.json`) is not run here; the
  vocabulary was not edited after the first one.
- Store level only: not through the MCP handler, not at 100,000 memories, not
  on a real database. One machine, two sessions.
- Recall is measured for the target memory only; the precision of the
  approximate results (what else is returned) is not measured. They are 77 to
  82 % of the appended results.
- Match mode `any` does not benefit: a Spanish query in `any` mode matches
  something in nearly every memory, so the expansion rarely runs (es→en 1.4 %
  E2, 24.0 % held-out).
- The E2 workload p95 is 32 to 35 % above Engram's, as noted.
- Pi plugin and HTTP clients were not run against the new field; it is additive
  and absent when no result is marked.

#### Reproduce

```sh
# before/after per group and marker share (QBIT_JAY_SEARCH_EXPAND=off|auto):
QBIT_JAY_M41_PRODUCT=1 go test -tags eval -run 'TestM41Product$' -v ./internal/qbit/eval/
# per-query ranks of two trees, then compare the files (no query may lose its top 5):
QBIT_JAY_M41_RANKS=<file> go test -tags eval -run TestM41DumpRanks ./internal/qbit/eval/
# latency, from WSL on the Linux filesystem; floor with QBIT_JAY_EVAL_EXPAND_BELOW:
QBIT_JAY_M41_LAT=1 QBIT_JAY_M41_LAT_ONLY=product go test -tags eval -run TestM41Latency -v ./internal/qbit/eval/
QBIT_JAY_M41_TIERCOST=1 go test -tags eval -run TestM41TierCost -v ./internal/qbit/eval/
```

### M4.1 second held-out set and precision of the appended results

Final validation. `testdata/e2_heldout2_queries.json` (merge `722ec67`): written
by an independent worker without the vocabulary or any earlier query, 150 es→en,
50 en→en, 50 es→es, memories disjoint from the E2 fixture and from the first
held-out set. Vocabulary and product code exactly as shipped (`1ced591`);
nothing edited after seeing the numbers. 10,000 memories, store level, default
match mode `all`, limit 10 (shipped trigger: the expansion runs when the query
as written returns 0 or 1 results).

#### Second held-out set: recall@5 / MRR (zero-result rate)

| Group | Upstream (before M4.1) | (A) only (`QBIT_JAY_SEARCH_EXPAND=off`) | (A) + (B) |
| --- | --- | --- | --- |
| es→en (150) | 0.0 % / 0.000 | 0.7 % / 0.007 (84.7 %) | **65.3 % / 0.479** (0.0 %) |
| es→es (50) | 4.0 % / 0.040 | 14.0 % / 0.140 (80.0 %) | 66.0 % / 0.525 (0.0 %) |
| en→en (50) | 20.0 % / 0.185 | 24.0 % / 0.220 (74.0 %) | 94.0 % / 0.847 (4.0 %) |
| Overall (250) | 4.8 % / 0.045 | 8.0 % / 0.076 (81.6 %) | 71.2 % / 0.562 (0.8 %) |

The "before" column is computed from the per-query ranks of the tree before
(A) (`2080842`); its zero-result rate was not recorded. Share of returned
results that carry a marker, (A)+(B): 4.8 % `expanded` and 90.5 %
`approximate` overall (es→en 7.1 % and 88.0 %, es→es 2.1 % and 95.1 %, en→en
0.2 % and 93.3 %). `match_mode any`, overall: before 6.8 % / 0.061, (A) only
44.4 % / 0.345, (A)+(B) 44.8 % / 0.346 (es→en 21.3 %, es→es 70.0 %, en→en
90.0 %).

**S2 holds on unseen queries: es→en 65.3 % (at least 50 %), the lowest of the
three sets**:

| Set | es→en recall@5 / MRR (A)+(B) |
| --- | --- |
| E2 (vocabulary written after reading it) | 78.3 % / 0.591 |
| First held-out | 82.7 % / 0.642 |
| Second held-out | 65.3 % / 0.479 |

The vocabulary knows 49.1 % of the Spanish content words of this set's es→en
queries (309 of 629; 51.1 % on the first set). Spanish words it lacks that
recur here: `lento/lentas`, `reseteo`, `nombres`, `muertos`, `rotar/roto`,
`intermitente(s)`, `interbloqueo`, `interruptor`, `sensible(s)`, `sanear/saneado`,
`horario`, `huso`, `limpiar`, `montos`, `buscador`, `renderizador`,
`pantalla(s)`, `salud`, `ciclo`, `manejar`, `invalidar`, `acceso`, `cobro`,
`dinero`; English loanwords in the queries (`cron`, `router`, `callback`,
`gateway`, `runner`, `oauth`, `flags`) match the English memory directly. The
table was not edited.

#### No query lost its top-5 result, second set

| Step | `all` mode | `any` mode |
| --- | --- | --- |
| before M4.1 to (A) | 0 lost, 8 gained | **2 lost**, 96 gained |
| (A) to (A)+(B) | 0 lost, 158 gained | 0 lost, 1 gained |
| before M4.1 to (A)+(B) | 0 lost, 166 gained | 2 lost, 97 gained |

The two `any`-mode losses come from (A), not from (B):
`decisión sobre CORS en el pipeline de analítica` (es→en, rank 1 before, 9
after) and `preferimos Nginx para restablecer contraseñas` (es→es, rank 4
before, outside the top 10 after). With function words dropped, an `any`
query is ranked by its content words only: before, the short words (`en`) sent
the first query to the recency scan and `para` counted as a term. E2 and the first
held-out set had 0 losses in `any` mode (0 of 700 pairs), so the total over the
three sets is 2 of 1,900 query/mode pairs, both in `any` mode. Not fixed here (no product changes in this step).

#### Precision of the appended results: a proxy, not relevance

The generator knows every memory's topic. For each query whose results include
an appended result, the test counts the appended results whose memory has the
**same topic as the target** and compares with a random baseline: the share of
the other memories of the same project (the search is project-scoped) that
have the target's topic. **This is a proxy.** A same-topic result is not
necessarily relevant to the query, a different-topic one is not necessarily
wrong, and the target's topic is the only ground truth. It shows whether the
appended results are better than a random pick, not how many are useful.
`TestM41Precision`, 10,000 memories, `all` mode, limit 10, shipped trigger.

| Set | Tier | Queries with appended results | Appended results | Same topic as target | Random baseline | Lift |
| --- | --- | --- | --- | --- | --- | --- |
| E2 | expanded | 67 | 140 | 46.4 % | 2.4 % | 19.1x |
| E2 | approximate | 296 | 2,708 | 34.2 % | 2.5 % | 13.5x |
| First held-out | expanded | 86 | 228 | 50.4 % | 2.5 % | 20.4x |
| First held-out | approximate | 207 | 1,866 | 30.4 % | 2.4 % | 12.4x |
| Second held-out | expanded | 48 | 111 | 55.9 % | 2.5 % | 22.2x |
| Second held-out | approximate | 223 | 2,098 | 38.4 % | 2.5 % | 15.4x |

Reading: both tiers are far better than random (12 to 22 times), the
`expanded` tier clearly better than the `approximate` fill (46 to 56 % against
30 to 38 % same topic). Even so, **60 to 70 % of the approximate results are of
another topic than the target's**: the loose tier is mostly weak matches, and
it is most of what is appended (90 % of the returned results on the second
set), which is why the marker exists. Agents should read `match:
approximate` as "maybe", and `expanded` as "probably a translation of your
query".

#### Not verified

- The proxy above is the only precision measure; actual relevance of appended
  results to the query text was not judged by anyone.
- Latency was not re-measured (no product change since `1ced591`).
- Store level, one machine; the Windows tree was used for these runs (recall
  does not depend on the machine).

#### Reproduce

```sh
# per group, markers, per-query ranks (QBIT_JAY_SEARCH_EXPAND=off|auto):
QBIT_JAY_M41_PRODUCT=1 go test -tags eval -run 'TestM41Product$' -v ./internal/qbit/eval/
QBIT_JAY_M41_RANKS=<file> QBIT_JAY_M41_RANKS_ONLY=heldout2 go test -tags eval -run TestM41DumpRanks ./internal/qbit/eval/
QBIT_JAY_M41_PRECISION=1 go test -tags eval -run TestM41Precision -v ./internal/qbit/eval/
go test -tags eval -run TestM41Heldout2Coverage -v ./internal/qbit/eval/
```

### M4.1 `any` mode: function-word fix (A) corrected (L8, L9)

The second held-out set showed two queries that lost their top-5 result in
`match_mode any` because of (A). User decision L8: fix (A) so `any` does not
change the ranking of what it already found, and re-verify the 1,900
query/mode pairs; and accept, document, the E2-workload latency.

**Cause (reproduced first as two RED tests against the search before (A)):**

- `decisión sobre CORS en el pipeline de analítica`: the short word `en` sent
  the OR query to the recency-ordered `LIKE` scan, where the newest memory is
  rank 1. Without the function words it is an FTS5 query ranked by bm25, which
  does not reproduce that order (rank 1 became rank 9).
- `preferimos Nginx para restablecer contraseñas`: no short word, but `para` was
  one of the OR terms and ranked the memories that contain it; without it the
  target went from rank 4 to outside the top 10 (in the test, rank 1 to 9).

**Fix (`13159b4`, `searchTextFor` in `internal/store/search_expand.go`):** in
`match_mode any` the query is built exactly as before M4.1; in `all` (the
default) the function words and the punctuation around words are still
dropped. Why this and not the narrower options: keeping the cleaning when it
"does not change the execution path" fixes the first query but not the second
(both are FTS5 before and after). An OR query returns the limit almost always,
so removing a word from it can only re-rank results it already had, never add
one: no variant of the cleaning can promise "no loss" except not applying it.
In `all` mode removing a required word only widens the set, and every pair
measured kept its top 5 (0 of 950 pairs).

**Cost of the fix, stated plainly:** (A) had also lifted `any` mode (E2 any
37.1 % to 70.9 %). That gain is gone; `any` is again what upstream returns.
(B) does not change it either (the original `any` query already returns
two or more results).

#### No-loss check, 1,900 query/mode pairs

E2 (450 queries) and both held-out sets (250 each), both modes, per-query ranks
of the tree before (A) (`2080842`) against the shipped tree:

| Set | `all`: lost / gained | `any`: lost / gained |
| --- | --- | --- |
| E2 | 0 / 166 | 0 / 0 |
| First held-out | 0 / 171 | 0 / 0 |
| Second held-out | 0 / 166 | 0 / 0 |

**0 of 1,900 lost** (the two earlier losses are gone). `any` is identical to
upstream.

#### Recall@5 / MRR per group, 10,000 memories (shipped code)

`all` mode (unchanged by the fix; zero-result rate in brackets):

| Group | E2 | First held-out | Second held-out |
| --- | --- | --- | --- |
| es→en | 78.3 % / 0.591 (0.0 %) | 82.7 % / 0.642 (0.0 %) | 65.3 % / 0.479 (0.0 %) |
| es→es | 98.8 % / 0.915 (0.0 %) | 88.0 % / 0.823 (2.0 %) | 66.0 % / 0.525 (0.0 %) |
| en→en | 99.3 % / 0.908 (0.7 %) | 98.0 % / 0.940 (2.0 %) | 94.0 % / 0.847 (4.0 %) |
| en→es | 45.7 % / 0.347 (0.0 %) | n/a | n/a |
| Overall | 86.2 % / 0.761 (0.2 %) | 86.8 % / 0.738 (0.8 %) | 71.2 % / 0.562 (0.8 %) |
| Marked: expanded / approximate | 4.0 % / 77.3 % | 10.1 % / 82.4 % | 4.8 % / 90.5 % |

`any` mode (now identical to upstream; in brackets what (A) gave before this fix):

| Group | E2 | First held-out | Second held-out |
| --- | --- | --- | --- |
| es→en | 0.0 % / 0.000 | 1.3 % / 0.015 | 1.3 % / 0.010 |
| es→es | 49.4 % / 0.448 | 0.0 % / 0.000 | 2.0 % / 0.005 |
| en→en | 60.1 % / 0.536 | 58.0 % / 0.552 | 28.0 % / 0.270 |
| Overall | 37.1 % / 0.329 (was 70.9 % / 0.643) | 12.4 % / 0.119 (was 51.6 % / 0.463) | 6.8 % / 0.061 (was 44.8 % / 0.346) |

#### S4: latency of `mem_search`, 10,000 memories, store level

WSL2 Ubuntu, ext4, Go 1.26.11, compacted, 3 interleaved rounds after a warm-up,
two sessions, Engram `11521f4` right after each. p95 in ms.

| Workload | Session | Engram | (A) only (`off`) | (A) + (B) | (A) + (B) vs Engram |
| --- | --- | --- | --- | --- | --- |
| M11 (300 queries; the gate) | 1 | 36.82 | 12.96 | 14.89 | **-59.6 %** |
| M11 | 2 | 34.88 | 12.70 | 14.55 | **-58.3 %** |
| E2 (450 queries) | 1 | 43.90 | 13.83 | 57.01 | +29.9 % |
| E2 | 2 | 45.05 | 13.38 | 58.59 | +30.0 % |

The gate (M11 workload, at least 50 % below Engram) holds with 8 to 10 points
of margin. **Accepted and documented (L8): on the E2 workload, a mostly
Spanish mix of sentence queries where many searches trigger the expansion, the
p95 is about 30 % above Engram's** (it was 32 to 35 % before the fix; the `any`
queries no longer take the cleaned path). The mitigation is
`QBIT_JAY_SEARCH_EXPAND=off` (E2 workload p95 13.4 to 13.8 ms). DOCS.md says so
next to the variable.

#### Checks

- `GOTOOLCHAIN=local go build ./...`, `go vet ./...`: clean.
- WSL (Linux-fs copy with a git repository): `internal/qbit/...`, `internal/mcp`,
  `internal/server` pass; `internal/store` passes but
  `TestStartupCancellationOwnedLockEOF`; `cmd/qbit-jay` passes but the six tests
  listed under "M4.1 implemented". The same seven fail on the tree before (A)
  in this environment.
- Deadcode ratchet: no newly unreachable functions.
- New tests: `TestSearchAnyModeKeepsTheTop5WhenAShortWordChangedThePath`,
  `TestSearchAnyModeKeepsTheTop5WhenAFunctionWordWasATerm` (RED before the fix,
  rank 1 to rank 9 each) and `TestSearchAllModeKeepsTheTop5OfTheQueryAsWritten`,
  all against a reference implementation of the pre-(A) search. The `any` case
  of `TestSearchDropsFunctionWords` was removed (it asserted the cleaning).

#### Not verified

- `all` mode has no proof of "no loss", only 0 of 950 measured pairs: removing a
  required word widens the set but can re-rank old results.
- The precision of the appended results is still the topic proxy of the previous
  section; latency was measured at the store level only.

### M4.1 PR review and CI follow-ups (L10)

PR #42. CI fixes (`6295a32` lint QF1002, `fc149ad` the embedded vocabulary
pinned to `eol=lf` in `.gitattributes`; the file's content and pinned hash are
unchanged) and the review and verifier follow-ups (`621f75c`, `182f94a`).

#### What changed

| Item | Change |
| --- | --- |
| R3-002 function-word list | Only articles, prepositions, conjunctions, pronouns, interrogatives and tense auxiliaries are dropped. Removed from the list: `no, not, without, can, could, should, would, will, shall, may, might, do, does, have, has, had, having, over, under, before, after, i` and Spanish `sin, bajo, ni, ya, mas, más, decidimos, descubrimos, encontramos, hicimos, fuimos`. `not found` stays `not found`. `TestClean` and `TestIsFunctionWord` pin what is dropped and what is kept |
| R3-001 comment | `Clean` returns the words in order joined by single spaces; the comment and the test label say so |
| R3-003 brackets | A closing bracket that has its opener in the word stays (`f()`, `arr[0]`, `map[k]`; `(foo())` becomes `foo()`); before, `f()` became `f(`. Store tests: `f()`, `foo()`, `(foo())`, `the f() call?` in `all`, the first two and `call f()` in `any` |
| Tier failure | A failing expansion tier is logged once per error kind (`logTierFailure`), not swallowed; the search keeps the original results |
| Cancelled context | `TestRunExpansionTiersReturnsACancelledContext` |
| Oversized queries | The 768-term cap of the substring scan applies to the query as written whenever it has a word under three letters, in `SearchContext` and `SearchPreviewsContext`: `"tiempo de espera " × 3000` is `ErrFTSQueryTooLarge` again in every match mode, expansion on or off. A query over 768 words is never expanded |
| HTTP `rank` | DOCS.md says the full-format `rank` is now a real bm25 value for queries that used to fall to the substring scan (`0`, newest first) |

The experiment list of T1 (`stopwordText` in the eval package) is unchanged;
`TestM41ProductMatchesTheMeasuredExperiment` now requires the product list to
be a subset of it and the expansion expression to be identical for every query
without a removed word (912 of the 950 queries of the three sets).

#### Re-measured, shipped code, 10,000 memories

**No-loss check, 1,900 query/mode pairs** (E2 and both held-out sets, both modes,
against the tree before M4.1): **0 lost** (gained in `all` mode: 164 E2, 171
first held-out, 165 second; `any` is identical to upstream).

`all` mode, recall@5 / MRR, zero-result rate in brackets; the change against the
previous list in the last column:

| Group | E2 | First held-out | Second held-out | Change |
| --- | --- | --- | --- | --- |
| es→en | 78.3 % / 0.588 (0.0 %) | 82.7 % / 0.642 (0.0 %) | 65.3 % / 0.474 (0.7 %) | none |
| es→es | 98.8 % / 0.913 (0.6 %) | 88.0 % / 0.823 (2.0 %) | 66.0 % / 0.525 (0.0 %) | none |
| en→en | 97.8 % / 0.901 (2.2 %) | 98.0 % / 0.940 (2.0 %) | 92.0 % / 0.827 (6.0 %) | E2 -1.5 pt, second -2.0 pt |
| en→es | 45.7 % / 0.347 (0.0 %) | n/a | n/a | none |
| Overall | 85.8 % / 0.757 (0.9 %) | 86.8 % / 0.738 (0.8 %) | 70.8 % / 0.555 (1.6 %) | E2 -0.4, second -0.4 pt |

Previous list (L9): overall 86.2 % / 0.761, 86.8 % / 0.738 and 71.2 % / 0.562.
Against the previous list five queries lost their top-5 result (three on E2,
two on the second set) and two gained it; the five held a word that is now
kept and must match (`not`, `can`, `will`, ...). They are not losses against
upstream (0 of 1,900). The zero-result rate rises 0.2 to 0.9 % on E2 for the
same reason. Marked share: E2 4.0 % expanded and 77.4 %
approximate, first held-out 9.9 % and 82.6 %, second 4.6 % and 90.7 %.

#### S4: `mem_search` p95 at 10,000 memories, store level

WSL2 Ubuntu, ext4, Go 1.26.11, compacted, 3 interleaved rounds after a warm-up,
two sessions, Engram `11521f4` right after each. p95 in ms.

| Workload | Session | Engram | (A) only (`off`) | (A) + (B) | (A) + (B) vs Engram |
| --- | --- | --- | --- | --- | --- |
| M11 (the gate) | 1 | 38.28 | 13.46 | 14.63 | **-61.8 %** |
| M11 | 2 | 35.55 | 13.12 | 14.93 | **-58.0 %** |
| E2 | 1 | 46.86 | 14.45 | 58.00 | +23.8 % |
| E2 | 2 | 45.23 | 13.98 | 57.73 | +27.6 % |

The gate holds. The E2 workload (accepted at L8, documented in DOCS.md next to
`QBIT_JAY_SEARCH_EXPAND=off`) is 24 to 28 % above Engram in these two sessions
(it was about 30 % before this round; Engram's own p95 varied 42 to 47 ms
between sessions).

#### Checks

- `go build ./...`, `go vet ./...`: clean (Windows and WSL).
- WSL Linux-fs copy: `internal/qbit/...`, `internal/mcp`, `internal/server` pass;
  `internal/store` passes but `TestStartupCancellationOwnedLockEOF`, and
  `cmd/qbit-jay` but six tests, the seven that fail on the tree before M4.1 in
  this environment. The vocabulary hash test passes on both platforms with
  `eol=lf`.
- Deadcode ratchet: no newly unreachable functions.
- `golangci-lint run ./...` (the binary in the WSL `~/go/bin`): 88 findings, none in a file or
  line this branch changed (they are `errcheck`, `staticcheck` and `unused`
  findings in `internal/cloud`, `internal/server/server.go`, `plugin`, `cmd`
  `main.go:203` and `store_test.go:11385`); the QF1002 finding of CI is gone. I
  did not run the CI lint job itself (its `new-from-rev` setting).

#### Not verified

- `golangci-lint` here reports pre-existing findings; whether CI's lint job
  passes now depends on its configuration, not run.
- Windows CI after `eol=lf`: the hash test passes locally on Windows and Linux;
  a fresh Windows checkout was not made.
- The earlier limits stand: store-level latency on one machine, topic-proxy
  precision, `all`-mode "no loss" measured (0 of 950 pairs), not proved.

## E4: saving without duplicates (M9, T1)

The evaluator that M9 starts from (spec: row «E4 Guardado»). Measurement only:
no product change. Code: `internal/qbit/eval/e4*.go`; held-out fixture and
authoring rules: `internal/qbit/eval/testdata/README.md` (section
`e4_heldout.json`).

### Design

A deterministic synthetic save stream with its ground truth, replayed through
the **MCP `mem_save` handler of the process** (JSON-RPC in, envelope out), with
the arguments agents send: `title`, `content`, `type`, `scope`, `project` and,
when the simulated agent sends one, `topic_key`. Nothing else is set, so project
resolution, the implicit session, the `topic_key` upsert, the `duplicate_count`
window, `FindCandidates` and the pending relations all run as they do for an
agent.

**Stream** (`GenerateE4(seed 20261202, 60 families)`: 354 saves of 151 distinct
memories, so 203 merges are possible). Five projects (three English, two
Spanish; 25 % of the memories are written in the other language), two scopes
(`project`, `personal`), decisions (60 %) and bug fixes (40 %). A *family* is a
project, a scope and a component that hold two or three **different memories
that look alike**; every memory is saved once and then repeated the ways agents
repeat:

| Save kind | What it is | Ground truth |
| --- | --- | --- |
| `new` | the first save of a memory | starts a memory |
| `exact` | identical title, content, type | same memory |
| `retitle` | same content, another title (synonyms of the component and the aspect) | same memory |
| `paraphrase` | other title and other wording, same facts | same memory |
| `edit` | the same text plus a small edit (a note, a PR reference, a title suffix) | same memory |
| `update` | the same topic with a changed fact (a new value and reason, or a bug that shipped in a release); the latest facts must survive | same memory |
| `translate` | the same memory saved again in the other language | same memory |

Lookalike memories (all **different** memories, labelled in the stream):
`lookalike_aspect` (same component, another aspect or symptom),
`lookalike_subject` (same component and aspect, another subject and value, e.g.
the retry limit for another client), `lookalike_cause` (same component and
symptom, another cause and fix), `lookalike_collide` (a lookalike that also
reuses its sibling's `topic_key`: the case where the key alone cannot tell two
memories apart), `twin_scope` and `twin_project` (identical text kept in another
scope or project: isolation).

**Agent behaviour with `topic_key`** (per memory): the same key on every save
(`key_all`, 45 % of the draws), none (`key_none`, 25 %), none first and a key
later (`key_late`), a key only on the first save (`key_first_only`), and a key
that drifts on every save (`key_drift`). Titles and contents use four styles each
(the What/Why/Where/Learned shape of the protocol, prose, bullets, one line), so
all memories share boilerplate the way real ones do.

Ground truth: every save carries its `Group` (the underlying memory) and the
`Facts` of its version (verbatim substrings of its content: a value, a reason, a
cause, a fix, a release); a memory's *final facts* are those of its latest save.
Inside one project, scope and component no two memories share a topic (the same
topic twice would be an update of one memory, not two); the generator tests
check this and that every fact is in its content. Dedupe-window timing is not
simulated: every save of the stream is inside the 15-minute window.

**Metrics** (`ScoreE4`, a pure function with its own unit tests):

- *Duplicates left*: sum over memories of (stored rows - 1); also as a share of
  the 203 possible merges, by save kind and by `topic_key` behaviour of the
  save that left a new row.
- *Wrong merges* (must be 0): one per extra memory that shares a row with
  another memory. *Memories whose latest facts are lost*: a memory whose final
  facts are stored in none of its rows (content overwritten or dropped).
- *Candidates shown to the agent*: for every repeat that did not merge (a
  "stray"), whether `candidates[]` of the response contained one of the rows of
  the same memory (recall); of all entries returned on repeat saves, the share
  that point to the same memory (precision); and the entries returned on the
  first save of a memory, split into lookalikes of its family (what the agent
  should be shown) and others.
- *`mem_save` p50 / p95 / mean* of the handler call (request decode, project
  resolution, save, candidate search, JSON encode), pooled over the replays.

**Database.** A fresh store per replay, with `QBIT_JAY_E4_BACKGROUND` unrelated
rows first (default 2,000; pseudo-words that match nothing in the stream, so
they size the tables and indexes without adding candidate noise). Where the tree
has `CompactFTS` (the fork, M11) the FTS5 index is compacted before the stream,
as its idle compaction would have done in a running product; upstream has no
compaction. `QBIT_JAY_E4_COMPACT=off` skips it. Outcome counters are taken from
the first replay and the run fails if another replay differs.

**Held-out (S4).** `testdata/e4_heldout.json` holds pairs of saves (`same`,
`update`, `different`) written by someone who has read neither the detection
code nor the stream templates; the loader converts it to the same stream type
and the same scorer measures it. It is committed **empty**; the tests skip while
it has no pairs, and the authoring rules are in the fixture README. **No
held-out numbers exist yet.**

### Baseline: upstream against the fork

Upstream `11521f4` unchanged (only the E4 files copied in, adapted by the module
path) against the fork `a656117` plus this work, alternating, three runs each,
three replays per run, WSL Ubuntu on the Linux filesystem, Go 1.26.11, 16 CPUs,
2,000 background rows. `mem_save` p50 / p95 are the median of the three per-run
values (range in brackets).

| Dev stream (354 saves, 151 memories, 203 merges possible) | Upstream `11521f4` | Fork |
| --- | --- | --- |
| Stored rows | 203 | 203 |
| **Duplicates left** | **64 (31.5 % of the possible)** | **64 (31.5 %)** |
| left by kind | paraphrase 17, retitle 14, update 12, translate 11, edit 10, exact 0 | same |
| left by `topic_key` behaviour | none 32, drift 16, first-only 9, late 7, every-save 0 | same |
| merged into the right row | exact 57, edit 25, paraphrase 24, update 17, retitle 9, translate 7 | same |
| **Wrong merges (must be 0)** | **12** (all `lookalike_collide`) | **12** (same) |
| Memories whose latest facts are lost | 12 (7 collide siblings, 5 their partners) | 12 (same) |
| Candidate recall (strays shown their twin) | 56 / 64 = 87.5 % | 56 / 64 = 87.5 % |
| Candidate precision (entries on repeat saves) | 69 / 214 = 32.2 % | 69 / 214 = 32.2 % |
| Candidates on first saves | 219 (52 to a lookalike of the family, 167 to others) | same |
| `mem_save` p50 (ms) | 17.78 (16.87-18.16) | 20.44 (20.36-20.84) |
| `mem_save` p95 (ms) | 27.49 (25.15-28.62) | 31.25 (29.46-31.29) |

Fork without the FTS5 compaction (`QBIT_JAY_E4_COMPACT=off`, same stream, three
runs each): outcome counters as above; p50 21.69 (20.89-22.55) against 17.70
(17.43-17.92) upstream, p95 33.01 (31.68-33.38) against 27.91 (27.29-27.95).

At 10,000 background rows, compacted (two runs each): outcome counters equal in
both trees (recall 57 / 64, precision 70 / 215); p50 29.59 (29.45-29.74) fork
against 27.79 (27.34-28.23) upstream (+6.5 %), p95 45.15 (44.31-45.99) against
44.40 (42.93-45.87) (+1.7 %).

**Reading.**

- The outcomes are **identical on both trees**, on every run: M1 (no loss), M11
  (speed, indexes, compaction) and M4.1 (search) did not change what `mem_save`
  stores or which candidates it returns, and E4 shows it. There is no
  difference in the counters to explain.
- What Engram does today, in numbers: a repeat merges only when the same
  `topic_key` is sent (the `topic_key` upsert) or when title, content and type
  are identical inside the dedupe window (`duplicate_count`). Every repeat that
  needs more than that (`retitle`, `paraphrase`, `edit` with a new title,
  `translate`, and any `update` without a key) leaves a second row: 64
  duplicates, 31.5 % of what a perfect saver would remove. With the same
  `topic_key` on every save nothing is left, **and** the 12 lookalikes that
  reuse a sibling's key silently overwrite it: 12 wrong merges and 12 memories
  whose latest facts exist nowhere. Those 12 and the 64 are what M9 has to bring
  to 0 and to at most 32 (S3).
- The agent is shown the twin of 56 of 64 stray repeats (87.5 %), but 2 of 3
  entries on repeat saves are not the same memory, and 219 candidates come on
  first saves (52 of them a lookalike of the family, which is what an agent
  should see; 167 unrelated). Recall is not saturated; precision is the weak
  side.
- `mem_save` latency: the fork is **slower here** than upstream (p95 +13.7 % at
  2,000 background rows with the compaction, +18 % without it, +1.7 % at
  10,000 with it), not the -15 % to -20 % of the M11 section. That gain was
  measured on the E3 corpus, where the candidate search of `mem_save` matches
  many rows and the compaction saves most of its time. E4's background rows
  match nothing, so the candidate search is cheap in both trees, and what
  remains is the fork's extra index maintenance on writes (the store-level
  `mem_save` penalty already listed in M11) and its other changes since
  `11521f4`; that attribution is a hypothesis, I did not profile it. E4's
  latency is a regression check for M9 against the fork as it is now; the gate
  of M11 (15 % below Engram) stays measured by the M11 procedure.

### Not verified

- **Held-out set**: empty; nothing was measured on independently authored saves
  (S4 stays open until the held-out worker fills the fixture and it is run).
- Latency: one machine, three runs per tree (two at 10,000), a stream of 354
  saves; the cause of the fork's slower `mem_save` on this stream is not
  established.
- Not simulated: saves further apart than the 15-minute dedupe window, other
  `org` values, several agents saving at once, the stdio transport, and
  `mem_judge` (the harness never judges the candidates; it only reads them).
- `MCPConfig{}` defaults: three candidates per save, no BM25 floor.
- The ground truth is a modelling choice: a `lookalike_collide` memory is
  labelled *different* from the sibling whose `topic_key` it reuses. A product
  that treats same-key saves as updates by design will count those 12 as wrong
  merges; the counters report them separately (`wrong_merges_by_look`) so the
  question is visible, not hidden.
- Windows: the E4 unit tests (generator, scorer, loader, replay) pass there, but
  the numbers above are WSL only.

### Reproduce

```sh
# from WSL, not under /mnt/c; <upstream-repo> is a clone of Gentleman-Programming/engram
bash scripts/qbit/e4-baseline.sh <upstream-repo> 11521f4 <fork-checkout> "$HOME/e4/work"
python3 scripts/qbit/e4-aggregate.py "$HOME/e4/work/out"
# options: QBIT_JAY_EVAL_ROUNDS=3 (alternating runs), QBIT_JAY_E4_ROUNDS=3 (replays per run),
#          QBIT_JAY_E4_BACKGROUND=2000|10000, QBIT_JAY_E4_COMPACT=off
# the stream and its ground truth, for review:
QBIT_JAY_E4_DUMP=/tmp/e4.json go test -tags eval -run TestE4Dump ./internal/qbit/eval/
```

Every run uses a throwaway `HOME`, `USERPROFILE`, data and agent directories and
`QBIT_JAY_NO_IMPORT=1`.

## M9: saving without duplicates (T2)

2026-12-03. Detection on save, measured on the E4 dev stream against upstream
`11521f4` and the fork before this work (`0c27fce`). Code: `internal/store/save_dedupe.go`
(rules, `QBIT_JAY_SAVE_DEDUPE`), `internal/mcp/mcp.go` (response fields),
`internal/qbit/eval/e4_run.go` (scorer). WSL Ubuntu on the Linux filesystem, Go
1.26.11, 16 CPUs; every run with a temporary `HOME`, `USERPROFILE`,
`QBIT_JAY_DATA_DIR`, `PI_CODING_AGENT_DIR` and `QBIT_JAY_NO_IMPORT=1`. **All three
trees were run from a checkout with a `.git`** (see "The +13.7 % was the harness"
below).

### Decision L7: opt-in, and no `topic_changed` (2026-12-03, after the held-out run)

The user chose «Opt-in y apuntar a candidatos» after the held-out run below (duplicates 74 -> 72 against a
target of at most 37; 11 false `topic_changed`). Done in `4b9c3ce`:

- `QBIT_JAY_SAVE_DEDUPE` defaults to **`off`** (`ENGRAM_SAVE_DEDUPE` fallback kept); only `auto` opts in, any
  other value is `off`. With the default, `mem_save` answers and stores what upstream does: the 300 saves of
  the held-out set give the same responses (random sync and judgment ids and the `review_after` clock
  aside) as upstream `11521f4` and the fork before `0c27fce`, 300 of 300, and the same rows; the dev stream
  and the held-out stream give the counters of the fork before to the digit (tables below, "Counters after L7").
  Unit proof: `TestHandleSave_DefaultIsUpstream` (default against explicit `off`, save by save, response and
  stored rows), `TestApplySaveDedupeEnv`, `TestParseSaveDedupeMode`.
- The `topic_changed` field, the `CONTENT CHANGED` text, `TopicChange` and its tests are removed, also under
  `auto`. A save with a matching `topic_key` updates in place and keeps the replaced text as a version, which
  is upstream's behaviour (`TestSaveDedupeTopicKeyUpdateIsUpstreamUnderAuto`,
  `TestHandleSave_NoTopicChangeWarning`). The rows in the "What it does" table and the tables below that
  mention the warning describe the state before this decision.
- Kept under `auto` only: the merge rules (`same_content`, `contained`, `extends`, `revises`) and the
  `overlap` / `likely_duplicate` candidate marks. **`likely_duplicate` stays**: on the held-out set 7 marks,
  all 7 on the twin and none on another memory; on the dev stream 18 marks, 16 on the same memory. It is
  precise, additive, and costs a read per candidate only when opted in; its weakness is recall (7 of the 72
  strays on the held-out set have a marked twin), which is what T4 is for. `overlap` stays because the mark
  is its threshold and the agent can read the margin.
- Consequence to know: under `auto` the 12 dev-stream `lookalike_collide` saves (a different memory saved
  under an existing `topic_key`) are no longer announced; they land on the row exactly as in upstream
  (12 wrong merges, 12 memories with their latest facts replaced, all silent), with the replaced text in the
  version history. That is upstream's behaviour and the dev-stream counters of the fork before.
- The agent contract guarantee now says the detection is opt-in; the artifact was regenerated
  (`go run ./tools/agent-contract`), the tool description and input schema are unchanged.
- The E4 evaluator follows the product default: `off` unless `QBIT_JAY_SAVE_DEDUPE=auto`
  (`scripts/qbit/e4-heldout.sh` passes `auto` and `off` explicitly; `e4-baseline.sh` now measures `off`).
  The evaluator still reads `topic_changed` from a response, so the older trees can be compared; it is 0 now.

**Counters after L7** (WSL Ubuntu on the Linux filesystem, Go 1.26.11, trees with a `.git`, 2,000 background
rows, 1 replay, `TestE4`, temporary `HOME`, `USERPROFILE`, `QBIT_JAY_DATA_DIR`, `PI_CODING_AGENT_DIR`,
`QBIT_JAY_NO_IMPORT=1`; latency is one replay and not a measurement):

| | Fork before (`0c27fce`, from above) | `4b9c3ce` default (off) | `4b9c3ce` `auto` |
| --- | --- | --- | --- |
| **Dev stream** stored rows / duplicates left | 203 / 64 | **203 / 64** | 170 / 31 |
| wrong merges / memories with latest facts lost | 12 / 12 | **12 / 12** | 12 / 12, all silent now |
| candidate recall / precision | 56/64 / 69/214 | **56/64 / 69/214** | 25/31 / 29/127 |
| merged saves / `likely_duplicate` (same / other) | 0 / 0 | 0 / 0 | 34 / 18 (16 / 2) |
| `topic_changed` | 0 | 0 | 0 (was 33) |
| **Held-out** stored rows / duplicates left | 284 / 74 | **284 / 74** | 282 / 72 |
| wrong merges / lost / silent landings | 0 / 0 / 0 | 0 / 0 / 0 | 0 / 0 / 0 |
| candidate recall / precision | 40/74 / 40/60 | **40/74 / 40/60** | 38/72 / 38/58 |
| merged saves / `likely_duplicate` (same / other) | 0 / 0 | 0 / 0 | 2 (both `revises`) / 7 (7 / 0) |
| `topic_changed` | 0 | 0 | 0 (was 11) |

The per-pair run (`scripts/qbit/e4-heldout.sh` on upstream, `0c27fce` and `4b9c3ce`, `off` and `auto`)
agrees with the table. The 12 collisions are not covered by the held-out set, as before.

### What it did before L7

| Case | Behaviour |
| --- | --- |
| Same `topic_key` as a memory of the project and scope | Updates in place, as before (L3). The replaced text is kept as a version (upstream already did that). **Removed in L7:** when the text shares under 60 % of its words with the replaced one, or the title also changed (under 60 % in common) and more than a tenth of the words changed, the response added `topic_changed {id, previous_version, overlap}` and a `CONTENT CHANGED` line |
| No matching `topic_key`, text provably the same | Merged into the memory (`merged {id, kind}`, a `Not a new memory` line): `same_content` (same words; the other title goes to the history), `contained` (all inside it), `extends` (contains it and adds: the memory takes the longer text, the earlier one goes to the history) |
| No matching `topic_key`, text repeats every number (2+ digits) of the memory's and adds one, 70 % of the words shared | `revises`: the memory takes the new text, the earlier one goes to the history; the response says how to undo it. The only merge that acts on a guess |
| Anything else (paraphrase, translation, update that does not quote the old number) | Saved as before. Candidates whose words overlap the saved text by 0.8 or more carry `likely_duplicate: true` and `overlap`, and the response says `LIKELY DUPLICATE of memory #id` |

Limits that keep it cheap and safe: same project, scope, org and type; the 30
latest memories of the type among the last 150 rows inserted; a text under 40
characters never merges; the shorter text must be at least 60 % of the longer;
two different explicit `topic_key` values never merge (keys that differ only by
`-v2`, `_v3` count as one). Words are compared, not characters: case and
punctuation do not count, a number does. Only MCP `mem_save` does any of this
(`AddObservationParams.Dedupe`); the CLI, HTTP API, imports and sync save as
upstream. `QBIT_JAY_SAVE_DEDUPE=off` saves exactly as before (below).

**Why these rules and not a similarity threshold.** I tried similarity first
and dropped it. On the dev stream, merging the top match of a save when at least
90 % of the shorter text's words are in the other and the Jaccard index is at
least 0.7 makes 4 wrong merges (one is a paraphrase whose nearest memory is a
lookalike; offline, over pairs of saves); lookalikes of one component differ in
a value, a subject or a cause, which is one or two words in thirty, so any
threshold that merges real paraphrases merges them too. What the rules above
share is that they are decidable from the two texts alone and lose nothing
whether they are right or wrong: containment keeps the longer text, and
`revises` and `extends` keep the replaced text in the history. None of them names
a template of the generator: they look at words, numbers and one `-vN`
convention agents use for keys. The thresholds (0.6, 0.7, 0.8, 0.9, 40
characters, 60 %) were chosen on the dev stream and are not validated anywhere
else.

### E4 dev stream (354 saves, 151 memories, 203 merges possible), 2,000 background rows

Three alternating runs of three replays each. Counters were identical in every
run.

| | Upstream `11521f4` | Fork before (`0c27fce`) | **Fork after** |
| --- | --- | --- | --- |
| Stored rows | 203 | 203 | **170** |
| **Duplicates left** | 64 (31.5 %) | 64 (31.5 %) | **31 (15.3 %)**, -51.6 % |
| left by save kind | paraphrase 17, retitle 14, update 12, translate 11, edit 10 | same | paraphrase 17, translate 11, update 3 |
| left by `topic_key` behaviour | none 32, drift 16, first-only 9, late 7 | same | none 15, drift 9, first-only 3, late 4 |
| merged into the right row | exact 57, edit 25, paraphrase 24, update 17, retitle 9, translate 7 | same | exact 57, edit 35, update 26, paraphrase 24, retitle 23, translate 7 |
| Saves the response says joined a memory | 0 | 0 | 34, none onto another memory's row |
| Rows that hold two memories (wrong merges by label) | 12, all `lookalike_collide` | 12 | 12, all `lookalike_collide` (same `topic_key`: L3) |
| ... by the save that made them | 12 silent | 12 silent | **11 warned, 1 silent** |
| Saves that landed on another memory's row | 27, all silent | 27, all silent | 27: 25 warned, 2 silent |
| Memories whose latest facts are lost | 12 | 12 | **0** (12 are no longer in their row's text; all 12 are in the history of a row that was warned) |
| `topic_changed` warnings | - | - | 33, of which 8 on a row the same memory last wrote (paraphrase 3, translate 5) |
| Candidate recall (strays shown their twin) | 56 / 64 = 87.5 % | same | 25 / 31 = 80.6 % |
| Candidate precision (entries on repeat saves) | 69 / 214 = 32.2 % | same | 29 / 127 = 22.8 % |
| Candidates marked `likely_duplicate` | - | - | 18: 16 the same memory (89 %), 2 another; 12 of the 31 strays have a marked twin |
| `mem_save` p50 (ms) | 15.50 (15.47-15.85) | 15.87 (15.70-16.59) | 16.31 (16.25-16.37) |
| `mem_save` p95 (ms) | 21.35 (20.75-21.60) | 21.14 (20.99-22.94) | 21.93 (21.79-22.67) |

At 10,000 background rows (two runs of three replays): duplicates left 64 / 64 /
31; p50 27.38 (27.34-27.43) / 25.47 (24.83-26.11) / 26.96 (26.89-27.04); p95
39.75 (38.88-40.62) / 37.01 (34.81-39.21) / 39.03 (38.68-39.39).

**Reading.**

- **S3, duplicates: met on the dev stream**: 31 left, at most 32 was the target
  (-51.6 % against Engram's 64). What is left is what cannot be decided from the
  two texts: 17 paraphrases, 11 translations and 3 updates that do not quote the
  old value. Their twin is among the candidates for 25 of the 31, and 12 of
  those come marked.
- **Wrong merges: 12 by label, 11 of them announced, 1 not.** All 12 are the
  `topic_key` collisions of lookalikes, which L3 keeps as an update in place
  with the previous version saved and a warning. No merge without a matching key
  was wrong (34 merged saves, none onto another memory's row; checked save by
  save with `TestE4Trace`). The "0 wrong merges" of the original acceptance is
  therefore not met literally: it holds for every save that is not a same-key
  collision, and for the collisions it holds as "preserved and warned" except
  one. The one silent first landing is a lookalike that shares 80 % of the shorter
  text's words with the memory whose key it reuses; a second silent landing is the next save of the first memory onto that row.
  I did not raise the threshold to catch them: in E4 runs with the content
  threshold at 0.9 every landing is warned but 33 saves of the same memory are
  warned too (about half of the legitimate changes on a key), at 0.7 it is 12 and 3 landings stay silent.
- **No data lost: 0 memories** whose latest facts exist nowhere (12 before),
  counting the history of a warned row as stored. Without the warning the same
  versions are still in the history (upstream always kept them); the scorer only
  credits what the agent was told.
- **False warnings: 8** of the 33, five of them translations saved under the
  same key (they share no words, only numbers and paths) and three paraphrases.
  The denominator (legitimate changes of text on a key) is about 60 in an offline
  simulation of the dev stream, not counted by the scorer.
- Recall and precision of candidates are lower than before because the easy
  repeats no longer reach the candidate search; the marked ones are 89 % right.
- **`mem_save` latency.** E4 at 2,000 rows: p50 +2.8 %, p95 +3.7 % over the fork
  before (0.44 and 0.79 ms); the p95 ranges overlap (the fork before ranged
  20.99 to 22.94). At 10,000 rows p50 +5.9 %, p95 +5.5 %, again inside the range
  of the fork before (34.81 to 39.21) and equal to upstream. The first version
  of the lookup cost +6.8 % p95: it read up to 2,000 rows through the scope
  index (almost every row has the same scope) and parsed numbers for each; the
  CPU profile (`go test -cpuprofile`) had the row scan and the number parsing at
  the top of the added cost. It now stays on the type index, reads at most 30 rows from the last 150 and
  parses the saved text's numbers once.

### M11 gate, `mem_save` p95 at 10,000 memories against Engram

The M11 procedure (`scripts/qbit/m11-profile.sh`, flat corpus, MCP handler, fork
compacted, 230 saves per round), six interleaved rounds, the median of the
rounds with the lowest and highest in brackets; the store used the product
default (`QBIT_JAY_SAVE_DEDUPE=auto`) in the fork after. All trees with a `.git`.

| | Fork after | Fork before | Upstream |
| --- | --- | --- | --- |
| MCP `mem_save` p95 (ms) | 81.94 (76.83-100.33) | 86.54 (80.02-122.52) | 101.32 (92.14-120.96) |
| against Engram | **-19.1 %** | -14.6 % | |
| MCP `mem_save` p50 (ms) | 53.97 (51.56-58.36) | 54.71 (53.24-61.30) | 66.06 (63.34-70.07) |
| against Engram | -18.3 % | -17.2 % | |
| store `mem_save` p50 / p95 (ms) | 2.18 / 9.75 | 1.82 / 9.59 | 2.05 / 8.66 |

The gate (at least 15 % below Engram) is met by the fork after (-19.1 %, 6
rounds). The fork before is at -14.6 % in the same session, which shows how thin
that margin is and how noisy the upstream rounds are (92 to 121 ms); the
difference between the two forks (-5.3 % p95, -1.3 % p50) is inside the spread,
so the gate does not show an improvement from this work and it does not show a
loss. What the save costs is visible at the store level: p50 +0.36 ms (+19.6 %),
p95 +1.6 %; through MCP it is lost in the 50 ms of the candidate search.

### The +13.7 % was the harness

E4 showed the fork's `mem_save` 13.7 % slower than upstream (p95, 2,000 rows).
Profiling both trees (CPU, eight replays each): the candidate search, the insert
and the SQLite time are equal (`FindCandidates` 17.5 s against 17.2 s,
`AddObservation` 9.3 against 9.1); the handler's extra 2.0 s is project detection
(`prepareWriteProject`, `InspectProject`), 1.5 s of it in
`detectFromGitBinding` running `git rev-parse` as a subprocess on every save.
`scripts/qbit/e4-baseline.sh` (and `m11-profile.sh`) measure the fork from a
git-free copy, where detection falls back to that path, and upstream from a
real clone. With a `.git` in the three trees: fork before p95 21.66 against
upstream 21.19 ms (+2.2 %), p50 +1.9 %. **There is no regression to fix in the
save path.** The earlier M11 gate figures were measured with the same handicap on
the fork. Not changed: the scripts are outside what this task may edit, and a
cache in `internal/project` is not a cheap change to project identity.

### `QBIT_JAY_SAVE_DEDUPE=off`

The dev stream with `off` gives the counters of the fork before, to the digit:
203 rows, 64 left, 12 wrong merges, 12 memories lost, recall 56 / 64, precision
69 / 214, no new field in any response (`TestHandleSave_OffAddsNothing`,
`TestHandleSave_OffDoesNotMarkCandidates`). E1 and E2 (`TestEval`, sizes 1,000 and
10,000), fork after against fork before: **IDENTICAL**. That is true by
construction too: the loaders save through `AddObservation` without `Dedupe`.

### Checks

`go build ./...`, `go vet ./...` and `go vet -tags eval ./internal/qbit/...`:
clean. `go test ./internal/store -timeout 1500s`: one failure,
`TestStartupCancellationOwnedLockEOF`, which fails identically on `0c27fce`
(72 s). `./internal/mcp`, `./internal/server`, `./internal/qbit/...`: pass;
`./cmd/...`: six failures (`TestDoctor*`, `TestHostBindingDataDirHonorsEnvOverride`,
`TestClaudeSessionContext*`), the same six on `0c27fce` in this environment.
Deadcode ratchet: no newly unreachable functions. `golangci-lint` on the lines of
this work (`--new-from-patch`, tags `eval`): 0 issues.

### Not verified

- **Held-out set (S4): not run.** `testdata/e4_heldout.json` is empty and was not
  read; the held-out worker has not delivered. Every threshold above was set on
  the dev stream. S4 stays open: until a held-out run exists the figures say
  how the rules behave on the generator's templates, not on independently
  written saves.
- `revises` is the rule most likely to be wrong in use (a memory about another
  client that quotes this one's number and adds its own would merge); the
  replaced text is always in the history and the response says how to undo it.
  Single-digit numbers are not counted, to keep it away from "3 retries".
- Saves further apart than the lookup (30 memories of the type among the last 150
  inserted) are not found; repeats saved days apart in a busy database are saved
  as before.
- `topic_changed` misses 1 of 12 collisions on their first save and warns
  needlessly on translations saved under the same key (5 of 8 false warnings).
- Not simulated: several agents saving at once, saves across `org` values, the
  stdio transport, `mem_judge` (the harness reads candidates, never judges them).
- The store-level cost was measured at 10,000 memories, not at 100,000.
- Latency: one machine, E4 three runs (two at 10,000 rows), M11 six rounds.
- Windows: not run (WSL only).

### Reproduce

```sh
# trees: upstream clone at 11521f4, the fork before (git archive 0c27fce) and the fork
# after, each with a .git and the current internal/qbit/eval/e4*.go (upstream: module
# path rewritten, as e4-baseline.sh does); then, per round, in each tree:
HOME=$T QBIT_JAY_DATA_DIR=$T/data PI_CODING_AGENT_DIR=$T/pi QBIT_JAY_NO_IMPORT=1 \
  QBIT_JAY_E4=1 QBIT_JAY_E4_ROUNDS=3 QBIT_JAY_E4_BACKGROUND=2000 QBIT_JAY_E4_JSON=out.json \
  go test -tags eval -count=1 ./internal/qbit/eval/ -run 'TestE4$' -v
# QBIT_JAY_SAVE_DEDUPE=off for the switch; QBIT_JAY_E4_TRACE=<file> go test -tags eval -run TestE4Trace
# dumps what every save did. M11: scripts/qbit/m11-profile.sh (fork-pre = QBIT_JAY_PRE_SRC
# at 0c27fce), with the fixes it needs today: a .git in the fork copies; in the upstream
# copy the m41* files removed and the SearchExpand lines of load.go deleted; the
# compaction (QBIT_JAY_M11_COMPACT=1) only for the fork trees; fork-pre reads db/fork.
```

## M9 held-out (S4)

2026-12-03. The independently authored held-out set (`internal/qbit/eval/testdata/e4_heldout.json`,
150 pairs: 60 same, 30 update, 60 different; fingerprint `60fe3b8a095e...`, unchanged) replayed through
MCP `mem_save` on upstream `11521f4`, the fork before M9 (`0c27fce`) and the fork after (`9c5f289`),
with `QBIT_JAY_SAVE_DEDUPE=auto`, and `off` on the fork after. Measurement only: no product code,
threshold, rule or pair was changed. This section supersedes the "no held-out numbers exist yet" lines of
the E4 and M9 sections above, which are left as written.

**How.** `scripts/qbit/e4-heldout.sh` (a clone with a `.git` for every tree, the E4 files of the fork copied
in, the module path rewritten for upstream, a throwaway `HOME`, `USERPROFILE`, `QBIT_JAY_DATA_DIR`,
`PI_CODING_AGENT_DIR` and `QBIT_JAY_NO_IMPORT=1`, no `git init`), the per-pair report `TestE4HeldoutPairs`
(`internal/qbit/eval/e4_heldout_report_test.go`) and `scripts/qbit/e4-heldout-report.py`. Same replay and
scorer as the dev stream (`replayE4`, `ScoreE4`); the per-pair figures are checked to add up to `ScoreE4`'s
totals on every run. Order of the loader: the 150 first saves in file order, then the 150 second saves.
2,000 unrelated background rows; FTS5 compacted where the tree can. Two small changes in the evaluator
(`e4_run.go`): the replay creates a session for every project of the stream (the held-out projects are not
the dev stream's five and the handler refused them: 248 of 300 saves failed on the first try, in all three
trees), and the response text and the merge rule are kept per save. **Windows native, Go 1.27.4**
(`GOTOOLCHAIN=local`), not WSL: outcome counters do not depend on the platform, and the dev stream
reproduces here to the digit (31 left, 12 collisions, 0 lost, 33 warnings of which 8 false, recall 25/31,
precision 29/127). **Latency was not measured** (Windows, p50 about 195 ms per save, not comparable with the
WSL tables). The outcome files of the three trees and of `off` were identical across two separate runs.

### Duplicates left (target: at least 50 % fewer than upstream, i.e. at most 37 of 74)

| Pairs (possible merges) | Upstream | Fork before | Fork after (auto) | Fork after, off | After against upstream |
| --- | --- | --- | --- | --- | --- |
| **same + update (90)** | **74** | 74 | **72** | 74 | **-2.7 %** |
| same (60) | 53 | 53 | 53 | 53 | 0 % |
| update (30) | 21 | 21 | 19 | 21 | -9.5 % |
| different (60, nothing to merge) | 0 | 0 | 0 | 0 | |
| sub-kind translation (11) | 11 | 11 | 11 | 11 | 0 % |
| sub-kind retitle (1) | 1 | 1 | 1 | 1 | 0 % |
| sub-kind paraphrase (48) | 41 | 41 | 41 | 41 | 0 % |
| sub-kind update (30) | 21 | 21 | 19 | 21 | -9.5 % |
| no `topic_key` on either save (62) | 62 | 62 | 60 | 62 | -3.2 % |
| a `topic_key` on at least one save (28) | 12 | 12 | 12 | 12 | 0 % |
| ... the same key on both saves (16: 7 same, 9 update) | 0 | 0 | 0 | 0 | |
| ... another key on each save (4), key on the first save only (2), on the second only (6); all `same` | 4 / 2 / 6 | same | same | same | 0 % |

The sub-kinds of `same` are my reading of the pinned pairs, not a field of the fixture: translation is the
author's own list (README, Authorship: 11 pairs), retitle is a body sharing at least 0.7 of its words
(Jaccard; only 1 pair does: the "retitles" of the author are mostly paraphrases of the body too), paraphrase
is the rest. In upstream the 16 pairs with the same key on both saves are the only merges (the `topic_key`
upsert); the fork after adds 2 (`revises`): 18 of the 90 possible, where the target needs at least 53.

### Wrong merges, lost facts, warnings and candidates

| | Upstream | Fork before | Fork after (auto) | Fork after, off |
| --- | --- | --- | --- | --- |
| Stored rows | 284 | 284 | 282 | 284 |
| **Rows holding two memories (wrong merges, target 0)** | **0** | 0 | **0** | 0 |
| **Memories whose latest `keep` facts are lost (target 0)** | **0** | 0 | **0** (0 displaced from the current text) | 0 |
| Saves landing on another memory's row (silent) | 0 (0) | 0 (0) | 0 (0) | 0 (0) |
| `topic_changed` warnings, right / **false** | 0 / 0 | 0 / 0 | 0 / **11** | 0 / 0 |
| Saves that joined a memory (`merged`) | 0 | 0 | 2, both `revises`, both right | 0 |
| `likely_duplicate` marks, same memory / other | - | - | 7 / 0 | - |
| Candidate recall (strays shown their twin) | 40 / 74 = 54.1 % | same | 38 / 72 = 52.8 % | same |
| Candidate precision (entries on repeat saves) | 40 / 60 = 66.7 % | same | 38 / 58 = 65.5 % | same |
| Candidates on first saves (lookalike of the family / other) | 59 (41 / 18) | same | same | same |

- **Different pairs (60): 0 wrong merges in every tree.** By sub-kind: 48 lookalikes, 5 with a different
  `topic_key` on each save (h104, h111, h116, h121, h140), 3 personal (h131-h133), 4 cross-project title
  twins (h134-h137): all stayed two rows, none was `merged`, none had `topic_changed`, none had a
  `likely_duplicate` mark.
- **False `topic_changed`: 11, all on a save under the same key** (h002, h019, h029, h036, h041, h050,
  paraphrases; h064, h067, h070, h077, h079, updates): 6 of the 7 same-key `same` pairs and 5 of the 9
  same-key `update` pairs. "False" is the dev scorer's definition (the save landed on a row the same memory
  wrote); for the 5 updates the text did change by design, so the warning is true to what happened and false
  only against the label. No warning was right, because the set has no different pair that reuses a key: the
  dev stream's 12 collisions have no counterpart here, so that case is **not tested** by this set.
- `likely_duplicate`: 7 marks, all on the twin (h004, h006, h028, h040 same; h065, h068, h082 update), none on
  another memory; 7 of the 72 strays have a marked twin.
- The fork after with `off` equals the fork before on all 150 pairs (rows, counters, candidates, merges), and
  the fork before equals upstream on all 150: M1, M11 and M4.1 changed nothing of what `mem_save` stores here.

### Rules that fired (fork after)

| Rule | right (same / update pair) | wrong (different pair) |
| --- | --- | --- |
| `same_content` | 0 | 0 |
| `contained` | 0 | 0 |
| `extends` | 0 | 0 |
| `revises` | 2 (h063, h071) | 0 |
| `topic_changed` | 11, all false by the label (above) | 0 |

`revises` fired twice and was right both times: h063 (refund window of 30 days saved again as 60 days, "was
30") and h071 (SMS cap of 160 characters saved again with 320). The replaced text is in the history and the
`keep` facts of the second save survive. It did not fire on any different pair; with 2 firings the set says
little about how often it is wrong, and it is 2 of the 90 possible merges. The three rules that lose nothing
by construction never fired: the held-out repeats rewrite the body instead of repeating it (share of the
shorter text's words found in the longer one, median 0.58 for `same` and 0.61 for `update`; at least 0.9 in
1 of 60 and in 0 of 30). The nearest case, h004 (the same two sentences with "We" added in the second), is not
merged and its twin is marked `likely_duplicate`.

### Pairs where the fork after does worse than upstream

**None.** On all 150 pairs the fork after has no more duplicates, wrong merges, lost facts, displaced facts
or silent landings than upstream. The only differences are the 2 `revises` merges (fewer duplicates), the 11
warnings and the 7 marks above. The five pairs asked for:

| Pair | Relation | What each tree did | Rule that fired |
| --- | --- | --- | --- |
| h097 (es, api-gateway) | different: `/exports` timeout of 30 s / the gateway does not retry POST (its text names the exports endpoint) | two rows in all trees; the candidates of the second save were three other gateway memories (overlap 0.13 to 0.25), not the first | none |
| h121 (en, api-gateway) | different, keys `gateway/cache-catalog` and `gateway/cache-auth` | two rows in all trees; the first is a candidate, overlap 0.36, not marked | none (two different keys never merge) |
| h104 (es, auth-service) | different, keys `auth/session-absolute` and `auth/session-idle` | two rows in all trees; the first is a candidate, overlap 0.32, not marked | none |
| h131 (en, cli-tools, personal) | different: ripgrep over grep / fd over find | two rows in all trees; the first is a candidate, overlap 0.47, not marked | none |
| h132 (es, tienda-web, personal) | different: `pnpm dev` on port 3000 / `pnpm test:e2e` on port 4000 | two rows in all trees; the first is a candidate, overlap 0.57, not marked | none |

### Diagnostic: nearer saves (not the pinned order)

In the loader's order each second save comes about 150 saves after its first, the edge of the fork's lookup
(the 150 latest rows inserted). To see whether that explains the result, the same pairs were replayed in blocks
of 10 (the firsts of 10 pairs, then their seconds; `QBIT_JAY_E4_HELDOUT_BLOCK=10`; upstream and fork after):
the same outcome (74 and 72 left, 0 wrong, 0 lost, 11 warnings, 2 `revises`). The distance is not what limits
the result; the texts are.

### S3 against the held-out set

| Target | Held-out result | Verdict |
| --- | --- | --- |
| At least 50 % fewer duplicates than Engram | 74 -> 72 (-2.7 %); needs at most 37 | **Not met** (dev stream: met, -51.6 %) |
| 0 wrong merges | 0 rows holding two memories, 0 silent landings, 60 different pairs, 0 in every tree | **Met**; the set has no different pair under a shared key, so the dev stream's 12 collisions are not covered |
| 0 memories whose latest facts are lost | 0 (0 displaced) | **Met** |
| False `topic_changed` | 11 (6 of 7 same-key `same` pairs, 5 of 9 same-key `update` pairs) | reported, no target |
| Pairs worse than upstream | 0 | none |

Reading: the rules set on the dev stream are safe on independently written pairs (nothing merged wrongly,
nothing lost, the five pairs above behave) but they remove almost nothing from them: translations and
paraphrases (52 of the 72 left) leave the same duplicates as upstream, and what reaches the agent is the
candidate list (recall 52.8 %) with 7 marks. The 51.6 % of the dev stream comes from repeats that copy the old
text or quote its numbers, which is what the generator writes and the held-out author did not. Nothing was
tuned on this set (rule 6 of its README); a different mechanism for paraphrases and translations, or a lower
target, is the user's decision.

### Not verified (held-out)

- Latency (not measured on Windows). The 150 pairs are one set written by one model family (the README says so):
  they bound, and do not replace, the real distribution of agent saves.
- Different pairs that reuse a `topic_key` (the dev `lookalike_collide`), saves further apart than the lookup
  in a busy database, several agents at once, `mem_judge`.
- The sub-kinds retitle and paraphrase are my reading (Jaccard 0.7).

### Reproduce

```sh
# a repository holding 11521f4, 0c27fce and the fork after; the trees are cloned (with a .git) under <work>
bash scripts/qbit/e4-heldout.sh <repo> 11521f4 0c27fce <fork-after-ref> <fork-checkout> <work>
python3 scripts/qbit/e4-heldout-report.py <work>/out --verbatim h097,h121,h104,h131,h132
# diagnostic order: QBIT_JAY_E4_HELDOUT_BLOCK=10 QBIT_JAY_E4_HELDOUT_RUNS="up post" bash scripts/qbit/e4-heldout.sh ...
```

## M9 fix (L9): a merge never loses a byte

2026-12-03. The independent verifier and the native review found data loss under `QBIT_JAY_SAVE_DEDUPE=auto`
(the default, `off`, was clean). Every defect was written as a failing test first (`000739f`), then fixed
(`11a1a13`). Dev stream and held-out set re-run in WSL (Linux fs, clones with their own `.git`, temporary
`HOME`, `USERPROFILE`, `QBIT_JAY_DATA_DIR`, `PI_CODING_AGENT_DIR`, `QBIT_JAY_NO_IMPORT=1`), 2,000 background
rows, one round; latency not re-measured.

**What was wrong and what changed.**

| Defect | Cause | Fix |
|---|---|---|
| D1 (high) `a == b` / `a != b`, `> 5` / `< 5`, a check mark / a cross, `C++` / `C#`, `-5` / `5`, CJK with `。` merged, and with equal titles the new text was dropped | equality and containment ran on a text with punctuation, symbols and signs stripped | equality and continuation are decided on the text with whitespace collapsed and nothing else; **case is not ignored** either ("US" and "us", "A" and "a" can differ in meaning, and the cost is only a missed merge); a repeat that differs by a byte or a title keeps this save's title and text in the history; upstream's own window rule (same title, hash that lowercases) also keeps the new bytes in the history under `auto` |
| D2 (medium) "Never deploy on friday unless..." -> "Deploy on friday unless..." was dropped as `contained` | a shorter text found inside a memory was treated as a repeat | `contained` removed: only `same_content` and `extends` remain, and `extends` needs the new text to **start with** the old one and go on after a space or sentence stop (a negation in front, `C` -> `C++`, `5` -> `5%`, `5` -> `5.5` do not extend). Safe option: a repeat missed is a duplicate, a statement dropped is lost knowledge |
| D3 `revises` merged "region eu" with "region us ... 12 replicas" and two different nightly jobs | number heuristic that replaces text on a guess | `revises` removed (it fired twice on the held-out set, rightly, and wrongly on the verifier's cases); such saves are stored and their candidates keep `overlap` and `likely_duplicate` |
| D4 / R1 / R3 a keyed save merged into a keyless memory did not attach its `topic_key` | the update did not touch the key | the key is attached when the memory has none (so the next save under it updates in place); two explicit keys never merge, a `-v2` one included (the family rule is gone, it dropped the new key) |
| R4 an error of the duplicate lookup failed the whole save | `return err` | the save degrades to a plain insert; one log line per run, no query and no text |
| R3 (sync) a merge's sync mutation | not proved | `TestSaveDedupeMergeEnqueuesTheSameSyncMutation`: after every merge the last `observation` upsert of the memory equals the row (content, title, `duplicate_count`, `revision_count`, `topic_key`), one mutation per save, as the normal path; no code change needed |
| R3-001 `on`, `true`, `1`, `yes` silently meant off | only `auto` opted in | they mean `auto` (the user typed an explicit yes; the feature only adds fields and stays opt-in), `off`, `false`, `0`, `no` and empty mean off, any other value is off and prints one warning on stderr |
| scripts | `e4-heldout.sh` exited 1 on success; the report and DOCS still said `topic_changed` | `exit 0`; labels say the topic-change warning was removed in L7 |

"No byte of either text is lost" is checked by `TestSaveDedupeNeverLosesABytePropertyStyle`: 600 seeded
pairs built from 11 base texts by 14 mutations (operator swaps, signs, symbols, case, spacing, negation
in front, a note at the end, a cut-off front, CJK stops, `++`), with and without titles and keys; after
the second save both texts, byte for byte, are the content of a live row or of a version, a merge happened
only when the new text equals the old up to whitespace or starts with it, and a keyed merge left its key on
the memory. At least 20 of the 600 pairs must merge so that the test cannot pass by never merging.

**Results (the L8 counters are in the E4 section above).**

| Stream | Counter | Baseline (upstream = fork before) | Default (`off`) | `auto` before the fix (L8) | `auto` after the fix |
|---|---|---|---|---|---|
| dev (354 saves, 203 possible merges) | duplicates left | 64 | **64** | 31 | **43** (-32.8 %) |
| dev | rows holding two memories | 12 (`lookalike_collide`) | 12 | 12 | 12, all `lookalike_collide` (the same `topic_key` overwrites as upstream; **0 from a merge rule**) |
| dev | memories whose latest facts are lost | 12 | 12 | 0 (kept in the history of a warned row; the warning is gone since L7) | 12 (the same `topic_key` overwrites as upstream, old text in the version history) |
| dev | saves that landed on another memory's row | 27 | 27 | | 27 (identical: no rule added one) |
| dev | merges by rule | 0 | 0 | 34 (four rules) | **21: 13 `same_content`, 8 `extends`** |
| dev | `likely_duplicate` marks | 0 | 0 | 18 | 30 (28 on the same memory, 2 on another) |
| dev | candidate recall / precision | 56/64, 69/214 | 56/64, 69/214 | | 37/43, 45/162 |
| held-out (150 pairs) | duplicates left | 74 | **74** | 72 | **74** (0 % fewer; target at most 37: **not met**, as before) |
| held-out | wrong merges / lost facts / foreign landings | 0 / 0 / 0 | 0 / 0 / 0 | 0 / 0 / 0 | **0 / 0 / 0** |
| held-out | merges by rule | 0 | 0 | 2 (`revises`) | **0** |
| held-out | `likely_duplicate` marks | 0 | 0 | 7 | 8 (all on the twin) |
| held-out | candidate recall / precision | 40/74, 40/60 | 40/74, 40/60 | | 40/74, 40/60 |

Default equals the fork before and upstream: `TestE4` with the default gives the L8 counters to the digit
on both streams (dev 203 rows, 64 left, 12 wrong, 12 lost, recall 56/64, precision 69/214; held-out 284
rows, 74 left, 0 wrong, 40/74, 40/60), and `e4-heldout.sh` over the pinned pairs (upstream `11521f4`, fork
before `0c27fce`, the fix `82f60fe`, `auto` and `off`) reports no pair where `off` differs from the fork
before or the fork before from upstream. With `auto` the held-out totals are the same as without it except
for the 8 marks. **So S3 is not met by saving alone and 50 % fewer duplicates than Engram is only reached
on the dev stream's repeats that copy the old text, at -32.8 % now; the held-out result stays 0 %.** The
rules are safe, not effective: the next step is T4 (show the agent its twin).

### Not verified (fix)

- Latency: not re-measured after the fix (the lookup does less work, but the window rule now reads the
  stored content of a repeat under `auto`; one primary-key read).
- The property test is seeded and finite (600 pairs); it is not a proof.
- Dev-stream counters of the fork before are the L8 ones; this run reproduced them with the default.

## M9 T4: candidate recall, the twin memory shown on save

2026-12-03, WSL2 Ubuntu (ext4, 16 threads, `go1.26.11`, `GOTOOLCHAIN=local`), clones with their own `.git`,
temporary `HOME`, `USERPROFILE`, `QBIT_JAY_DATA_DIR`, `PI_CODING_AGENT_DIR`, `QBIT_JAY_NO_IMPORT=1`. Decision L10:
mem_save shows the agent the memory a save probably repeats. Nothing is merged and no memory is written
differently; only `candidates[]` and its marks change, additively (tool description and input schema unchanged,
`docs/contracts/agent-contract-v1.json` regenerated for the new guarantee).

### What it does

`FindTwins` (`internal/store/save_twins.go`) runs after the title candidates of `FindCandidates` and adds up to two
memories of the same project and scope that **say what the save says**: the words of each text without function
words, stemmed (`queryexpand.Words`, new, built on the M4.1 stemmer and function-word list), where an English word
counts as present in a Spanish text, and the other way round, when the **M4.1 vocabulary** (untouched, its hash is
still pinned) pairs them; a word that is not made of letters only (a number, a path, an identifier) weighs double.
Similarity is the Dice coefficient of the two weighted word sets. A memory is offered from 0.4 and a candidate is
marked `likely_duplicate` from 0.7 (the title candidates too); marked ones go first, so `judgment_id` names the likely
twin. Each added candidate has `similarity`, `found_by: "content"` and a pending relation like the others. It compares
with the **latest 500 rows** of the project and scope; an older twin is still found by the title lookup when the titles
share words. Default: on (`QBIT_JAY_SAVE_DEDUPE` unset or `candidates`); `off` is upstream byte for byte; `auto` is
`candidates` plus the opt-in merges.

### Ideas evaluated (dev stream only; the numbers that decided)

| Idea | Result | Verdict |
| --- | --- | --- |
| Second full-text query by the content words of the save, ordered by bm25 | 4.6 ms (3 terms) to 10 ms (10 terms) a save at 2,000 rows; 2.2 ms without the rank and over the last 2,000 ids; **at 10,000 memories mem_save p50 95.8 against 72.9 ms** (3 rounds, p95 148.9 against 115.4). The title query is already 83 % of mem_save there (M11, "FindCandidates cost"); a second one costs as much | rejected: speed |
| Read the latest 500 rows through `database/sql` and score them in Go | the driver costs about 25 microseconds a row: 8 ms for 500 rows, more than the whole comparison. With one aggregate query per save and the words cached: 1.4 ms and +3 % p95 | replaced |
| **Keep the words of the latest rows in memory; read only the rows added since the last save** | 1.0 ms a call on a 500-row window (store benchmark, 690 allocations), 55 ms the first call of a process, about 9 MB a window | **kept** |
| Title search only (today) | recall 87.5 % dev, 54.1 % held-out | baseline |
| Drop function words, stem, English/Spanish pairs | median overlap of a twin with its original on the dev stream: retitle 0.92, edit 0.94, paraphrase 0.74, update 0.73, **translation 0.45 (min 0.23)**; the best distractor of the same project and scope has a median of 0.34 | kept; translations are the weak spot |
| Dice, containment of the smaller text, the lower of the two sides | at 0.5: twins found 133 / 136 / 132 of 146, saves with a distractor above 41 / 45 / 35 of 145 | Dice |
| Identifiers (numbers, paths) weigh 1 / 2 / 3 | at 0.5: 133 / 135 / 136 found, 41 / 33 / 29 distractors above; at 0.6: 125 / 125 / 127, 15 / 13 / 13 | 2 |
| Offer from 0.4 / 0.5 / 0.6 | dev recall 60 / 58 / 57 of 64 | 0.4 |
| Mark from 0.6 / 0.7 / 0.8 | marks 68 / 54 / 34, on the twin 63 / 52 / 34, strays with a marked twin 52 / 45 / 32 | 0.7 |
| Cap on added candidates | 2 added, at most 4 tried (a pair may have a relation already) | 2 |
| Rank by overlap | the added candidates are ordered by similarity and the marked ones go first | kept |

### Results: recall, precision, marks (E4, 2,000 background rows, git trees)

Counters are identical in every run (3 runs x 3 replays); `off` equals upstream `11521f4` to the digit.

| Stream | Counter | Engram = `off` | `candidates` (default) | `auto` |
| --- | --- | --- | --- | --- |
| dev (354 saves, 64 strays) | **recall** (strays shown their twin) | 56/64 = 87.5 % | **60/64 = 93.8 %** | 40/43 = 93.0 % (43 strays left after the merges, as in L9) |
| dev | **precision** (entries on repeat saves that are the same memory) | 69/214 = 32.2 % | **74/228 = 32.5 %** | 48/169 = 28.4 % (L9: 45/162 = 27.8 %) |
| dev | twins marked `likely_duplicate` | 0 | **45/64 = 70.3 %** | 26/43 |
| dev | marks / on the same memory / **wrong marks** | 0 | 54 / 52 / **2** | 33 / 31 / 2 |
| dev | entries on first saves (flood), of them to lookalikes | 219, 52 | 225, 55 | 221, 52 |
| dev | saves with candidates | 200 | 202 | 182 |
| held-out (300 saves, 74 strays) | **recall** | 40/74 = 54.1 % | **68/74 = 91.9 %** | 68/74 = 91.9 % |
| held-out | **precision** | 40/60 = 66.7 % | **68/88 = 77.3 %** | 68/88 = 77.3 % |
| held-out | twins marked | 0 | **17/74 = 23.0 %** | 21/74 = 28.4 % |
| held-out | marks / on the same memory / **wrong marks** | 0 | 17 / 17 / **0** | 21 / 21 / 0 |
| held-out | entries on first saves, of them to lookalikes | 59, 41 | 61, 41 | 61, 41 |
| held-out | saves with candidates | 95 | 121 | 121 |
| both | duplicates left / wrong merges / facts lost | 64 / 12 / 12 dev, 74 / 0 / 0 held-out | the same | 43 / 12 / 12 dev, 74 / 0 / 0 held-out |

Nothing is merged by `candidates`: stored rows, wrong merges (12 on the dev stream, all `lookalike_collide`, as upstream)
and lost facts are those of Engram. **It beats Engram on E4**: recall +6.3 points (dev) and +37.8 points (held-out),
precision not worse (+0.3 and +10.6), +6 and +2 entries on first saves. The held-out file was **not** read; its counters
come from `TestE4` and `e4-baseline.sh`, which print totals only. The thresholds were set on the dev stream before any
held-out figure existed; the held-out set was then run once with the first version of this code (all three modes) and again
with the final code by the three-run baseline script (same counters), and nothing was tuned afterwards. Making `candidates`
the default was decided after that run; the algorithm was not touched.

What the held-out set still shows: 6 of 74 strays have no twin among the candidates, and 51 of the 68 shown are not marked:
the marks are conservative (0.7 of a weighted Dice) because the dev stream's 2 wrong marks are lookalike memories that share
the symptom and differ in the cause. Translations are the weak spot of the dev stream (its 4 misses are all translations).

### Speed

**M11 gate, `mem_save` p95 at 10,000 memories against Engram** (`scripts/qbit/m11-profile.sh`, flat corpus, MCP handler,
fork compacted, `.git` in every tree, 12 interleaved rounds of 200 saves; `candidates` is
`QBIT_JAY_SAVE_DEDUPE=candidates`, `off` the fork with it off, "before" the fork at `0bf8377`):

| | Upstream | Fork before | Fork `off` | Fork `candidates` |
| --- | --- | --- | --- | --- |
| p95, median of the 12 rounds (min-max) ms | 108.3 (95.4-153.1) | 92.5 (89.6-159.2) | 90.0 (84.7-119.1) | 90.6 (86.6-118.5) |
| against Engram, medians of the rounds | | -14.6 % | -16.9 % | **-16.3 %** |
| against Engram, median of the 12 per-round differences | | -8.1 % | -13.7 % | -14.3 % |
| against Engram, means | | -7.2 % | -16.7 % | -14.2 % |
| p50, median ms (against Engram) | 69.7 | 55.4 (-20.5 %) | 54.8 (-19.7 %) | 57.2 (-17.7 %) |
| store `mem_save` p50 / p95 ms | 1.84 / 8.64 | 1.84 / 9.06 | 1.83 / 8.76 | 1.91 / 9.08 |

The twin lookup costs **+2.6 % p95 and +4.0 % p50** over the same fork with it off (about 2.4 ms of 55). **The gate (at
least 15 % below Engram) is not clearly met by any column, the fork before included**: by the medians of the rounds
`candidates` is at -16.3 %, by the paired differences at -14.3 %, and the spread between rounds (upstream 95 to 153 ms) is
wider than the effect. Read it as "inside the noise of the thin margin the fork already had" (fork before -14.6 % in the M11
sections), not as a proven pass. Earlier in the same session the first versions were measured with the same procedure and
are not the product: the content full-text query (3 rounds, no compaction, +23 ms p50) and a per-save window query (12
rounds, +3.1 % p95, +2.7 % p50; that session had the fork before at -9.3 % and upstream at 96 to 185 ms, which shows how
noisy the machine was).

**E4 latency** (`e4-baseline.sh`, 2,000 background rows, 3 runs x 3 replays, medians of the per-run p50 / p95 in ms; the
fork `off` is the fork before; upstream ran in each batch, the second batch in brackets):

| Stream | Upstream | Fork `off` | Fork `candidates` | `candidates` against `off` |
| --- | --- | --- | --- | --- |
| dev p50 / p95 | 17.60 / 27.53 (16.85 / 26.49) | 17.93 / 29.95 | 18.52 / 29.98 | +3.3 % / +0.1 % |
| held-out p50 / p95 | 13.83 / 21.25 (13.87 / 22.65) | 15.03 / 26.06 | 17.12 / 30.18 | +13.9 % / +15.8 % |

At 2,000 rows a save costs 15 ms and the lookup about 2 ms of it, so the relative cost is larger than at 10,000 rows. On the
held-out stream the ranges of the per-run p95 do not overlap (29.1-30.3 against 22.6-28.0).

**E1 and E2** (`TestEval`, sizes 1,000 and 10,000, `m11-profile.sh e12`), fork after against fork before: **IDENTICAL**
(`diffe12.py`: E1 2 results, 6 rows; E2 4 results). True by construction too: the loaders save through `AddObservation`.

### What is stored, and what is kept in memory

`TestHandleSave_DefaultIsUpstream` and `TestHandleSave_Off*` keep proving that `off` is upstream. With `candidates` a save
stores the same rows as with `off` (the counters above), plus up to two pending `memory_relations` rows for the added
candidates, which is what the title candidates have always been. The window is kept per project and scope in the process
(about 9 MB for 500 memories of 100 distinct words; at most 4 windows, the least recently used is dropped). A memory edited
or deleted after its words were kept is read again before it is offered and dropped if it is gone or no longer similar
(`TestFindTwinsReadsAgainWhatItOffers`); results do not depend on what is cached
(`TestFindTwinsForAnOlderRowIgnoresNewerOnes`).

### Not verified (T4)

- **A new independent held-out set**: the parent runs it. The thresholds (0.4, 0.7, weight 2, 2 added candidates, 500 rows)
  come from the dev stream, whose twins are templated; independent paraphrases are looser (a pair of paraphrases I wrote for
  the unit tests scored 0.69 until I added two words), so expect fewer marks than on the dev stream.
- The gate above. The cost grows with the window (500 rows) and with the saves that find a twin (a pending-relation insert
  each); it does not grow with the size of the database.
- A twin older than the latest 500 rows is shown only if its title shares words with the save's.
- The first save of a process reads the window once (55 ms for 500 rows); the 9 MB was measured on synthetic text only.
- Several agents saving at once, languages other than English and Spanish, the stdio transport, and `mem_judge` on the added
  candidates (the harness never judges them).
- `auto` on the held-out set was measured once, with the first version of the cache; later versions changed no counter of
  the dev stream.
- Windows: not run (WSL only).

## M9 T4 held-out 2: the twin candidates on the new independent set, and the speed gate

2026-12-03, WSL2 Ubuntu (ext4, 16 threads, `go1.26.11`, `GOTOOLCHAIN=local`), clones with their own `.git`, temporary
`HOME`, `USERPROFILE`, `QBIT_JAY_DATA_DIR`, `PI_CODING_AGENT_DIR`, `QBIT_JAY_NO_IMPORT=1`; nothing of the real `~/.engram`,
`~/.qbit-jay` or `~/.pi` was touched and no `git init` ran in a home. Measurement only: product code, thresholds,
vocabulary and the fixture are as merged in `377a400` (fixture fingerprint `312e3d7bc3ca...`, pinned by
`e4_heldout2_test.go`). Code under test: HEAD `88ef968` (the product is `377a400`; the commits after it touch
`internal/qbit/eval` and `scripts/qbit` only). The runner needed three changes, all in the evaluator and scripts:
`TestE4HeldoutPairs` takes the fixture from `QBIT_JAY_E4_HELDOUT_FILE` (default the first set) and knows the 19
translations of the second one; `e4-heldout.sh` copies both fixtures, passes the file and has a `post-def` run;
`e4-heldout-report.py` takes `--fixture`, treats `post-def` as the fork after and prints every wrong mark and every miss.
**The evaluator reads an unset `QBIT_JAY_SAVE_DEDUPE` as `off`** (`e4SetSaveDedupe`; only `cmd/qbit-jay` makes unset mean
`candidates`), so "the default" is run as `QBIT_JAY_SAVE_DEDUPE=candidates`, which is what the product does when unset.

Set: 150 pairs, 8 projects, 60 `same` (19 translations), 30 `update`, 60 `different` (4 personal, 9 with two keys), 40 with a
`topic_key`; 2,000 background rows, git trees, the MCP `mem_save` handler. Three trees: upstream Engram `11521f4`
(E4 files copied in, module path adapted), HEAD with `QBIT_JAY_SAVE_DEDUPE=off`, HEAD with `candidates`. Run twice from
scratch (`ho2c`, `ho2d`): outcomes (rows, candidates, marks, counters) identical.

### Candidate recall, precision and marks (E4, 300 saves)

| Counter | Engram | HEAD `off` | HEAD default (`candidates`) |
| --- | --- | --- | --- |
| **recall** (strays shown their twin), all | 35/69 = 50.7 % | 35/69 | **64/69 = 92.8 %** |
| **precision** (entries on repeat saves that are the same memory), all | 35/49 = 71.4 % | 35/49 | **64/78 = 82.1 %** |
| twins marked `likely_duplicate` | 0 | 0 | 10/69 = 14.5 % |
| marks / on the same memory / **wrong marks** | 0 | 0 | 10 / 10 / **0** |
| entries on first saves (to lookalikes / to others) | 106 (40 / 66) | 106 (40 / 66) | 107 (40 / 67): **+1** |
| duplicates left / wrong merges / memories with lost facts | 69 / 0 / 0 | 69 / 0 / 0 | 69 / 0 / 0 |
| rows holding two memories, silent landings on another memory's row | 0, 0 | 0, 0 | 0, 0 |
| merges, `topic_changed` | 0, 0 | 0, 0 | 0, 0 |

`off` equals Engram: per pair, row ids, candidates, marks, merges and every counter are identical, and the 300 responses
are equal once the random `sync_id`, `judgment_id` and `review_after` are masked (0 of 300 differ; with `candidates` 137 differ,
the added entries and marks).

By group and sub-kind (recall = strays shown their twin / strays; precision = same-memory entries / entries on the repeat save;
Engram -> HEAD default; `off` equals Engram in every row):

| Group | Pairs | Strays | Recall | Precision | Marks (right / wrong) |
| --- | --- | --- | --- | --- | --- |
| same | 60 | 50 | 16/50 -> **45/50** | 16/29 -> 45/58 | 10 / 0 |
| update | 30 | 19 | 19/19 -> 19/19 | 19/20 -> 19/20 | 0 / 0 |
| different | 60 | 0 | - | - | 0 / 0 |
| translation | 19 | 19 | 8/19 -> **14/19** | 8/14 -> 14/20 | 0 / 0 |
| paraphrase | 40 | 30 | 7/30 -> **30/30** | 7/14 -> 30/37 | 9 / 0 |
| retitle (small edit) | 1 | 1 | 1/1 -> 1/1 | 1/1 -> 1/1 | 1 / 0 |
| lookalike / two keys / personal (different) | 47 / 9 / 4 | 0 | - | - | 0 / 0 |
| same+update, no `topic_key` | 59 | 59 | 32/59 -> **54/59** | 32/43 -> 54/65 | 9 / 0 |
| same+update, a key on at least one save | 31 | 10 | 3/10 -> **10/10** | 3/6 -> 10/13 | 1 / 0 |
| same, other key / key on the first save only / key on the second only | 3 / 6 / 1 | 3 / 6 / 1 | 2/3 -> 3/3; 1/6 -> 6/6; 0/1 -> 1/1 | 2/4 -> 3/5; 1/2 -> 6/7; - -> 1/1 | 0 / 0; 0 / 0; 1 / 0 |
| same / update with the same key (they upsert) | 10 / 11 | 0 / 0 | - | - | 0 / 0 |

Duplicates left are 69 in all three trees (same 50, update 19; translation 19, paraphrase 30, retitle 1): nothing merges, so
this set cannot show fewer duplicates by itself; the gain is in what the agent is shown.

**Wrong `likely_duplicate` marks: none** (0 of 10; the 60 different pairs, among them the 4 personal, the 9 with two keys and the
near-titled `g124`, `g135`, `g143`, received no mark on any save).

**Every translation miss, verbatim** (the second save did not list its twin; 5 of 19, all `same` / translation, none with a key;
there are no misses of any other kind). Texts as in the fixture:

- **g027** (es to en, `app-fitrun`) first: title `Semáforo de la tarjeta de ritmo`, content `La tarjeta de ritmo se pone en rojo si el ritmo es más de 20 s/km más lento que el objetivo, en ámbar entre 10 y 20.` Second: title `Pace card colours`, content `The pace card turns red when pace is more than 20 s/km slower than the target, amber between 10 and 20.` Response: no `candidates` at all.
- **g030** (en to es, `game-arena`) first: title `Rubber-banding came from clock drift`, content `Clients showed rubber-banding because the server timestamp was taken after physics instead of at packet receive. Moved the timestamp to receive time.` Second: title `Tirones de posición: deriva de reloj en servidor`, content `Los clientes veían tirones porque la marca de tiempo del servidor se tomaba después de la física y no al recibir el paquete. Ahora se toma en el momento de recepción.` Response: one candidate, an unrelated memory (`Semilla del mapa generada en el servidor`, similarity 0.13, from the title lookup), not the twin.
- **g050** (es to en, `iac-terraform`) first: title `Evitar count para recursos con identidad`, content `Para recursos que tienen identidad usamos for_each con una clave estable; con count, borrar el segundo elemento recreaba el tercero.` Second: title `for_each en vez de count`, content `With count, removing the second item recreated the third. Use for_each with a stable key whenever the resource has an identity.` Response: no `candidates`.
- **g058** (es to en, `pay-fx`) first: title `El tipo de cambio se congela al crear la orden`, content `La tasa MXN/USD se fija cuando se crea la orden y se guarda con la orden; el cliente paga ese monto aunque la tasa cambie antes del cobro. Caduca a los 15 minutos.` Second: title `Locked FX rate on order creation`, content `The MXN/USD rate is fixed when the order is created and stored with it; the customer pays that amount even if the rate moves before capture. It expires after 15 minutes.` Response: no `candidates`.
- **g059** (es to en, `pay-fx`) first: title `Redondeo bancario solo en comisiones`, content `Las comisiones se calculan con redondeo half-even a la unidad menor; los importes del cliente se redondean hacia arriba. Así la suma de comisiones no sesga al alza.` Second: title `Fee rounding vs customer amounts`, content `Fees use half-even rounding to the minor unit, while customer amounts are rounded up, so the sum of fees does not drift upward.` Response: no `candidates`.

The 14 translations found are shown, none is marked (no translation reaches 0.7). Engram found 8 of them by title words.

Reading: on pairs written without sight of the code, recall goes from 50.7 % to 92.8 % (first held-out set 54.1 % to 91.9 %), the
paraphrases are all shown (30/30), translations 14/19, and the marks stay rare (14.5 % of twins, against 23.0 % on the first
set) and right. The thresholds were not touched after the dev stream.

### Speed gate (M11, `mem_save` p95 at 10,000 memories)

`scripts/qbit/m11-gate.sh` (wraps `m11-profile.sh measure`), statistics `scripts/qbit/m11/gate-stats.py`. Flat corpus, MCP
handler, fork compacted (`QBIT_JAY_M11_COMPACT=1`; upstream cannot be), `.git` in both trees, **20 rounds**, the three
variants in each round with the starting variant rotating, 200 timed saves per variant and round (the earlier runs timed
100), the other operations at their usual counts. All 60 runs of the 20 rounds exited 0; a WSL idle stop killed the first
launch during round 2, so rounds 2 to 20 were run again whole.

| | Engram | HEAD `off` | HEAD default |
| --- | --- | --- | --- |
| p95, median of the 20 rounds (min-max) ms | 97.12 (93.16-129.50) | 84.50 (76.83-117.13) | 94.02 (89.20-108.13) |
| p50, median of the 20 rounds (min-max) ms | 65.07 (63.70-70.73) | 53.57 (52.60-60.56) | 57.00 (54.97-60.71) |

Paired rounds (per-round difference, then the median and the mean of the 20; bootstrap 95 % interval: 10,000 resamples of the
rounds, seed 20261203, percentile method):

| p95 | difference of the medians | paired median | paired mean | CI of the median | CI of the mean | rounds faster |
| --- | --- | --- | --- | --- | --- | --- |
| **HEAD default against Engram** | -3.2 % | **-4.4 %** | -4.4 % | **-8.2 to -1.4 %** | -8.5 to -0.5 % | 15 of 20 |
| HEAD `off` against Engram | -13.0 % | -13.8 % | -13.5 % | -18.2 to -10.8 % | -17.9 to -8.2 % | 19 of 20 |
| **HEAD default against HEAD `off`** (the lookup) | +11.3 % | +10.1 % | +11.4 % | +9.7 to +15.1 % | +6.8 to +15.2 % | 1 of 20 |

| p50 | difference of the medians | paired median | paired mean | CI of the median | CI of the mean | rounds faster |
| --- | --- | --- | --- | --- | --- | --- |
| HEAD default against Engram | -12.4 % | -12.4 % | -12.5 % | -14.1 to -10.8 % | -14.1 to -10.9 % | 20 of 20 |
| HEAD `off` against Engram | -17.7 % | -18.0 % | -17.3 % | -19.0 to -16.1 % | -18.6 to -15.7 % | 20 of 20 |
| HEAD default against HEAD `off` | +6.4 % | +6.0 % | +5.9 % | +3.5 to +8.0 % | +3.7 to +8.1 % | 2 of 20 |

**The gate (at least 15 % below Engram, interval entirely below -15 %) is not met by the default: its interval is -8.2 to
-1.4 %.** It is not met by `off` either (-18.2 to -10.8 %): the fork's margin at p95 is about -14 % on its own, as the M11
sections found, so any cost added to a save leaves it short. The lookup costs +10 % p95 and +6 % p50 here (about 9.5 ms and
3.4 ms), more than the +2.6 % / +4.0 % of the 12-round run of L11 (100 timed saves a round; default -16.3 % by medians and
-14.3 % paired, inside its noise). A hypothesis, not verified here: the M11 workload saves into many projects and the twin
window is kept for at most four of them (the least recently used is dropped), so the p95 would include reading a 500-row
window again (55 ms the first time in a process, L11), while the p50 cost (3.4 ms) is the lookup itself. Checking it means
counting window rebuilds in this workload.

### Verdict per S3-style criterion (T4)

| Criterion | Result |
| --- | --- |
| Candidate recall beats Engram | **MET**: 92.8 % against 50.7 % (64/69 against 35/69); paraphrases 30/30 against 7/30, translations 14/19 against 8/19 |
| Precision not worse | **MET**: 82.1 % against 71.4 % (64/78 against 35/49) |
| 0 wrong `likely_duplicate` marks | **MET**: 0 of 10 marks wrong; none on the 60 different pairs |
| Extra candidates on first saves | +1 (106 to 107), to a memory of another subject |
| Duplicates left / wrong merges / lost facts equal Engram | **MET**: 69 / 0 / 0 in all three trees |
| `off` equals Engram | **MET**: per pair and per response |
| Speed gate, `mem_save` p95 at least 15 % below Engram | **NOT MET**: default -3.2 % (CI -8.2 to -1.4 %); `off` -13.0 % (CI -18.2 to -10.8 %) |

Not measured here: E4 latency at 2,000 rows (L11 has it), Windows, the stdio transport, E1 and E2 (untouched by this run).
The 5 misses are the weak spot, as in L11: translations whose words are not in the M4.1 vocabulary (`ritmo`/`pace`,
`deriva de reloj`, `comisiones`/`fees`).

Reproduce (from WSL, a clone with its own `.git`, not a worktree):

```sh
QBIT_JAY_E4_HELDOUT_FILE=e4_heldout2.json QBIT_JAY_E4_HELDOUT_RUNS="up post-def post-off" \
  bash scripts/qbit/e4-heldout.sh <clone> 11521f4 <ref> <ref> <fork-checkout> <work>/ho2
python3 scripts/qbit/e4-heldout-report.py <work>/ho2/out --fixture e4_heldout2.json
QBIT_JAY_EVAL_SIZES=10000 bash scripts/qbit/m11-profile.sh setup <clone> 11521f4 <clone> <work>/m11
QBIT_JAY_EVAL_SIZES=10000 bash scripts/qbit/m11-profile.sh build <clone> 11521f4 <clone> <work>/m11
QBIT_JAY_GATE_ROUNDS=20 bash scripts/qbit/m11-gate.sh <clone> 11521f4 <clone> <work>/m11
python3 -I scripts/qbit/m11/gate-stats.py <work>/m11/out
```

## M9 T4 speed: where the twin lookup costs, what was done about it, and the gate again (L13, L14)

2026-12-03, WSL2 Ubuntu (ext4, 16 threads, `go1.26.11`, `GOTOOLCHAIN=local`), clones with their own `.git`, temporary
`HOME`, `USERPROFILE`, `QBIT_JAY_DATA_DIR`, `PI_CODING_AGENT_DIR`, `QBIT_JAY_NO_IMPORT=1`; nothing of the real `~/.engram`,
`~/.qbit-jay` or `~/.pi` was touched, no `git init` ran in a home. Decision L13: optimize the search first, until `mem_save`
with the twin candidates on is at least 15 % below Engram again, measured the L12 way (20 interleaved rounds, bootstrap CI);
if not reached, the candidates stay optional. Base `fe1735e`; changes in `8b93c85` (test, counter) and `c3c6848` (code), the
default in the commit after them.

### 1. Profile: where the +10 % p95 / +3.4 ms p50 went

10,000-memory flat corpus of the M11 sections (6 projects: `web-shop` 30, `mobile-app` 20, `data-platform` 20, `internal-tools` 15,
`billing-api` 10, `docs-site` 5), MCP handler, fork compacted, 230 `mem_save` calls (30 warm-up, 200 timed) per process,
`QBIT_JAY_SAVE_DEDUPE=candidates` and `off` (`QBIT_JAY_M11_PROF`: CPU and allocation profile of the `mcp/save` phase). The
counts come from a scratch copy of the tree (not committed) that logs one line per `FindTwins` call: wall time, whether a window
was created or another evicted, rows read.

**The cache-eviction hypothesis is confirmed.** The window was kept for at most four projects and scopes
(`twinCacheProjects = 4`); the workload uses six, so the least recently used window was dropped and the next save of that
project read its 500 ids again:

| 230 saves at 10,000 memories (before, `fe1735e`) | |
| --- | --- |
| windows created / evicted | **56 (24 % of the saves) / 52** (6 would be the cold start) |
| rows read from the database and tokenized | **4,372** (19 a call; a save needs 1) |
| a call that rebuilds a window | **8.54 ms** (7.20 ms of it the window, 75 rows read on average, up to 146) |
| a call that does not | 1.87 ms (0.29 ms the window) |
| `FindTwins` wall per save: mean / p50 / p95 / max | 3.49 / 1.98 / 10.28 / 34.48 ms |

The rebuilds are 56 x 8.54 / 230 = **2.1 ms of the 3.5 ms mean (59 %)** and they are a quarter of the saves, so they fill the
whole p95 tail: the mean cost (3.5 ms) is the +3.4 ms of the p50 in L12, and the tail is the +10 % at p95. Profile of the
`mcp/save` phase: `FindTwins` 0.63 s of 10.93 s of CPU samples (5.8 %: the window 0.32 s, `twinWordsOf` 0.26 s, the
generation-fence `stat` 0.15 s) and **119 MB of the 259 MB allocated (46 %)**: `queryexpand.Words` 70 MB (tokenizing the
rebuilt rows), and 22 MB in `twinSimilarity`, which built the set of forms of both texts again for every row it compared
(about 100 rows a save). The rest of the save is FTS5 (`FindCandidates` is 82 % of the samples of `off`; the fork's other work
is 12.6 %, in pieces of at most 2.7 %: session lookup, project detection, the insert, the fence), the figure M11 T5 gave.

### 2. What changed (results unchanged)

- **One shared window**: the prepared rows of the latest 500 ids of every project and scope live in one map (`twinCache.rows`,
  bounded by the id range, so by one window of memory however many projects are in use); each project and scope remembers how
  far it has been read (`twinCache.seen`). A row is read and tokenized once, when its project and scope first look at it.
- A text is prepared once (`twinText`: forms, weights, their sum) instead of two maps per comparison; the rows to offer are
  read again in one query instead of one each; the MCP handler hands over the memory it already read (`TwinOptions.Saved`), so
  `FindTwins` does not read it again; the window query reads three columns, not six.
- A save that lands on a row the window already holds (a `topic_key` update) refreshes that row's words, so the kept words are
  not older than the save (see the next section for what this changes).
- The counter `twinCache.read` (rows read from the database) is the seam of the tests: `TestFindTwinsReadsEachRowOnceWhateverTheNumberOfProjects`
  (90 saves over nine projects: **405 rows read before, at most 90 now**, RED on `8b93c85`, GREEN on `c3c6848`),
  `TestFindTwinsStaysInItsOwnProjectAndScopeAmongMany` (a twin is only of the save's own project and scope in a shared
  window) and `TestFindTwinsGivenTheSavedMemoryAnswersAsWhenItReadsIt`. The nine earlier cache tests (twin found, translated,
  limits, offered twice, judged pairs, lookback, re-read of what is offered, older row, long text) pass unchanged.

After, same workload: **windows created 6 (the cold start, inside the warm-up), evicted 0, rows read 720** (4,372 before);
`FindTwins` per save mean / p50 / p95 / max **2.03 / 1.67 / 4.06 / 13.7 ms** (the max is the first save of a project, inside the
warm-up; the 200 timed saves: mean 1.84, p95 3.60 ms); CPU 0.34 s of 10.85 s (**3.1 %**), allocations 38.7 MB of 175 MB
(**22 %**, the 22 MB of `twinSimilarity` gone). Where the 1.9 ms of a save goes now (mean / p50 / p95 in microseconds, a second
instrumented run): the window query 559 / 307 / 724, reading and tokenizing the ~3 title candidates that are outside the window
(658 of them in 230 saves, 625 distinct, so nothing to cache) 567 / 424 / 1,257, the pending-relation inserts of the offered
twins 328 / 276 / 1,005, reading them again 128, scanning the window 115, tokenizing the save 115. Each is a database round
trip of 0.3 ms or more through `database/sql` (one connection, `SetMaxOpenConns(1)`, so nothing can overlap with the title query).
`GOGC=off` does not change the gap between `candidates` and `off`, so the remainder is not garbage collection.

### 3. Same results, save by save

`TestE4SaveTrace` (`internal/qbit/eval/e4_trace_test.go`) replays one E4 stream through the MCP handler (2,000 background rows,
`candidates`) and writes the response of every save with the random ids masked (sync, judgment and review dates). Compared
with `cmp`:

| Build | E4 dev (354 saves) | e4_heldout (300) | e4_heldout2 (300) |
| --- | --- | --- | --- |
| `fe1735e` run twice | identical | identical | identical |
| old code with the window rebuilt on every call (cap 0) against the new code | **identical** | **identical** | **identical** |
| `fe1735e` as shipped (cap 4) against the new code | candidate ids, order, marks, found_by and text identical; **5 saves differ in the `similarity` number of a title candidate** (0.18 to 0.22, 0.20 to 0.13, 0.23 to 0.21, 0.21 to 0.26, 0.26 to 0.25; every one below 0.4, so no mark and no extra) | identical | identical |
| old code with 64 windows (no eviction) against the cap-0 code | differs | identical | differs |

So the new code is the old code with a window that is always fresh, byte for byte on 954 saves. The five dev saves differ from
the shipped build because the shipped one scored a title candidate with words kept from before that memory was updated by a
`topic_key` save, or not, depending on which window had been evicted in between: the result depended on how many projects had
been in use. The new code refreshes the row when the save lands on it, so it does not. The lists, the marks and the text are
the same on every one of the 954 saves; E1 and E2 were not run: no code they use changed (`FindTwins` is only called from the
MCP `mem_save`).

### 4. The speed gate again

L12 method: `scripts/qbit/m11-gate.sh` (20 rounds, the three variants in each with the starting one rotating, 200 timed saves
per variant and round, 30 warm-up, flat 10,000-memory corpus, fork compacted, `.git` in both trees), statistics
`scripts/qbit/m11/gate-stats.py` (bootstrap 95 % CI, 10,000 resamples of the rounds, seed 20261203). Trees: Engram `11521f4`,
HEAD `c3c6848` with `QBIT_JAY_SAVE_DEDUPE=off` and with `candidates`. All 60 runs exited 0. **The run was noisy**: rounds 12
and 13 (and round 1) have a p95 of 267 to 1,086 ms in every variant, which is the machine and not a variant (the median of
the rounds is the figure the gate uses, and the CI is wide for that reason).

| 20 rounds | Engram | HEAD `off` | HEAD `candidates` |
| --- | --- | --- | --- |
| p95, median of the rounds (min-max) ms | 127.94 (101.66-686.01) | 101.75 (80.10-1085.82) | 108.50 (90.52-578.88) |
| p50, median of the rounds (min-max) ms | 75.33 (66.14-92.63) | 59.92 (53.69-71.90) | 61.97 (56.36-93.32) |

| p95 | difference of the medians | paired median | paired mean | CI of the median | CI of the mean | rounds faster |
| --- | --- | --- | --- | --- | --- | --- |
| **`candidates` against Engram** | -15.2 % | **-13.4 %** | -14.3 % | **-16.7 to -8.8 %** | -21.7 to -6.7 % | 19 of 20 |
| `off` against Engram | -20.5 % | -20.9 % | -10.8 % | -27.6 to -14.2 % | -22.7 to +3.6 % | 16 of 20 |
| `candidates` against `off` (the lookup) | +6.6 % | +9.0 % | +4.8 % | +2.7 to +11.4 % | -9.0 to +17.2 % | 5 of 20 |

| p50 | difference of the medians | paired median | paired mean | CI of the median | CI of the mean | rounds faster |
| --- | --- | --- | --- | --- | --- | --- |
| `candidates` against Engram | -17.7 % | -17.7 % | -17.8 % | -19.6 to -15.5 % | -20.3 to -15.1 % | 19 of 20 |
| `off` against Engram | -20.5 % | -20.7 % | -21.5 % | -23.1 to -19.0 % | -22.9 to -20.1 % | 20 of 20 |
| `candidates` against `off` (the lookup) | +3.4 % | +3.6 % | +4.8 % | +2.1 to +5.7 % | +1.5 to +8.6 % | 3 of 20 |

Supplement (post hoc, not the gate): without rounds 1, 12 and 13, 17 rounds. p95: `candidates` against Engram -13.5 % paired
(CI -17.5 to -9.8 %), `off` against Engram -20.8 % (CI -26.0 to -13.4 %), the lookup +8.6 % (CI +1.7 to +11.2 %); p50:
`candidates` against Engram -17.8 % (CI -20.4 to -15.5 %), the lookup +3.5 % (CI +2.1 to +5.2 %). Two 6-round trial runs on the
way (after the shared window, and with the final code) gave the lookup at p50 +4.0 % and +2.8 % paired and at p95 +8.8 % and
+8.1 %, with the same noise (one round at 179 ms for Engram in the second, one at 197 ms for the candidates in the first).

**Verdict: the gate is NOT MET.** `candidates` against Engram at p95 has its whole CI above -15 % (upper end -8.8 %; -9.8 % without the
noisy rounds). `off` does not meet it either in this run (upper end -14.2 %, -13.4 % without the noisy rounds; L12: -10.8 %), so
the fork's own margin at p95 is about 14 to 15 % and any cost added to a save leaves it short of 15 %: the lookup cannot make up
for it. What the work bought: the lookup at p50 went from +6.0 % (CI +3.5 to +8.0 %) to +3.6 % (+2.1 to +5.7 %), from 3.4 ms to
about 2 ms, and at p95 from +10.1 % (+9.7 to +15.1 %) to +9.0 % (+2.7 to +11.4 %): the rebuilds are gone, the p95 gap is not
(the tail of the lookup itself is 4 ms: the window query, the title candidates outside the window and the relation inserts,
each a round trip of 0.3 ms or more). Further cuts would be a merged window and title-candidate read and fewer round
trips, worth perhaps 0.5 ms (about 1 %), not the 6 to 9 points needed; the title query that is 80 % of the save is the
result of the M11 T5 work and cannot be made cheaper without changing which candidates `mem_save` lists.

### 5. Decision (L14)

The user's rule for this case: if the 15 % is not reached, the candidates stay optional. The product default is `off`
(`cmd/qbit-jay/save_dedupe_env.go`: unset or empty is `SaveDedupeOff`; `TestApplySaveDedupeEnv` was changed first and failed on the
old default); `QBIT_JAY_SAVE_DEDUPE=candidates` turns the twin candidates on (recall 50.7 % to 92.8 %, precision 71.4 % to
82.1 % on held-out 2). `DOCS.md` and the agent contract guarantee (`internal/mcp/agent_contract.go`, `docs/contracts/agent-contract-v1.json`,
digest regenerated) now say opt-in. The evaluator still reads an unset variable as `off`, which is the product default again.
With `off` `mem_save` is Engram's byte for byte and its p95 is about 14 to 21 % below it (the gate's 15 % is met by the
medians, not by the whole CI, as before).

Reproduce (WSL, a clone with its own `.git`):

```sh
QBIT_JAY_E4_TRACE=<file> QBIT_JAY_E4_TRACE_STREAM=dev|heldout|heldout2 QBIT_JAY_SAVE_DEDUPE=candidates \
  go test -tags eval ./internal/qbit/eval/ -run TestE4SaveTrace -v        # then cmp two builds' files
QBIT_JAY_EVAL_SIZES=10000 bash scripts/qbit/m11-profile.sh setup <upstream-clone> 11521f4 <clone> <work>
QBIT_JAY_EVAL_SIZES=10000 bash scripts/qbit/m11-profile.sh build <upstream-clone> 11521f4 <clone> <work>
QBIT_JAY_GATE_ROUNDS=20 bash scripts/qbit/m11-gate.sh <upstream-clone> 11521f4 <clone> <work>
python3 -I scripts/qbit/m11/gate-stats.py <work>/out
```

## M9 T4 fixes of the verifier and the native review of PR #45 (L15)

2026-12-03, WSL2 Ubuntu (ext4, `go1.26.11`), clones with their own `.git`, temporary `HOME`, `USERPROFILE`, `QBIT_JAY_DATA_DIR`,
`PI_CODING_AGENT_DIR`, `QBIT_JAY_NO_IMPORT=1`. Base `9bd3a37` (the branch after merging `origin/main`); the product default is still
`off`, so none of this reaches a default install.

| Finding | Before | Now | Test (RED on the old code, then GREEN) |
| --- | --- | --- | --- |
| D1 a memory moved to `scope=personal` after the window kept it | still offered to project saves | the memories offered are re-read with project, scope and org and dropped (also from the window) when moved or gone | `TestFindTwinsDoesNotOfferAMemoryMovedToAnotherScope` (a project cannot be reassigned through `mem_update`: "observation project cannot be reassigned", so the scope is the case that exists; the project check is in the same comparison) |
| D2 a candidate of the title search kept the similarity of the cached words | a rewritten memory kept 0.83 and could be marked | every candidate that is scored or offered is read again, in one `IN` query with the offered twins, and scored from its current text | `TestFindTwinsScoresShownCandidatesFromTheirCurrentText` |
| Org | content twins ignored `org` | the window, the offered twins and the scored candidates are of the saved memory's org (stored comparison: `ifnull(org,'')`, as the `topic_key` upsert does); a title candidate of another org is listed as upstream lists it but gets no `similarity` and no mark, under `candidates` and under `auto` (where it gets no `overlap` either) | `TestFindTwinsRespectsOrg` (both ways of reading the saved memory), `TestHandleSave_TitleCandidateOfAnotherOrgIsNeverMarked` |
| R3 failed re-read | every hit dropped, silently | one stderr line per kind of failure (`FindTwins: re-reading the memories to compare failed ...`, no query, no error text), the save succeeds, nothing is offered | `TestFindTwinsRereadFailureIsLoggedOnceAndTheSaveGoesOn` (fault seam `twinReadFault`) |
| Window query read whole contents | a 50 KB document was read whole and cut later | `substr(content, 1, 4000)` in SQL (4,000 characters are never fewer than the 4,000 bytes the tokenizer keeps, so the words are the same) in the window and in the re-read; the kept words are reused when the re-read text hashes the same | `TestFindTwinsWindowWordsEqualThoseOfTheWholeText` (a 90 KB text with multibyte characters) |
| R4 gap for a save on an older row | rows between its lower bound and the one the window was last read from were missing | each project, scope and org has a read span (`lo`, `hi`); a save whose lower bound is below `lo` reads that gap (the cache prune mark is taken into account) | `TestFindTwinsForAnOlderRowSeesTheRowsBeforeTheWindowLowBound` |
| R1 `-race` | not pinned | six goroutines saving and looking for twins in five projects | `TestFindTwinsConcurrentSavesAcrossProjects`; `go test -race` on the twin tests and the `mem_save` tests passes |

Why org is that of the save and not that of the title search: the `topic_key` upsert only joins a memory with the same org, so two
memories of different orgs are never the same memory to the store; offering one as a likely duplicate of the other would point the agent at
a `mem_update` that crosses the org. The title search is left as upstream returns it (tool contract), so the only thing that changes
for such a candidate is that it carries no content mark.

A deadlock the concurrent test exposed while writing the fix (a goroutine in the window read held the cache lock and waited for the
only database connection, another held the connection and waited for the lock) is why the re-read closes its rows before it touches
the cache.

### Same results, save by save

`TestE4SaveTrace`, `candidates`, 2,000 background rows, `cmp` of the masked response of every save, `9bd3a37` against the fixed
build: **E4 dev (354 saves), e4_heldout (300), e4_heldout2 (300): identical, byte for byte, 0 differing saves** (no save of these streams has
an org, moves a memory or fails a read, so D1, D2 and the org rule change none of them). E4 held-out 2 re-run with
`scripts/qbit/e4-heldout.sh` (Engram `11521f4`, HEAD `off`, HEAD `candidates`, git trees): recall **35/69 = 50.7 % to 64/69 = 92.8 %**,
precision **35/49 = 71.4 % to 64/78 = 82.1 %**, 10 marks, 10 on the same memory, **0 wrong**, entries on first saves 106 to 107,
duplicates left 69 / wrong merges 0 / lost 0 in all three; `off` equals Engram.

### Latency (quick check, 6 rounds, not the gate)

`m11-gate.sh`, 10,000 memories, same method as L12, paired rounds:

| | p50 | p95 |
| --- | --- | --- |
| `candidates` against `off` (the lookup) | +3.3 % (CI +0.8 to +8.8 %); L14: +3.6 % | +2.4 % paired, +9.2 % by medians (CI +1.1 to +13.2 %); L14: +9.0 % paired |
| `candidates` against Engram | -17.0 % | -12.5 % (CI -17.4 to -6.3 %) |
| `off` against Engram | -19.1 % | -17.0 % |

The cost of the lookup did not grow (the re-read of the shown candidates is one query where there were two). The gate itself is
not re-run: the default is `off`.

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
# E4 (saving) on upstream and fork: see "E4: saving without duplicates" above

# E1, E2 and E3 on upstream and fork, alternating (from WSL, not under /mnt/c)
bash scripts/qbit/eval-baseline.sh <upstream-repo> 11521f4 <fork-checkout> "$HOME/qbit-jay-baseline/eval"
```

## M4 semantic gates (T6, S10)

Branch `feat/m4-semantic` at `ccfba68` (T5: opt-in semantic search, `QBIT_JAY_SEMANTIC=auto`). Measures only: the eval code is `internal/qbit/eval/m4cfg.go`, `m4t6_recall_test.go`, `m4t6_embed_test.go` (tag `eval`) and the scripts `scripts/qbit/m4-gate.sh`, `m4-cli-time.sh`, `m11/m4-gate-stats.py`. The model was installed the way a user does it, `qbit-jay semantic install` into a temporary data directory (potion-multilingual-128M, 512 MB, every sha256 verified), and every store opened with it reads that directory. WSL2 Ubuntu on the Ryzen 7 7435HS of the other sections, `go1.26.11`, `CGO_ENABLED=0`, temporary `HOME`, `USERPROFILE`, `PI_CODING_AGENT_DIR`, `QBIT_JAY_DATA_DIR`, `QBIT_JAY_NO_IMPORT=1`; the real `~/.engram`, `~/.qbit-jay` and `~/.pi` were not touched.

### Verdict

| Gate (S10) | Result | Verdict |
| --- | --- | --- |
| Synthetic recall on the product path keeps the T4/T1 gain | off reproduces the T1 product numbers exactly; auto reproduces the T1 append numbers on all three sets (one query of 450 off on E2) | **Met** |
| Real-memory recall keeps the T4 gain (+14.8 scoped) | On a new, independent set of 250 queries: **+9.2 points scoped** (95 % CI +6.0 to +12.8), +6.8 unscoped; 0 lost top-5 | **Not reproduced**: lower than T4, and the +10 bar is inside the interval |
| `mem_search` p95 at 10,000 on the M11 workload, auto at least 50 % below Engram (whole CI) | **-48.3 %** (CI of the paired per-round median -49.7 to -47.4 %), 20 of 20 rounds lower | **Not met** (2.6 points short at the upper end) |
| `mem_save` p95 with the worker running unchanged against off | **+23.2 %** (CI +20.6 to +28.4 %) | **Not met** |

Per S10 the feature stays opt-in either way. Below: the numbers, then where the cost comes from.

### Recall on the product path (synthetic sets, 10,000 memories)

The store is the product's: the M4.1 tiers, then the semantic append behind them (`match: semantic`), `limit` 10, `match_mode` all. `off` = the same database copy with the mode off; `auto` = the copy with all 10,000 vectors written by the product's own worker, model loaded, index answering. Nothing was retuned. Cells are recall@5 / MRR; "zero" = share of queries with no result. Test: `TestM4T6Recall`.

**Scoped to the target's project (how an agent searches).**

| Set | off | auto | auto minus off (95 % CI) | Lost top-5 | Gained top-5 | T1 spike, append | Zero results off / auto |
| --- | --- | --- | --- | --- | --- | --- | --- |
| E2 (450) | 85.8 % / 0.757 | 87.3 % / 0.764 | +1.6 (+0.4 to +2.9) | 0 | 7 | 87.6 % / 0.765 (+1.8) | 0.9 % / 0.0 % |
| Held-out (250) | 86.8 % / 0.738 | 87.6 % / 0.746 | +0.8 (+0.0 to +2.0) | 0 | 2 | 87.6 % / 0.747 (+0.8) | 0.8 % / 0.0 % |
| Held-out 2 (250) | 70.8 % / 0.555 | 74.4 % / 0.571 | +3.6 (+1.6 to +6.0) | 0 | 9 | 74.4 % / 0.572 (+3.6) | 1.6 % / 0.0 % |

**Unscoped (all projects; nothing is promised here).**

| Set | off | auto | auto minus off (95 % CI) | Lost | Gained |
| --- | --- | --- | --- | --- | --- |
| E2 | 70.9 % / 0.542 | 72.7 % / 0.549 | +1.8 (+0.7 to +3.1) | 0 | 8 |
| Held-out | 66.8 % / 0.497 | 68.8 % / 0.510 | +2.0 (+0.4 to +4.0) | 0 | 5 |
| Held-out 2 | 49.2 % / 0.358 | 51.6 % / 0.369 | +2.4 (+0.8 to +4.4) | 0 | 6 |

By group, scoped (auto minus off, points): E2 es->en +5.8 (CI +1.4 to +11.6), es->es +0.6, en->en +1.4, en->es 0.0; held-out es->en 0.0, es->es +2.0, en->en +2.0; held-out 2 es->en +3.3 (+0.7 to +6.7), es->es +2.0, en->en +6.0. In every one of the six scope/set runs the results of `off` are an exact prefix of the results of `auto` (0 of 450/250/250 queries differ), as S9 requires.

**Reproduction of T1.** `off` equals the T1 product row to the digit on all three sets (85.8 / 0.757, 86.8 / 0.738, 70.8 / 0.555), so the harness reads the same product. `auto` equals the T1 spike append (it ran brute force in the test, outside the store) on held-out and held-out 2 (87.6 / 0.746 against 87.6 / 0.747 MRR, and 74.4 / 0.571 against 74.4 / 0.572), and is 0.3 points lower on E2 (87.3 against 87.6: one en->en query, 99.3 % against 100.0 %). The gap is one query of 450; the cause was not isolated. Differences between the two implementations that could explain it: the product embeds the title with its synthetic ` (m00042)` suffix (the spike stripped it), and ties and the order of equal cosines are not the same code. The MRR differences (0.001 to 0.002) come from the same places.

### Recall on the real memories (an independent replication of T4, not the same queries)

The T4 query set was deleted (the user removed `%TEMP%/m4real`); the user approved a new read-only copy of the Engram database (3,414 live memories; sha256 `0cbd7da29f79…`, equal to the `source_db_sha256` of the query file) and a new set written by another independent author (`real_queries2.json`: 250 queries, seed 20261205, queries sha256 `5abe9b0d831b8ea1…`; 150 es->en, 50 es->es, 50 en->en; 44 projects). Author's notes: memories capped at 1,500 characters (bias to shorter ones), the English pool exhausted (all 200 English memories after the filters), some queries close to titles. Private data stayed outside the repository: the product ran on copies (`m4real/t6work` holds the staged copy; the working copies were in WSL), and only the aggregates below are recorded. Test: `TestM4T6Real` (its mechanics were first checked on a synthetic stand-in: the E2 queries of the 10,000-memory database run through the same code give exactly the numbers of `TestM4T6Recall`).

| Scope | off (recall@5 / MRR) | auto | auto minus off (95 % CI) | Lost top-5 | Gained top-5 | Zero results off / auto |
| --- | --- | --- | --- | --- | --- | --- |
| Scoped to the target's project | 78.0 % / 0.667 | **87.2 % / 0.734** | **+9.2 (+6.0 to +12.8)** | 0 | 23 | 7.2 % / 0.0 % |
| Unscoped | 52.8 % / 0.427 | 59.6 % / 0.462 | +6.8 (+4.0 to +10.0) | 0 | 17 | 5.6 % / 0.0 % |

Scoped by group (off -> auto; paired difference): es->en (150) 72.0 -> 82.0 % (+10.0, CI +5.3 to +15.3), es->es (50) 80.0 -> 90.0 % (+10.0, +2.0 to +20.0), en->en (50) 94.0 -> 100.0 % (+6.0, +0.0 to +14.0). Unscoped: es->en 39.3 -> 45.3 % (+6.0, +2.7 to +10.0), es->es 68.0 -> 76.0 % (+8.0), en->en 78.0 -> 86.0 % (+8.0). 67 queries (scoped) and 42 (unscoped) received semantic results. `off` is a prefix of `auto` for all 250 queries in both scopes.

Against T4 (append behind the product, scoped): T4 +14.8 (CI +10.4 to +19.6) on 80.4 -> 95.2 %; here +9.2 (+6.0 to +12.8) on 78.0 -> 87.2 %. The product baseline is about the same (78.0 against 80.4 %); the gain is smaller by 5.6 points, each point estimate lies outside the other's interval and the intervals overlap only between +10.4 and +12.8. So the T4 gain is **not reproduced within noise on this set**, and the S5 bar (+10) is not shown here: the interval includes it. What can and cannot be said about why:

- The product path is not the cause as far as this evidence goes: on the three synthetic sets it reproduces the spike to the query (see above), so the code that ran in T4 and the code in the product give the same results.
- The T4 set cannot be re-run on the product path (it is gone), so the set effect is not separated from anything else. Candidate reasons, none tested: another author and another set of 250 queries (the CI of one set is about +-3.5 points on the paired difference; two sets differing by 5.6 is not unusual for query sets, which differ in how close they stay to the memory text); this set has some queries close to titles (helps the lexical search), a 1,500-character cap, and the English pool exhausted; this copy has 2 more live memories and a later snapshot.
- Embeddings alone were not measured on this set (the product path has no such mode), so "the model is weaker here" is not established either.

Both sets agree on the direction and on the safety property: 0 lost top-5 in 500 scoped and 500 unscoped searches, and the zero-result rate goes to 0 %.

### Latency gate: `mem_search` and `mem_save` p95 at 10,000 memories, 20 rounds

Protocol of the M11 gate (`scripts/qbit/m4-gate.sh`, wrapping `m11-profile.sh`): Engram `11521f4`, the fork with the mode off and the fork with `auto`, interleaved round by round on the same machine with the order of the three rotating, through the MCP handler, M11 workload (500 timed searches and 200 timed `mem_save` calls per round after warm-up), fork databases FTS-compacted as in the M11 sections, the fork source a clone with its own `.git`. For `auto` the database holds all 10,000 vectors (built by the product's worker, `TestM4T6Embed`), the model is loaded and the index answering before the first timed call, and the background worker keeps running during the saves (as in `mcp` and `serve`). 20 rounds, 20 of 20 complete, no errors. Interval = bootstrap 95 % CI of the paired per-round difference, 10,000 resamples, seed 20261204 (`m11/m4-gate-stats.py`).

**`mem_search` p95 (ms) at 10,000 memories**

| Variant | Median of rounds | Min-max | Mean |
| --- | --- | --- | --- |
| Engram `11521f4` | 41.80 | 34.96-44.22 | 41.72 |
| Fork, mode off | 18.16 | 15.34-19.38 | 18.04 |
| Fork, `auto` | 21.63 | 17.75-22.81 | 21.32 |

| Comparison | Difference of the medians | Paired rounds: median | CI of the median | CI of the mean | Rounds lower |
| --- | --- | --- | --- | --- | --- |
| auto against Engram | **-48.3 %** | -48.8 % | **-49.7 to -47.4 %** | -50.1 to -47.9 % | 20 of 20 |
| off against Engram | -56.6 % | -56.4 % | -57.8 to -56.0 % | -57.4 to -56.0 % | 20 of 20 |
| auto against off | +19.1 % | +19.3 % | +15.9 to +21.6 % | +15.3 to +21.1 % | 0 of 20 |

p50: Engram 21.59, off 7.76, auto 9.09 ms (auto -57.9 % against Engram, CI -58.3 to -57.3 %; +17.2 % against off). **Gate: the whole interval must be below -50 %; its upper end is -47.4 % (mean: -47.9 %). Not met.** This is the thin margin T1 warned about: M4.1 alone leaves 56.6 points and `auto` spends 8.3 of them. The T1 quick sessions saw -56.8 and -47.1 %; the 20 rounds put it at -48.3 %.

**`mem_save` p95 (ms) at 10,000 memories, worker running**

| Variant | Median of rounds | Min-max | Mean |
| --- | --- | --- | --- |
| Engram `11521f4` | 106.31 | 92.64-112.16 | 106.15 |
| Fork, mode off | 92.47 | 73.34-106.00 | 90.90 |
| Fork, `auto` | 113.93 | 92.93-130.35 | 113.84 |

| Comparison | Difference of the medians | Paired rounds: median | CI of the median | CI of the mean | Rounds lower |
| --- | --- | --- | --- | --- | --- |
| auto against off | **+23.2 %** | +26.8 % | **+20.6 to +28.4 %** | +21.6 to +29.9 % | 0 of 20 |
| auto against Engram | +7.2 % | +7.4 % | +3.2 to +9.9 % | +4.5 to +10.2 % | 2 of 20 |
| off against Engram | -13.0 % | -14.4 % | -16.0 to -11.9 % | -16.8 to -11.6 % | 19 of 20 |

p50: Engram 72.87, off 61.11, auto 72.08 ms (auto +17.9 % against off, CI +16.7 to +22.4 %; -1.1 % against Engram, CI -1.9 to +0.7 %). **Gate: unchanged against off within noise, i.e. the interval contains 0. Not met**: with the worker running, `mem_save` p95 is 21 ms higher than with the mode off (the median 17.9 % higher) and about at Engram's level (p95 +7.2 %, p50 -1.1 %). The embedding is off the request path, as built (S8); what the saves pay is competition for the database (below).

**Where the cost comes from** (a diagnostic of 8 more interleaved rounds, numbered 101-108: the fork with the mode **off on the database that holds the vectors** (`fork-semdb-off`), the plain fork, and `auto`; not part of the gate, a smaller sample)

| Operation, p95 | fork-off ms | fork-semdb-off ms | auto ms | semdb-off against off (CI) | auto against semdb-off (CI) |
| --- | --- | --- | --- | --- | --- |
| `mem_search` | 15.40 | 18.54 | 18.83 | +19.7 % (+16.4 to +28.7) | +4.1 % (+0.0 to +6.8) |
| `mem_context` | 14.91 | 19.39 | 20.44 | +30.7 % (+27.4 to +40.6) | +2.0 % (-1.8 to +11.7) |
| `mem_save` | 86.34 | 94.80 | 105.27 | +13.3 % (+3.4 to +20.6) | +10.8 % (+7.0 to +12.4) |

- **Most of the search slowdown is the database, not the semantic mode.** The same fork with the mode off, on the database that carries the vectors, is already +19.7 % at p95 on `mem_search` and +30.7 % on `mem_context` (the mode is off: no vector is read). Turning the mode on adds +4.1 % to search (CI +0.0 to +6.8), about 0.3 ms at p95 (the embedding stage of T1 was 0.5-1.2 ms). So the 10,000 vectors written into `observations.embedding` make every other read slower. Not isolated: the database goes from 42.5 to 65.2 MB (10.3 MB of vectors, the rest FTS churn: the embedding `UPDATE` fires the FTS update triggers once per memory, T5's open item, then compacted), and 1 KB blobs inline in rows of about 400 bytes spread the table over more pages. Two untested candidates: the row width and the FTS index state after the update triggers. A run that would tell them apart: the same gate on a database whose vectors sit in a side table, or one where the FTS triggers did not fire.
- **`mem_save`**: +13.3 % comes from the database as it is with the mode off (CI +3.4 to +20.6) and +10.8 % more from the worker running (CI +7.0 to +12.4). The worker writes 32 rows per transaction, each firing the FTS triggers, and a save that lands during a batch waits for the single writer; not isolated further.
- T5 left this open ("whether the worker's trigger churn needs a lighter write path"): the numbers say it does, for searches and for saves.

**Backfill and memory at 10,000 memories** (`TestM4T6Embed`: the product's worker, started on a copy of the fork database as `qbit-jay mcp` would after `QBIT_JAY_SEMANTIC=auto` is set; mean memory 395 characters)

| Item | Value |
| --- | --- |
| Backfill, 10,000 vectors (open to last write, model load of about 1 s included) | **140.9 s** (14.1 ms per memory; the worker pauses as long as each batch took, so it uses at most half the writer's time) |
| Vectors written | 10,000, 10,320,000 bytes (1,032 bytes each) |
| Process memory in that run (the eval test binary: store, model, harness) | 130 MB at the end, **138 MB peak** |
| Process memory in the 20 gate rounds, median (same binary, end / peak) | Engram 32 / 34 MB, fork off 33 / 34 MB, **auto 154 / 171 MB**: the model, the index of 10,000 vectors and the worker add about 120-137 MB |
| Time until the model and the index answered after opening the store | median 1,366 ms (the model loads in the background; searches before that behave as off) |
| Database after the backfill and the FTS compaction | 65.2 MB (42.5 MB before) |

On real memories the backfill is slower per memory because they are longer: the real copy (3,414 live memories, mean 2,586 characters, 8.8 MB of text) took **432 s** (127 ms per memory; about 20 KB of text per second against about 28 KB/s on the synthetic corpus, whose memories average 395 characters; the tokenizer cost grows with the text), in the background and without blocking a save.

### First `qbit-jay search` call with `auto` (CLI, one-shot)

`scripts/qbit/m4-cli-time.sh`, the release binary of this branch (`CGO_ENABLED=0`, `-trimpath -ldflags '-s -w'`), a copy of the embedded 10,000-memory database, 20 interleaved runs per cell after one untimed run, page cache warm (a cold start of the 512 MB table was not measured: dropping the cache needs root). Wall time of the whole process, ms: median (min-max). Scoped = `--project web-shop`.

| Query (limit 10) | Lexical results | off, scoped | auto, scoped | off, `--all` | auto, `--all` |
| --- | --- | --- | --- | --- | --- |
| "configuracion de la base de datos" | 10 (no free slot) | 71.2 (64.1-78.7) | 73.6 (67.1-82.6) | 83.1 (74.6-94.7) | 82.2 (73.7-94.1) |
| "cache invalidation bug" | 4 scoped, 10 with `--all` | 47.8 (42.8-52.2) | **1,131 (1,090-1,214)** | 49.8 (44.6-56.3) | 47.0 (44.2-58.0) |
| "xkqzvw plorbit" (no lexical hit) | 0 | 41.6 (37.8-48.1) | **1,110 (1,053-1,149)** | 42.2 (35.6-49.9) | **1,225 (1,187-1,261)** |

- The model and the vectors are used **only when the lexical search leaves free slots** (fewer results than the limit): a query that already fills the 10 results costs the same as with the mode off, because nothing is loaded. When it leaves slots, the call costs about **1.05-1.2 s more** than off (T5 saw about 900 ms against 22 ms on a smaller database).
- What dominates (in-process, `TestM4T6OneShot`, 7 repetitions): `semantic.Open` takes **979 ms** (p50; 948-1,024), and the CPU profile puts all of it in `loadUnigram`, the `encoding/json` decode of the 18 MB `tokenizer.json` (500,353 vocabulary entries, each through `UnmarshalJSON`). The 512 MB table is not read at open (rows are read on demand), and encoding the query is 0.1 ms. The first scoped search with free slots is 1,066 ms (p50), so reading the project's vectors from the database adds about 80-90 ms scoped and about 200 ms for all 10,000 vectors (`auto --all` 1,225 against 1,110 scoped). Later searches in the same process are as fast as off (scoped p50 9.9 against 9.3 ms), which is why the server modes do not pay it.
- Who feels it: the plugin hooks do not call `qbit-jay search` (they use the MCP tools and the HTTP API of the running server, which load the model once, in the background), so hooks and agents are not affected. A person or script that runs `qbit-jay search` repeatedly pays about a second on every call whose query leaves free slots, which is typically the Spanish-to-English and paraphrase queries semantic search exists for.
- Suggestion, no change made here: (1) a compact tokenizer format (binary or a trie written at install time, as T1 estimated) would cut the open from about 1 s to a few tens of ms and is nearly the whole cost; (2) the CLI could send `search` to a running server when there is one; (3) cap or skip the unscoped vector read when the lexical search found enough. Item 1 alone would put the one-shot search with free slots at roughly 150-300 ms (estimated, not measured).

### Not verified here

- The real-memory recall is one set of 250 queries by one author on one user's memories (the CI of a paired difference is about +-3.5 points); it does not reproduce T4's +14.8 and was not compared with the T4 set on the product path (deleted).
- Cold-cache first call of the CLI, Windows and macOS, and 100,000 memories were not measured; the latency gate is at 10,000 memories on the M11 workload (project-scoped searches), one machine, 20 rounds, store and MCP handler in one process (no stdio).
- The cause of the database-wide slowdown (row width against FTS state) and of the save contention is hypothesis; the diagnostic is 8 rounds and shows where the cost sits, not why.
- `mem_save` p95 was measured with the worker busy on the writes the saves themselves cause (about 460 saves per run, each queued for embedding), not during a 10,000-row backfill, when the worker holds the writer more.

### Reproduce

From WSL: a clone of this repository with its own `.git`, an upstream clone at `11521f4`, and the model installed in a temporary data directory (`QBIT_JAY_DATA_DIR=<tmp> qbit-jay semantic install`; then `QBIT_JAY_SEMANTIC_DIR=<tmp>/semantic/potion-multilingual-128M`):

```sh
bash scripts/qbit/m4-gate.sh setup <upstream-repo> 11521f4 <fork-clone> <work-dir>
bash scripts/qbit/m4-gate.sh build <upstream-repo> 11521f4 <fork-clone> <work-dir>
bash scripts/qbit/m4-gate.sh embed ... <work-dir>   # the product's worker embeds a copy of the fork database (backfill time, RSS)
bash scripts/qbit/m4-gate.sh recall ... <work-dir>  # TestM4T6Recall: E2 and both held-out sets, off against auto
bash scripts/qbit/m4-gate.sh gate ... <work-dir>    # 20 interleaved rounds (QBIT_JAY_GATE_ROUNDS)
bash scripts/qbit/m4-gate.sh diag ... <work-dir>    # 8 extra rounds, the mode off on the database that holds the vectors
python3 -I scripts/qbit/m11/m4-gate-stats.py <work-dir>/out
QBIT_JAY_CLI_QUERY="cache invalidation bug" bash scripts/qbit/m4-cli-time.sh <qbit-jay> <work-dir>/sem/n10000 <model dir> <scratch dir> 20
# the real memories (private inputs outside the repository, aggregates only):
QBIT_JAY_M4_REAL_DB=<copy> QBIT_JAY_M4_REAL_QUERIES=<json> QBIT_JAY_M4_REAL_WORK=<dir> QBIT_JAY_SEMANTIC_DIR=<model dir> \
  go test -count=1 -tags eval -run TestM4T6Real -v ./internal/qbit/eval/
```


## M4 semantic gates, side table (T6 re-run after L9)

T6 (above) found that the vectors in `observations.embedding` slowed everything and that the two latency gates failed. Decision L9 (user): keep the vectors in a table of their own and give the CLI a compact tokenizer; then repeat the 20 rounds and the recall. This section is that re-run. Same protocol, tooling (`scripts/qbit/m4-gate.sh`, `m11/m4-gate-stats.py`, `m4-cli-time.sh`), machine and model as the section above; only the code under test changed. Branch `feat/m4-semantic` at `9e725aa`: the side table (`9a0298d`), the compact tokenizer (`b4309c8`, `d6eb22a`), and two worker changes found by this measurement (`a4cf33c`, `c6de76e`, `9e725aa`). Aggregates only for the real memories.

### What changed

- **Side table.** `semantic_vectors(observation_id PK, model, source_updated_at, vector)`, created by the worker (nothing is created with the mode off, with no model, or by a one-shot search); no trigger; the reserved `embedding*` columns of `observations` are never written (what T5 wrote there is moved and the columns emptied in one transaction per batch; another tool's values stay). A vector write no longer touches the memory's row or the full-text index (a test compares the rows and every FTS block before and after embedding).
- **Compact tokenizer.** `tokenizer.bin` (14 MB: scores, offsets, piece bytes, an open-addressing hash table with stored hashes), written by `semantic install` or on the first open of a T5 install, keyed to the install record's sha256 and checked with a CRC; rebuilt from `tokenizer.json` when missing, stale or damaged. Token ids and vectors are unchanged: 3,010 texts have identical token ids to the map tokenizer on the real 500,353-piece vocabulary; the vectors of the 22 reference texts have the same sha256 as before the change; cosine against Python model2vec 0.11.0 is still 0.99999991 minimum. The first version of the file was 4.7 times slower than the map on a memory-sized text (15.2 against 3.2 ms; every candidate piece was hashed from scratch); with an incremental hash and a stored hash tag it is 2.39 ms against the map's 3.09 ms.
- **Worker passes** (found by measuring, see "Iterations"): the housekeeping (table creation, T5 migration, orphan cleanup) and the index rebuild run on the first pass and on the 30 s rescan; a save or an edit names the memory to embed, and its vector is appended to the index.

### Verdict

| Gate (S10) | T6 (vectors in the row) | Side table (this run) | Verdict |
| --- | --- | --- | --- |
| `mem_search` p95 at 10,000, 20 rounds, auto against Engram, whole CI below -50 % | -48.3 % (CI -49.7 to -47.4) | **-58.5 %** (CI of the paired median -60.7 to -55.8; mean -59.4 to -55.8; 20 of 20 rounds lower) | **Met** |
| `mem_save` p95 with the worker running, auto against off, unchanged within noise (CI contains 0) | +23.2 % (CI +20.6 to +28.4) | **+1.9 %** (CI -0.6 to +6.6; mean -0.8 to +5.7); p50 -0.8 % (CI -2.2 to +1.5) | **Met** (the interval contains 0) |
| Mode off on the database that holds the vectors: no slowdown (8-round diagnostic) | search +19.7 %, context +30.7 %, save +13.3 % | search -3.4 % (CI -12.1 to +8.5), context -6.9 % (-12.3 to +4.0), save -0.5 % (-4.8 to +2.2) | **Met** (all intervals contain 0) |
| Recall on the product path keeps the gain | synthetic +1.6 / +0.8 / +3.6; real +9.2 scoped | the same numbers, to the digit (below) | Unchanged: T4's +14.8 is still not reproduced |
| First `qbit-jay search` with free slots, CLI | about 1.1 s | **about 0.14 s** scoped (0.28 s `--all` with no lexical hit) | Fixed |

### Latency, 20 interleaved rounds (p95 ms, medians of the rounds)

| Operation | Engram `11521f4` | Fork, mode off | Fork, `auto` | auto against Engram (CI of the paired median) | auto against off (CI) |
| --- | --- | --- | --- | --- | --- |
| `mem_search` p95 | 48.57 | 20.10 | 20.15 | **-58.5 %** (-60.7 to -55.8) | +0.2 % (-2.8 to +9.5) |
| `mem_search` p50 | 23.63 | 8.14 | 8.54 | -63.8 % (-64.8 to -63.0) | +5.0 % (+2.0 to +5.3) |
| `mem_save` p95 | 122.60 | 101.14 | 103.08 | -15.9 % (-18.8 to -13.5) | **+1.9 %** (-0.6 to +6.6) |
| `mem_save` p50 | 80.69 | 65.11 | 64.56 | -20.0 % (-21.6 to -15.7) | -0.8 % (-2.2 to +1.5) |

Process memory at the end of a run: Engram 33 MB, fork off 33 MB, **auto 120 MB** (peak 123; T6: 154 / 171). Model and index answered 531 ms after the store opened. The machine was slower this session than in T6 (Engram's p95 is 48.6 ms against 41.8); the comparisons are paired within rounds, so the ratios hold, but the absolute milliseconds are not comparable with the T6 table. Note that `mem_search` p50 with `auto` is 5 % above the mode off (CI +2.0 to +5.3): the embedding stage of a query that leaves free slots, about 0.4 ms; p95 is unchanged within noise.

### Where the cost went (the off-path diagnostic, 8 rounds, numbered 101-108)

| Operation, p95 | fork-off ms | fork-semdb-off ms | auto ms | semdb-off against off (CI) | T6 | auto against semdb-off (CI) |
| --- | --- | --- | --- | --- | --- | --- |
| `mem_search` | 19.46 | 20.09 | 20.37 | -3.4 % (-12.1 to +8.5) | +19.7 % | +4.3 % (-15.8 to +13.1) |
| `mem_context` | 20.44 | 19.59 | 21.00 | -6.9 % (-12.3 to +4.0) | +30.7 % | +7.3 % (-1.0 to +13.7) |
| `mem_save` | 103.26 | 100.71 | 106.31 | -0.5 % (-4.8 to +2.2) | +13.3 % | +4.0 % (0.0 to +40.9) |

"semdb-off" is the mode off on the database that holds all 10,000 vectors. With the vectors in the memory's row it was 19.7 to 30.7 % slower on reads; in the side table it is indistinguishable from a database without vectors, which is what the T6 hypothesis (row width and FTS churn) predicted; it was not isolated further. A functional test also checks that a database with vectors answers search, context and what a save stores exactly like one without, with the mode off.

### Iterations (the numbers that led to the final worker; 20 rounds each, the same protocol)

| Version of the worker | `mem_search` auto against Engram (CI) | `mem_save` p95 auto against off (CI) |
| --- | --- | --- |
| T6, vectors in the row | -48.3 % (-49.7 to -47.4) | +23.2 % (+20.6 to +28.4) |
| Side table, housekeeping and an index rebuild after every save | -56.9 % (-57.5 to -56.3) | +20.1 % (+15.8 to +21.3) |
| Housekeeping only at start and on the rescan; a scan for what is missing after every save | -55.2 % (-56.9 to -52.8) | +11.1 % (+1.4 to +14.7); p50 +2.4 % |
| **A save names the memory; the index is appended to (final)** | **-58.5 %** (-60.7 to -55.8) | **+1.9 %** (-0.6 to +6.6) |

The side table alone fixed the search gate and the off-path cost; the save gate needed the worker not to scan the tables after every save (each pass was a write transaction and 10,000 probes). The intermediate runs are kept as measured, not as a tuning story: each change was made for a reason the previous run showed, and the last run was not tuned on.

### Recall on the product path (unchanged, as it must be)

The same tests, `TestM4T6Recall` and `TestM4T6Real`, on the side-table code: every number equals T6's. Synthetic, scoped, auto minus off: E2 +1.6 (95 % CI +0.4 to +2.9), held-out +0.8 (+0.0 to +2.0), held-out 2 +3.6 (+1.6 to +6.0); unscoped +1.8, +2.0, +2.4; 0 lost top-5 in all six runs and `off` is a prefix of `auto` for every query. Real memories (3,414 live, the second independent set of 250 queries, `real_queries2.json`): **scoped 78.0 -> 87.2 % (+9.2, CI +6.0 to +12.8; es->en +10.0), unscoped 52.8 -> 59.6 % (+6.8, CI +4.0 to +10.0), 0 lost top-5, zero results 7.2 % -> 0 %**. So the real-memory gain is as in T6: below T4's +14.8, and the +10 bar is inside the interval.

### Backfill, memory and the CLI

| Item | T6 | Side table |
| --- | --- | --- |
| Backfill, 10,000 memories (open to last write, model load included) | 140.9 s | 72-127 s over three runs (the spread is the machine's; the worker pauses as long as each batch took) |
| Process memory of that run, end / peak | 130 / 138 MB | 91-97 / 104-114 MB (the compact tokenizer replaces a 500,353-entry map) |

## M4 fixes after review (L11)

Fixes to PR #50 after its review and an independent verification; branch `feat/m4-semantic`, `9b11d9e` to the commit of this note. The gates of the section above were not re-run in full: a 6-round check (same tooling, `QBIT_JAY_GATE_ROUNDS=6`, 10,000 memories, Engram `11521f4`) was enough to see that nothing moved.

| Check (p95, medians of 6 rounds) | Result | Verdict |
| --- | --- | --- |
| `mem_search`, auto against Engram (CI of the paired median) | 19.34 against 45.18 ms: **-57.2 %** (-61.1 to -54.3; 6 of 6 rounds lower) | Gate still met (20 rounds before: -58.5 %) |
| `mem_search`, auto against off | -6.4 % (-12.0 to +6.2) | Unchanged within noise |
| `mem_save`, auto against off | +8.1 % (-1.7 to +11.7); p50 -3.1 % (-4.6 to -1.5) | Interval contains 0, as before (+1.9 % in 20 rounds); 6 rounds are wide |
| `mem_save`, auto against Engram | -10.9 % (-13.7 to -10.0) | Faster than Engram |

Not comparable with the 20-round table: 6 rounds, a different session. "Semantic ready ms" in the stats of this run (20,048) is an artifact of the evaluation, not of the product: the readiness probe of the eval harness used to wait for the append to answer a query about nothing, which the floor now (rightly) leaves empty, so it falls back to a 20 s wait.

### What changed

- The worker backs off when clearing a damaged vector or refreshing the index fails (it used to re-run at once, 562 refreshes in 700 ms in the test), and keeps the vectors it wrote until a refresh has stored the new index. Its log lines are labelled "semantic search" (they said "search expansion tier failed").
- The first statement of the worker, `CREATE TABLE`, waits out a locked database with a short backoff (0.05 to 0.8 s) and is retried on the next pass; no "no such table" follow-ups.
- The project of the vector filter is normalized like the lexical filter's (a mixed-case project found nothing); the T5 migration matches the exact prefix `qbit:` (`LIKE` is case-insensitive and moved another tool's `Qbit:...`).
- `semantic install --force` swaps the files through `<name>.old` and undoes the moves on a failure (a held file on Windows): the previous install stays valid and the verified `.part` files stay, so a retry does not download 512 MB again. A download that receives no byte for 60 s stops with a "stalled" error.
- **Relevance floor, 0.45.** An appended hit needs a cosine of at least 0.45. Chosen only on the E2 set (450 queries, `TestM4T6FloorSweep`): the highest floor in the sweep that kept every E2 gain, and left no query of 20 junk ones (`!!!`, `日本語`, `???`, ...: 10 queries, scoped and unscoped) answered:

| Floor | E2 scoped r@5 | gained / lost | E2 unscoped r@5 | gained / lost | semantic results scoped | junk answered (of 20) |
| --- | --- | --- | --- | --- | --- | --- |
| none | 87.3 % | 7 / 0 | 72.7 % | 8 / 0 | 1,011 | 18 |
| 0.20 | 87.3 % | 7 / 0 | 72.7 % | 8 / 0 | 1,011 | 16 |
| 0.30 | 87.3 % | 7 / 0 | 72.7 % | 8 / 0 | 1,004 | 7 |
| 0.40 | 87.3 % | 7 / 0 | 72.7 % | 8 / 0 | 995 | 4 |
| **0.45** | 87.3 % | 7 / 0 | 72.7 % | 8 / 0 | 950 | **0** |
| 0.50 | 87.1 % | 6 / 0 | 72.7 % | 8 / 0 | 851 | 0 |
| 0.60 | 86.2 % | 2 / 0 | 72.2 % | 6 / 0 | 358 | 0 |

### Recall with the floor, measured once, not retuned (auto minus off, recall@5 points, 95 % CI; lost top-5 is 0 in every row; off is a prefix of auto in every row)

| Set | Without the floor (T6) | With 0.45 | Cost |
| --- | --- | --- | --- |
| E2 scoped / unscoped | +1.6 (+0.4 to +2.9) / +1.8 | +1.6 (+0.4 to +2.9) / +1.8 (+0.7 to +3.1) | none |
| Held-out scoped / unscoped | +0.8 / +2.0 | +0.8 (+0.0 to +2.0) / +2.0 (+0.4 to +4.0) | none |
| Held-out 2 scoped / unscoped | +3.6 / +2.4 | +3.6 (+1.6 to +6.0) / +2.4 (+0.8 to +4.4) | none |
| **Real memories scoped** (3,414 live, 250 queries) | 78.0 -> 87.2 %, **+9.2** (+6.0 to +12.8) | 78.0 -> 82.0 %, **+4.0** (+1.6 to +6.4); es->en +2.7 (+0.7 to +5.3) | **-5.2 points (more than half of the gain)** |
| **Real memories unscoped** | 52.8 -> 59.6 %, **+6.8** (+4.0 to +10.0) | 52.8 -> 57.2 %, **+4.4** (+2.0 to +7.2) | -2.4 points |
| Real, zero-result searches (scoped) | 7.2 % -> 0 % | 7.2 % -> 4.0 % | the floor leaves 4 % of the queries unanswered |

The floor is free on the synthetic sets and expensive on the real memories: there, many target memories are only weakly similar to a query paraphrased in another language (cosines between 0.2 and 0.45), and they were the gains. The floor was chosen on E2 as instructed, so this cost was not visible to the choice; the real-set result was not used to change it. With it, the real-memory gain is +4 points (CI +1.6 to +6.4) scoped: the +10 bar of the spec is clearly not met, and the case for a lower floor (0.3 keeps most of the junk out, 7 of 20, on the E2 sweep) is for the user to make.

### Not verified here

- The floor against the real memories at other values (not measured: that would be tuning on the real set).
- The swap on a real Windows file lock: simulated through a seam on Linux (rename failures, midway and on the weights).
- The 6-round latency check has wide intervals; it shows no large regression, not equality.
