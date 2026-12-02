# qbit-jay Phase 1 — M11: speed

Requirement: spec `docs/qbit-jay — Especificación para el agente de código.md`, Fase 1, M11 and the «Objetivo: mejor que Engram, medido» table (approved 2026-12-01, PR #37). Follows M3 (PR #38), whose relevance ranker stays opt-in until the shared queries are fast enough. Branch `feat/m11-speed`.

## Specs

Source text (verbatim):

**M11. Velocidad** (nuevo)

- Perfilar `mem_save`, `mem_search` y `mem_context` sobre los corpus de E3 (10.000 y 100.000 memorias), identificar dónde se va el tiempo y bajar el p95 sin cambiar resultados (los evaluadores E1 y E2 no pueden empeorar).
- Aceptación: la meta de velocidad de la tabla «Objetivo».

Goal row (verbatim):

| Velocidad | E3 | p95 de `mem_save`, `mem_search` y `mem_context` a 10.000 memorias al menos 10 % por debajo de Engram (meta a confirmar tras perfilar, M11); arranque y tamaño del binario sin empeorar |

- **S1** Profile `mem_save`, `mem_search` and `mem_context` on the E3 corpora (10,000 and 100,000 memories) and record where the time goes.
- **S2** Lower p95 without changing results: E1 and E2 must not get worse (byte-identical outputs where behavior is unchanged).
- **S3** Acceptance: p95 of `mem_save`, `mem_search` and `mem_context` at 10,000 memories at least 10 % below Engram (target to confirm after profiling); startup and binary size not worse.
- **S4** (from M3 L12-L13) With the faster shared queries, re-measure the opt-in relevance ranker (E1 hit rate at 10,000 and `mem_context` p95 vs Engram) and decide whether it can become the default.

## Tasks

- [x] T1 (S1) Profile the three operations at 10k/100k against upstream; record stage costs and the confirmed target. Route: worker. Commit: the `test(eval)` commit that adds L2. **Target proposed, not yet confirmed (L2).**
- [ ] T2 (S2, S3) Optimizations (indexes, query shape, caching, allocations) with E1/E2 unchanged and E3 vs Engram. Route: worker. Commit: —
- [ ] T3 (S4) Re-measure M3 relevance; covering index for its candidate lookup; decide the default. Route: worker. Commit: —
- [ ] T4 Evidence (BASELINE), UPSTREAM-DELTA/CHANGELOG, review, PR. Route: inline. Commit: —

## Log

- L1 (user, 2026-12-01): chose "Mergear la M3 opcional y hacer la M11 (recomendado)" — "El default vuelve a recencia, igual que Engram, y la relevancia queda como opción. Entran la página web y los hooks con cwd. Después la M11 acelera mem_context con el índice incluido, y se vuelve a medir para pasar la relevancia a default". Product goal (2026-12-01): «esta memoria tiene que ser mejor que la de engram, mas precisa, mejores recuperaciones y guardado, etc. mas rapida».
- L2 (evidence, 2026-12-01; T1): profile of `mem_save`, `mem_search` and `mem_context` at 10,000 and 100,000 memories, store level and MCP handler in process, fork `ec68056` against upstream `11521f4`, interleaved, 3 rounds, same machine (WSL2). Full tables, pprof stages with file:line, EXPLAIN QUERY PLAN and the scratch experiments are in `docs/qbit/BASELINE.md` (section "M11: speed profile"). Tools: `scripts/qbit/m11-profile.sh`, `scripts/qbit/m11/aggregate.py`, `internal/qbit/eval/m11*.go` (`-tags eval`), a SQL tracing shim kept as `scripts/qbit/m11/store_sqltrace.go.txt` (copied into scratch trees only), `e3latency -data-dir`.
  - Finding 1: **fork and upstream are the same speed**: every p50/p95 gap is inside the round spread and changes sign between sizes (10,000 p95 fork / upstream, ms, MCP: save 113.4 / 111.7, search 40.4 / 40.9, context 34.7 / 34.2; 100,000: 537.5 / 549.6, 186.2 / 192.1, 315.0 / 348.7). The fork is not faster than Engram yet.
  - Finding 2: all the time is inside SQLite (98 % of CPU in `sqlite3_step`; JSON, formatting, GC, fence each under 2 %). `mem_context`: three statements that read and sort every row of the project (`store.go:4456`, `5018`, `4966`) plus the stats `GROUP BY` and `COUNT(*)` (`mcp.go:2295`): no index provides `datetime(created_at) DESC, id DESC` filtered by `pinned`. `mem_search`: FTS5 ranks every match across many small segments (`store.go:6577`). `mem_save` through MCP: 85 % is `FindCandidates` (`relations.go:441`), the same FTS5 cost plus a Go function called per row from SQL (82 % of allocated bytes), not the insert (0.3 ms).
  - Finding 3 (scratch experiments on copies, nothing committed): four partial indexes cut `mem_context` p95 by 49 % (store) and 56 % (MCP) at 10,000 and 46 % / 58 % at 100,000, for +5-6 % database size and a write cost of 0 to +10 % p95 (not isolated); the M3 relevance path with git signals + query then runs at -23 % against upstream recency at 10,000 (15.96 against 20.76 ms) and -48 % at 100,000, where without indexes it was +24 % and -7 %; the L12 covering index alone is -21 % on everything. FTS5 `optimize` cut `mem_search` p95 by 69-71 % and MCP `mem_save` by 17 % at 10,000 (+9 % database).
  - Startup and size: binary 23,781,538 B against 22,962,338 B (+3.6 %); MCP start equal (21.9 / 21.8 ms p50 at 10,000, 86.3 / 87.5 at 100,000, growing with the database in both); CLI `version` +4 %; RSS after `initialize` +12 % (22.3 against 19.9 MB). The fork is already slightly larger than Engram.
  - Ranked opportunities (gain, risk, results): (1) context-path indexes: -49 to -58 % `mem_context`, low risk, results unchanged; (2) FTS5 segment merge policy: -70 % `mem_search`, -17 % `mem_save`, medium (policy, cost at 100,000 unmeasured), results unchanged; (3) `recentSessions` rewrite: the largest remaining stage after (1) (54-60 ms of ~100 at 100,000), medium; (4) `FindCandidates` cost: up to -50 % more on `mem_save`, high risk (conflict-detection contract), results could change; (5) `user_prompts(project, created_at)` index, low; (6) page cache / `mmap_size`, hypothesis; (7) fence `stat`, not worth it.
  - **Proposed S3 target (to confirm), p95 at 10,000 memories against upstream measured in the same session, MCP handler level, 3 interleaved rounds, medians:** `mem_context` at least 40 % below (indexes alone gave 56 %); `mem_search` at least 50 % below (FTS merge gave 69 %; needs a policy that survives continued writes); `mem_save` at least 15 % below (FTS merge gave 17 %, so this one has no margin without #4 or a cost-only change to the candidate query). Report the same at 100,000, not gated. Gates: E1 and E2 outputs byte-identical (or not worse where the evaluators allow), and the stdio `e3latency` p95 at 10,000 must agree in sign with the handler-level numbers. "A 10 % gate" from the goal row is far above the round noise (about 5-14 % between fork and upstream), so the raised numbers can be decided with 3 rounds; a bare 10 % on `mem_save` could not.
  - Decision needed: "startup and binary size not worse" (S3). Today the fork is +3.6 % binary, +12 % RSS and +4 % CLI start against Engram, before any M11 change, and the proposed indexes and FTS merge add +5-9 % database size. Options: (a) not worse than the fork before M11 (`ec68056`) and inside the old +10 % gate against Engram (recommended: it is checkable and keeps the goal's intent); (b) not worse than Engram, which fails today and needs work on size and RSS first. The 100,000-memory migration time for new indexes is also unmeasured and affects the choice.
  - Unverified: stdio MCP latency in this session (only startup was run through stdio); E1/E2 on any build with the indexes or the merge (results unchanged is argued, not tested); the M3 hit rate with the indexes; the cost of building the indexes and of `optimize` on a 100,000 database; whether the FTS gain survives continued writes (230 saves after the merge kept it); the E1-style database with indexes; `store.New` statements behind the 74 ms open at 100,000; page-cache sizing; one machine, WSL2 on ext4, no Windows-native or macOS numbers; the profiles are of the eval test binary (same store code) and the corpus is synthetic.
- L3 (user, 2026-12-02): answers to the target questions: «Las propuestas (recomendado)» — mem_context at least 40 %, mem_search at least 50 % and mem_save at least 15 % below Engram (p95 at 10,000, MCP handler, 3 interleaved rounds, E1 and E2 unchanged); «Contra qbit-jay de hoy (recomendado)» — startup and binary size not worse than before M11 and within +10 % of Engram; «Sí, automática y medida» — FTS compaction runs automatically in the background, with its cost and persistence measured. The spec's goal row and M11 were updated accordingly.
