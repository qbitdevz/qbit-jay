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

- [ ] T1 (S1-S5) Design and measure options on E2 before choosing: (a) protocol-only expansion (agent adds English terms; simulated in E2 by an expansion step), (b) local server expansion (bilingual dev-vocabulary table, stemming/accent folding), (c) both. Route: worker. Commit: —
- [ ] T2 Implement the chosen option with tests (E2 fixture unchanged), docs, agent/tool contract update if the description changes. Route: worker. Commit: —
- [ ] T3 Evidence (E2 before/after vs Engram, E3), review, PR. Route: inline. Commit: —

## Log

- L1 (user, 2026-12-02): chose «M4.1 Búsqueda en español (recomendado)» — "Hoy las búsquedas en español sobre memorias en inglés recuperan 0 %. Meta: al menos 50 % de recall@5 sin empeorar el mismo idioma. Es la mejora de precisión más grande que tenemos medida".
