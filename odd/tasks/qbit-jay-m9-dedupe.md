# qbit-jay Phase 1 — M9: saving without duplicates

Requirement: spec `docs/qbit-jay — Especificación para el agente de código.md`, Fase 1, M9 and evaluator E4, and the «Objetivo: mejor que Engram, medido» saving row. Chosen by the user on 2026-12-02 after M4.1. Branch `feat/m9-dedupe`.

## Specs

M9 source text (verbatim):

**M9. Guardado sin duplicados** (nuevo)

- Problema: los agentes guardan varias veces lo mismo con títulos distintos; cada copia ocupa contexto y diluye la búsqueda.
- Primero el evaluador **E4 Guardado**: un corpus sintético con guardados repetidos y casi repetidos (mismo tema, distinto título) y la verdad de qué debería terminar fusionado. Métricas: duplicados que quedan, fusiones incorrectas (deben ser 0) y latencia de `mem_save`.
- Después, la mejora: detección de casi duplicados al guardar dentro del mismo proyecto y `topic_key`, reutilizando las piezas de upstream (`duplicate_count`, `mem_judge`, relaciones). Nunca fusiona en silencio contenido distinto: o actualiza el mismo tema o devuelve el candidato para que el agente decida.
- Aceptación: al menos 50 % menos duplicados en E4 frente a Engram, 0 fusiones incorrectas, p95 de `mem_save` dentro del gate.

Goal row (verbatim):

| Guardado | E4 (nuevo) | Sin pérdida (M1) y menos duplicados: ver M9 |

E4 row (verbatim):

| E4 Guardado | Si los guardados repetidos terminan en una sola memoria sin perder ni mezclar contenido | Corpus sintético con repeticiones y casi repeticiones etiquetadas | Duplicados restantes, fusiones incorrectas, p95 de `mem_save` |

- **S1** E4 first: a synthetic corpus with repeated and near-repeated saves (same topic, different title) and the ground truth of what should end up merged. Metrics: duplicates left, wrong merges (must be 0), `mem_save` latency.
- **S2** Near-duplicate detection on save within the same project and `topic_key`, reusing upstream pieces (`duplicate_count`, `mem_judge`, relations). Never silently merges different content: either updates the same topic or returns the candidate for the agent to decide.
- **S3** Acceptance: at least 50 % fewer duplicates than Engram on E4, 0 wrong merges, `mem_save` p95 within the gate (M11: at least 15 % below Engram).
- **S4** (lesson from M4.1) E4 detection rules are validated on an independently authored held-out set, never only on the corpus they were designed against.

## Tasks

- [ ] T1 (S1, S4) E4 evaluator: generator, ground truth, metrics, baseline for upstream and the fork; an independently authored held-out set. Route: worker. Commit: —
- [ ] T2 (S2, S3) Detection on save; tests; measure E4 (dev and held-out), E1/E2 unchanged, mem_save p95. Route: worker. Commit: —
- [ ] T3 Evidence, review, verifier, PR. Route: inline. Commit: —

## Log

- L1 (user, 2026-12-02): chose «Seguir con la M9 (recomendado)» — "Primero el evaluador E4 de guardados repetidos y casi repetidos; después la detección. Meta: al menos 50 % menos duplicados que Engram y 0 fusiones incorrectas, sin empeorar mem_save".
