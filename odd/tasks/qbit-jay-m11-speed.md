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

- [ ] T1 (S1) Profile the three operations at 10k/100k against upstream; record stage costs and the confirmed target. Route: worker. Commit: —
- [ ] T2 (S2, S3) Optimizations (indexes, query shape, caching, allocations) with E1/E2 unchanged and E3 vs Engram. Route: worker. Commit: —
- [ ] T3 (S4) Re-measure M3 relevance; covering index for its candidate lookup; decide the default. Route: worker. Commit: —
- [ ] T4 Evidence (BASELINE), UPSTREAM-DELTA/CHANGELOG, review, PR. Route: inline. Commit: —

## Log

- L1 (user, 2026-12-01): chose "Mergear la M3 opcional y hacer la M11 (recomendado)" — "El default vuelve a recencia, igual que Engram, y la relevancia queda como opción. Entran la página web y los hooks con cwd. Después la M11 acelera mem_context con el índice incluido, y se vuelve a medir para pasar la relevancia a default". Product goal (2026-12-01): «esta memoria tiene que ser mejor que la de engram, mas precisa, mejores recuperaciones y guardado, etc. mas rapida».
