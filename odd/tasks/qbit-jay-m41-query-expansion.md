# qbit-jay Phase 1 — M4.1: query expansion (Spanish queries over English memories)

Requirement: spec `docs/qbit-jay — Especificación para el agente de código.md`, Fase 1, M4.1 (moved from Fase 2 M4 option 1 by the user, PR #37), and the «Objetivo: mejor que Engram, medido» recovery row. Chosen by the user on 2026-12-02 after M11. Branch `feat/m41-query-expansion`.

## Specs

M4.1 source text (verbatim):

**M4.1. Expansión de consulta, adelantada a la Fase 1** (H5)

- Motivo: E2 ya demuestra el problema sin esperar telemetría: las consultas en español contra memorias en inglés recuperan 0 % (`docs/qbit/BASELINE.md`).
- Alcance: solo la opción 1 de M4 (expansión de consulta en la descripción de `mem_search` y, si hace falta, una expansión local barata en el servidor). Los embeddings de M4 opción 2 siguen en la Fase 2, decididos con datos.
- Aceptación: la meta de recuperación de la tabla «Objetivo»; sin empeorar recall@5 en consultas del mismo idioma; latencia dentro del gate de E3; el coste en tokens de la descripción no crece más de un 10 %.

Goal row (verbatim):

| Recuperación | E2 | recall@5 y MRR iguales o mejores en consultas del mismo idioma; consultas en español contra memorias en inglés de 0 % a al menos 50 % de recall@5 (M4.1) |

M4 context (verbatim, for option 1 and the constraints):

**M4. Búsqueda interlingüe y semántica** (H5; decidido por el usuario)

- Hipótesis: las consultas en español fallan contra memorias en inglés, y las búsquedas por sinónimos fallan con FTS5.
- Primero medir con telemetría: tasa de búsquedas sin resultado, reformulaciones seguidas, idioma de la consulta.
- Opciones, de menor a mayor fricción y coste, a probar en este orden:
  1. **Expansión de consulta en el protocolo:** la descripción de `mem_search` pide al agente incluir términos en inglés y sinónimos. Sin infraestructura y con un coste mínimo de tokens.
  2. **Embeddings locales** en las columnas que upstream ya reservó (`embedding`, `embedding_model`), con búsqueda por similitud por fuerza bruta en Go (miles de vectores caben de sobra) y fusión con BM25 mediante Reciprocal Rank Fusion.
- Restricciones de la opción 2: sin CGO por defecto; el modelo multilingüe no puede inflar el binario (descarga opcional bajo demanda o modelo estático pequeño tipo model2vec, a evaluar con un spike); calcular embeddings en segundo plano sin bloquear `mem_save`.
- **Antes de construir la opción 2**, revisar si upstream ya está implementándola en esas columnas y alinearse con su diseño para no chocar.
- Aceptación: en el evaluador de búsqueda con consultas reales en español e inglés, recall@5 +10 puntos o más; latencia y tamaño dentro de los gates.

- **S1** Only M4 option 1: query expansion in the `mem_search` description and, if needed, a cheap local expansion in the server. Embeddings stay in Fase 2.
- **S2** Acceptance: Spanish queries over English memories go from 0 % to at least 50 % recall@5 (E2).
- **S3** Same-language recall@5 and MRR not worse than Engram (E2).
- **S4** Latency within the E3 gate (M11 targets keep holding).
- **S5** The `mem_search` description's token cost grows at most 10 %.

## Tasks

- [x] T1 (S1-S5) Design and measure options on E2 before choosing: (a) protocol-only expansion (agent adds English terms; simulated in E2 by an expansion step), (b) local server expansion (bilingual dev-vocabulary table, stemming/accent folding), (c) both. Route: worker. Commit: `test(eval): measure M4.1 query-expansion options on E2` (this commit; measurement only, results in L2 and `docs/qbit/BASELINE.md`, section "M4.1: query expansion, options measured")
- [x] T2 Implement the chosen option with tests (E2 fixture unchanged), docs, agent/tool contract update if the description changes. Route: worker. Commit: `ac19ecf` (A, function words), `cb0e527` and `b34ad72` (B, tiered expansion; the second one meets the S4 gate), `13159b4` (A corrected for `any` mode, L8/L9); PR #42 follow-ups `6295a32`, `fc149ad`, `621f75c`, `182f94a` (L10); review follow-ups `02fc36c` and `06a719f` (L11); docs and Log in the commits after them
- [ ] T3 Evidence (E2 before/after vs Engram, E3), review, PR. Route: inline. Commit: —

## Log

- L1 (user, 2026-12-02): chose «M4.1 Búsqueda en español (recomendado)» — "Hoy las búsquedas en español sobre memorias en inglés recuperan 0 %. Meta: al menos 50 % de recall@5 sin empeorar el mismo idioma. Es la mejora de precisión más grande que tenemos medida".
- L2 (T1 result, 2026-12-02, measured; details and tables in `docs/qbit/BASELINE.md`, section "M4.1: query expansion, options measured"). E2 at 10,000 memories, default match mode, recall@5 / MRR. The same-language rows of upstream and the current fork are identical (upstream `11521f4` re-run).

  | Option | es→en | es→es | en→en | S2 | S3 | S4 (p95 vs Engram, M11 workload, gate -50 %) | S5 |
  | --- | --- | --- | --- | --- | --- | --- | --- |
  | Current fork = upstream | 0.0 % / 0.000 | 73.5 % / 0.672 | 69.6 % / 0.640 | no | n/a | -64.6 % | n/a |
  | (a) protocol, description as drafted (a1) | 0.0 % / 0.000 | 43.8 % / 0.372 | 69.6 % / 0.640 | no | no | same as fork | +102 % appended, +5.3 % rewritten |
  | (a) protocol, agent also uses keywords (a1k) | 71.0 % / 0.496 | 90.1 % / 0.774 | 69.6 % / 0.640 | yes, if the agent follows three hints | aggregate yes; es keywords MRR 0.901 to 0.745 | same; E2 mix -2.9 % | +124 % appended, +8.2 % rewritten |
  | (a) protocol, English only (a3) | 63.8 % / 0.592 | 13.6 % / 0.105 | 69.6 % / 0.640 | yes | no | same | -15.2 % rewritten |
  | (b) server, sparse append | 79.7 % / 0.582 | 96.3 % / 0.897 | 84.1 % / 0.781 | yes | yes, 0 lost | -55.7 % | 0 % |
  | (b) server, blend | 79.7 % / 0.647 | 95.7 % / 0.876 | 84.1 % / 0.789 | yes | es keywords MRR -0.036 | -63.5 % | 0 % |
  | (b) server, tiered | 94.2 % / 0.665 | 98.8 % / 0.912 | 99.3 % / 0.905 | yes | yes | -51.0 % | 0 %; zero results 44.0 % to 0.2 % |
  | (c) both (a1k + b) | 71.0 % / 0.496 | 90.1 % / 0.774 | 84.1 % / 0.781 | yes | as a1k | -51.4 %; E2 mix -1.5 % | as (a) |

  Recommendation: **(b), server side, sparse-append policy** (the store's own results first and untouched, expansion-only hits after, only when fewer than five were found): it meets S2-S5 without depending on the agent, same-language results cannot get worse (the original results are a prefix; measured 0 lost, 57 gained), the description does not change (S5 = 0 %), and the M11 latency gate holds (-55.7 % against Engram, gate -50 %). Protocol-only swings from 0 % to 71 % with agent compliance (it must use keywords, add English terms and set `match_mode any`), breaks Spanish memories when the agent writes English, and fails S5 if "the description" is read literally (+102 % appended; only a rewrite shorter than today's text stays under 10 %). (c) is slower and, at 10,000, no better than (b). Blend is the fallback if latency becomes a problem; tiered needs the user's decision because empty results become filled results.
  Two findings that shape T2: (1) any query word under three letters (`de`, `la`, `we`, `in`) sends `mem_search` to a recency-ordered `LIKE` scan instead of bm25 (59.6 % of E2 queries), and function words must all match under AND; dropping them alone lifts es→es from 73.5 % to 93.2 % and en→en from 69.6 % to 84.1 %. (2) The trigram index already folds accents.
  Not verified: the vocabulary (218 entries) was written after reading the Spanish E2 queries, so 79.7 % is not held out (58.0 % without idioms; 83.4 % of the Spanish content words are covered); the agent step is simulated by the same model family that wrote the fixture; latency is store level, 10,000 memories, one machine (not MCP, not 100,000, not a real database), with append at the edge of the gate in one session (-50.4 %); tokens are characters divided by four, no tokenizer. Fixture `internal/qbit/eval/testdata/m41_agent_expansions.json` (fingerprinted); E2 fixture and fingerprint untouched.
- L3 (user, 2026-12-02): chose «Sí, validando primero sin sesgo (recomendado)» for option (b) sparse-append — "Antes de implementar mido con consultas nuevas que la tabla no vio. Solo sigo si da al menos 50 % en español sobre memorias en inglés"; and «Sí, dentro de la M4.1 y medido (recomendado)» for the short-word/function-word issue — "En un commit aparte, verificando con E2 que mejora y que ninguna consulta pierde su resultado, y cuidando la latencia".
- L4 (gate, 2026-12-02, measured): **FAILED, T2 stopped before implementing.** Held-out set `e2_heldout_queries.json` (`8e2d14f`, independent worker, 150 es→en, 50 es→es, 50 en→en), table and code exactly as in `17d1f23`, 10,000 memories, default mode, recall@5 / MRR:

  | Variant | es→en | es→es | en→en |
  | --- | --- | --- | --- |
  | Current fork = upstream | 0.0 % / 0.000 | 40.0 % / 0.372 | 52.0 % / 0.520 |
  | (b) sparse append | **46.0 % / 0.402** | 74.0 % / 0.636 | 68.0 % / 0.670 |
  | (b) blend | 46.0 % / 0.418 | 80.0 % / 0.720 | 68.0 % / 0.660 |
  | (b) tiered (OR fill, needs a decision) | 84.7 % / 0.658 | 80.0 % / 0.700 | 98.0 % / 0.950 |

  46.0 % < 50 % (E2 said 79.7 %: the table was not held out). No query lost its top-5 result. The table covers 51.1 % of the Spanish content words of the cross queries; the real gaps are everyday Spanish words and inflections (`lento`, `muertos`, `rechazo`, `credenciales`, `horario`, `rotar`, `roto`, `transacciones`, `valores`, `viejos`, `ciclo`, `salud`, `política`, ...; full list in `docs/qbit/BASELINE.md`, "M4.1 gate"). Options: (1) grow the table and validate on a new held-out set; (2) tiered policy, 84.7 % with the same table, but empty results become filled results; (3) protocol hint plus keywords, not measured here; (4) embeddings, Fase 2; (5) ship only the function-word fix (A), which the user approved separately (es→es 40.0 % to 58.0 %, en→en 52.0 % to 54.0 % on the held-out set). T2 (A) and (B) not started; waiting for the user's choice.
- L5 (user, 2026-12-02): chose «"Tiered" marcando aproximados (recomendado)» — "Los originales primero, después la expansión con todas las palabras y como relleno la de cualquier palabra, cada resultado de relleno marcado como coincidencia aproximada. Junto con (A). Se mide la velocidad y se valida con otro set de consultas nuevas".
- L6 (T2 result, 2026-12-02, measured; tables in `docs/qbit/BASELINE.md`, "M4.1 implemented"). (A) `ac19ecf`: function words and the punctuation around words are dropped before the query is built; (B) `cb0e527` + `b34ad72`: when the query as written returns 0 or 1 results, `expanded` (only if the vocabulary translated a word) then `approximate` results are appended up to the limit, marked in the HTTP JSON (`match`), the structured MCP results, the MCP text and the CLI line; `QBIT_JAY_SEARCH_EXPAND=auto|off` (ENGRAM_ fallback), description and input schema unchanged, contract regenerated. 10,000 memories, `all` mode, recall@5 / MRR before → after:

  | Group | Before | After |
  | --- | --- | --- |
  | E2 es→en | 0.0 % / 0.000 | **78.3 % / 0.591** |
  | E2 es→es | 73.5 % / 0.672 | 98.8 % / 0.915 |
  | E2 en→en | 69.6 % / 0.640 | 99.3 % / 0.908 |
  | Held-out es→en | 0.0 % / 0.000 | **82.7 % / 0.642** |
  | Held-out es→es | 40.0 % / 0.372 | 88.0 % / 0.823 |
  | Held-out en→en | 52.0 % / 0.520 | 98.0 % / 0.940 |
  | Zero results, E2 / held-out | 44.0 % / 74.0 % | 0.2 % / 0.8 % |

  No query lost its top-5 result (0 of 1,400 query/mode pairs). Marked share of returned results: E2 4.0 % expanded, 77.3 % approximate; held-out 10.1 % and 82.4 %. S4: the first version (expand whenever under the limit) failed the gate (M11 workload p95 -33 %, -46 % after cheaper queries, gate -50 %); profile: the tier queries are about a third of the search each. Shipped trigger 0 or 1 results: **-60.0 % / -58.8 %** against Engram in two sessions (13.5 / 15.5 ms against 33.8 / 37.6); on the E2 workload (not a gate) p95 is 32-35 % above Engram's (54.9-59.8 ms against 41.6-44.4), `off` removes it. Checks: build, vet, `internal/qbit`, `internal/mcp`, `internal/server` pass; `internal/store` and `cmd/qbit-jay` have 1 and 6 failures that also occur on the tree before (A) in the same WSL environment; deadcode ratchet: no new unreachable functions. Not verified: the second held-out set (the parent runs it), MCP-level latency, 100,000 memories, a real database, the precision of the approximate results (77-82 % of what is appended).
- L7 (final validation, 2026-12-02, measured; tables in `docs/qbit/BASELINE.md`, "M4.1 second held-out set and precision of the appended results"). Second independent held-out set (`e2_heldout2_queries.json`, `722ec67`; 150 es→en, 50 es→es, 50 en→en), vocabulary and product exactly as shipped. Recall@5 / MRR (zero results), 10,000 memories, `all` mode:

  | Group | Upstream | (A) only | (A)+(B) |
  | --- | --- | --- | --- |
  | es→en | 0.0 % / 0.000 | 0.7 % / 0.007 (84.7 %) | **65.3 % / 0.479** (0.0 %) |
  | es→es | 4.0 % / 0.040 | 14.0 % / 0.140 (80.0 %) | 66.0 % / 0.525 (0.0 %) |
  | en→en | 20.0 % / 0.185 | 24.0 % / 0.220 (74.0 %) | 94.0 % / 0.847 (4.0 %) |
  | Overall | 4.8 % / 0.045 | 8.0 % / 0.076 (81.6 %) | 71.2 % / 0.562 (0.8 %) |

  **S2 holds on unseen queries (65.3 % ≥ 50 %), but lower than E2 (78.3 %) and the first held-out set (82.7 %)**: the vocabulary covers 49.1 % of this set's Spanish content words. Marked share of returned results: 4.8 % expanded, 90.5 % approximate. No-loss: `all` mode 0 lost in every step; **`any` mode: 2 queries lost their top-5 result in (A)** (`decisión sobre CORS en el pipeline de analítica` rank 1 to 9; `preferimos Nginx para restablecer contraseñas` rank 4 to outside the top 10; caused by dropping function words from an OR query, not by (B)); 2 of 1,900 query/mode pairs over the three sets, none in `all` mode. Not fixed (no product change in this step); an owner decision if `any` mode must have no loss at all.

  Precision of appended results, **proxy** (share sharing the target memory's generator topic; random baseline = same-project share, about 2.5 %): `expanded` 46.4 % / 50.4 % / 55.9 % (E2 / first / second held-out), 19-22x the baseline; `approximate` 34.2 % / 30.4 % / 38.4 %, 12-15x. So both tiers beat a random pick by an order of magnitude, `expanded` clearly better than `approximate`, but 60-70 % of the approximate results (90 % of what is appended on the second set) are of another topic: treat `approximate` as "maybe". Relevance to the query text was not judged by anyone; latency not re-measured (no product change since `1ced591`).
- L8 (user, 2026-12-02): chose «Aceptarlo y anotarlo (recomendado)» for the E2-workload latency (+32–35 % vs Engram when the expansion fires often; mitigated by QBIT_JAY_SEARCH_EXPAND=off) — documented in DOCS.md and BASELINE; and «Sí, corregirlo antes del PR (recomendado)» for `any` mode: "Ajustar (A) para que en modo `any` no cambie el ranking de lo que ya encontraba, y volver a verificar las 1.900 combinaciones".
- L9 (fix result, 2026-12-02, measured; `docs/qbit/BASELINE.md`, "M4.1 `any` mode"). `13159b4`: in `match_mode any` the query is built exactly as before M4.1 (`searchTextFor`); `all` keeps the function-word cleaning. Both losses reproduced first as RED tests (rank 1 to 9 each: the short word `en` changed the path from the recency scan to bm25; `para` was a ranking term). Narrower options (clean only when the path does not change) fix only the first query; an OR query returns the limit almost always, so dropping a word can only re-rank. **0 of 1,900 query/mode pairs lose a top-5 result** (E2, first and second held-out, both modes, against the tree before (A)); `any` is again identical to upstream, so the any-mode gain of (A) is gone (E2 any 37.1 % instead of 70.9 %, first held-out 12.4 % instead of 51.6 %, second 6.8 % instead of 44.8 %). `all` mode unchanged: es→en 78.3 % / 82.7 % / 65.3 % (E2 / first / second held-out), overall 86.2 % / 86.8 % / 71.2 %. S4 at 10,000 memories, M11 workload p95 against Engram: **-59.6 % and -58.3 %** (14.9 / 14.6 ms against 36.8 / 34.9); E2 workload about +30 % (57.0 / 58.6 against 43.9 / 45.1), accepted (L8) and documented in DOCS.md with the `off` mitigation. Build, vet, `internal/qbit`, `internal/mcp`, `internal/server` pass; the 7 known environment failures in `internal/store` (1) and `cmd/qbit-jay` (6) are unchanged and also occur before (A); deadcode ratchet clean.
- L10 (PR #42 CI and review follow-ups, 2026-12-02; tables in `docs/qbit/BASELINE.md`, "M4.1 PR review and CI follow-ups"). CI: `6295a32` lint QF1002 (tagged switch); `fc149ad` the embedded vocabulary pinned to `eol=lf` (content and hash unchanged). Slice A `621f75c`: the function-word list no longer drops negations, modals, auxiliaries that are verbs, ordering words or a lone `i` (`no, not, without, can, may, will, do, have, over, under, before, after, sin, bajo, ni, ya, más`, and the `decidimos`-type verbs): `not found` stays `not found`; tests pin dropped and kept words; the `Clean` comment and test label say "same words, single spaces"; a closing bracket with its opener in the word stays (`f()`). Slice B and verifier `182f94a`: a failing expansion tier is logged once per error kind; cancelled-context branch tested; the 768-term cap now applies to the query as written, so `"tiempo de espera " × 3000` is `ErrFTSQueryTooLarge` again in every mode, and queries over the cap are not expanded; DOCS.md notes that the HTTP full-format `rank` is a real bm25 value for queries that used to fall to the substring scan. Re-measured: **0 of 1,900 query/mode pairs lose a top-5 result**; `all` mode overall recall@5 E2 85.8 % (was 86.2), first held-out 86.8 % (same), second 70.8 % (was 71.2), es→en unchanged (78.3 / 82.7 / 65.3 %); M11 p95 against Engram **-61.8 % and -58.0 %** (14.6 / 14.9 ms against 38.3 / 35.6), E2 workload +24 / +28 %. Build, vet, `internal/qbit`, `internal/mcp`, `internal/server` pass; the 7 known environment failures unchanged; deadcode ratchet clean; `golangci-lint` run locally reports 88 findings, none in this branch's lines. Not verified: CI's own lint job and a fresh Windows checkout.
- L11 (review of the PR #42 follow-ups, 2026-12-02). `02fc36c`, `06a719f`: (1) the expansion-tier failure log is per Store and keyed by one of five classes (busy, io, fts-syntax, timeout, other) derived from the error, never by its text; it logs at most once per class per 10 minutes with the number of failures suppressed since the last line, and prints the class and a sanitized error (quoted text removed, 120 runes), so the state is bounded, holds no query text and a later outage of the same class is logged again. (2) Tests: classification, sanitizing, once per class and interval with an injected clock, re-logging after the interval, no query text and at most five classes under twenty different messages, independence between stores; they pass under `-count=3` and `-shuffle=on`. (3) `trimWord` counts brackets once (linear): a 100 KB bracket token takes milliseconds instead of ~200 ms, and a differential test against the old quadratic definition over 50,000 random words gives identical output, so `Clean`'s output did not change for any query and the 1,900-pair no-loss check was not re-run (last result: 0 lost). (4) The eval parity test reads the product's function-word list from its source to check it is a subset of the measured list and fails when fewer than 90 % of the queries are compared (912 of 950 now); the misnamed helper is `productFunctionWords`. WSL Linux-fs copy: build, vet, `internal/qbit/...` (`-count=2`), the search/expand store tests (`-count=2 -shuffle=on`) pass; the full `internal/store` run has only the known `TestStartupCancellationOwnedLockEOF`; deadcode ratchet clean (after removing a test-only accessor it flagged).

