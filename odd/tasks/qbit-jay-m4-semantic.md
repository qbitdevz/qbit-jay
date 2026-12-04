# qbit-jay Phase 2 — M4: semantic search (research first)

Requirement: spec `docs/qbit-jay-spec.md`, Fase 2, M4. Chosen by the user on 2026-12-04 while keeping Engram as the daily memory until qbit-jay is finished. Branch `research/m4-semantic`. This feature starts with research only; implementation is a later decision.

## Specs

M4 source text (verbatim):

**M4. Búsqueda interlingüe y semántica** (H5; decidido por el usuario)

- Hipótesis: las consultas en español fallan contra memorias en inglés, y las búsquedas por sinónimos fallan con FTS5.
- Primero medir con telemetría: tasa de búsquedas sin resultado, reformulaciones seguidas, idioma de la consulta.
- Opciones, de menor a mayor fricción y coste, a probar en este orden:
  1. **Expansión de consulta en el protocolo:** la descripción de `mem_search` pide al agente incluir términos en inglés y sinónimos. Sin infraestructura y con un coste mínimo de tokens.
  2. **Embeddings locales** en las columnas que upstream ya reservó (`embedding`, `embedding_model`), con búsqueda por similitud por fuerza bruta en Go (miles de vectores caben de sobra) y fusión con BM25 mediante Reciprocal Rank Fusion.
- Restricciones de la opción 2: sin CGO por defecto; el modelo multilingüe no puede inflar el binario (descarga opcional bajo demanda o modelo estático pequeño tipo model2vec, a evaluar con un spike); calcular embeddings en segundo plano sin bloquear `mem_save`.
- **Antes de construir la opción 2**, revisar si upstream ya está implementándola en esas columnas y alinearse con su diseño para no chocar.
- Aceptación: en el evaluador de búsqueda con consultas reales en español e inglés, recall@5 +10 puntos o más; latencia y tamaño dentro de los gates.

- **S1** Research only in this feature until the user decides: no product code. Deliverable: `docs/qbit/research/M4-semantic.md` with options, constraints and measurements, ending in a recommendation.
- **S2** Check upstream first (spec rule): has Engram (`Gentleman-Programming/engram`, any branch/PR/issue after `11521f4`) started using the reserved `embedding` / `embedding_model` columns or semantic search? Summarize and say whether to align.
- **S3** Option survey for local embeddings, pure Go / no CGO by default: static embeddings (model2vec-style, e.g. multilingual potion models), small ONNX/GGUF models via pure-Go runtimes, and anything else viable; for each: languages (es/en), binary or download size, license, memory, embedding speed per memory on this machine, query latency for brute-force cosine over 10k and 100k vectors, and how embeddings would be computed in the background without blocking `mem_save`.
- **S4** Spike measurements (throwaway code under `internal/qbit/eval` with `-tags eval` or a scratch module, never in the product): for the 1-2 best candidates, measure on E2 (search: recall@5/MRR per group, es->en, es->es, en->en) and on both held-out query sets, fused with BM25 via Reciprocal Rank Fusion, vs the current product (M4.1 tiered expansion) and vs Engram; and on E4 held-out sets for twin candidates (recall/precision vs the T4 lexical twins). Honest: no tuning on held-out sets.
- **S5** Acceptance bar to recommend building (from the spec): recall@5 +10 points or more on real Spanish/English queries vs the current product, with latency and size inside the gates (mem_search p95 at least 50 % below Engram at 10k per M4.1; binary growth bounded and stated; mem_save not blocked).

## Tasks

- [x] T1 (S1-S5) Research report with upstream check, option survey and spike measurements. Route: worker. Commit: `ae40d37`, `3f5707f` (spike, `test(eval)`), `0f435f3` (report `docs/qbit/research/M4-semantic.md`)
- [ ] T2 User decision on building M4 option 2. Route: inline. Commit: — (L3: measure on real memories first)
- [ ] T3 (L3) Real-memory query set: an independent author samples memories from a read-only copy of the user's Engram DB and writes Spanish and English queries, stored OUTSIDE the repo (private data never committed). Route: worker. Commit: —
- [ ] T4 (L3, S4, S5) Measure product vs product+embeddings (the E2-chosen fusion, no retuning) on the real-memory set; commit only aggregate numbers. Route: worker. Commit: —

## Log

- L1 (user, 2026-12-04): «M4: búsqueda semántica, investigación primero (recomendado)» — "Es lo que más mejora la memoria: paráfrasis y traducciones que hoy fallan en búsqueda y gemelas. Primero un informe corto: opciones de embeddings locales (sin internet, sin costo), tamaño del binario, velocidad, y una medición en E2/E4 contra lo actual. Recién con eso decidimos si se implementa". Context: the user keeps Engram as the daily memory until qbit-jay is finished and polished ("voy a seguir con engram hasta finalizar y pulir todo.. así que continuemos").
- L2 (worker, 2026-12-04): T1 done, research only. **Verdict: the S5 bar is not met; recommendation: do not build option 2 as a default now.** Upstream (S2): `main` is still `11521f4`; the reserved columns are unused; one draft, PR #2006 (Ollama-only, explicit `engram embed`, JSON cache, semantic-only, no fusion), unmerged: align on the boundaries (opt-in, local-only columns, model identity), not on format or search shape. Spike (S4, potion-multilingual-128M, pure Go, verified against Python model2vec; 10,000 memories): best fusion RRF(product M4.1 tiers, embeddings) vs the shipped product, recall@5: **E2 +1.6, held-out +1.6, held-out 2 +9.6** points (pooled about +3.7; bar +10); embeddings alone -5.6 / -6.4 / +1.6; multilingual-e5-small in pure Go +0.7 / -0.8 / +1.2 (cross-language bias, 134 ms per memory, 32 ms per query). E4 twins: no gain over T4 at the floor chosen on dev (post-hoc +2 to +5 of the 6 missed strays at about the same precision). Cost: embedding stage 0.5-0.6 ms p50, fused M11 p95 -56.8 % and -47.1 % against Engram in two quick sessions (gate 50 %: at the edge); binary +45 KB (+0.19 %), model a 128 MB (int8) to 512 MB download; embedding 3.9 ms per memory in the background. If the user decides yes (T2): opt-in, download on demand, own binary format in the reserved columns, background worker, RRF or append behind the M4.1 pipeline; first measure real queries and re-run the 20-round gate.
- L3 (user, 2026-12-04): after T1 (+1.6 to +9.6 recall@5, bar +10 not met on synthetic data), chose «Medir con tu memoria real primero (recomendado)» — "Copiar ~/.engram a una carpeta temporal (solo lectura, nada sale de tu máquina), que otro worker escriba consultas reales en español e inglés sobre esas memorias sin ver los resultados, y medir producto vs producto+embeddings. Si ahí llega a +10 puntos se construye (opcional, modelo descargado aparte); si no, se archiva". Copy made by the parent with the SQLite backup API from a read-only connection: `%TEMP%/m4real/engram-copy.db` (3,412 live memories, 68 projects). Rule: memory text and queries stay outside the repo; only aggregate numbers are committed.
