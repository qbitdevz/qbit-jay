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

- [ ] T1 (S1-S5) Research report with upstream check, option survey and spike measurements. Route: worker. Commit: —
- [ ] T2 User decision on building M4 option 2. Route: inline. Commit: —

## Log

- L1 (user, 2026-12-04): «M4: búsqueda semántica, investigación primero (recomendado)» — "Es lo que más mejora la memoria: paráfrasis y traducciones que hoy fallan en búsqueda y gemelas. Primero un informe corto: opciones de embeddings locales (sin internet, sin costo), tamaño del binario, velocidad, y una medición en E2/E4 contra lo actual. Recién con eso decidimos si se implementa". Context: the user keeps Engram as the daily memory until qbit-jay is finished and polished ("voy a seguir con engram hasta finalizar y pulir todo.. así que continuemos").
