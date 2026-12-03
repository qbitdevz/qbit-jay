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
- L2 (worker, 2026-12-02): T1 evaluator E4 built, no product change (S1, and the S4 loader). Design: `internal/qbit/eval/e4_gen.go` (generator and ground truth), `e4_run.go` (replay through the MCP `mem_save` handler, `ScoreE4`), `e4_heldout.go` (fixture schema, loader, fingerprint), tests `e4_test.go`, `e4_heldout_test.go`; `scripts/qbit/e4-baseline.sh` and `e4-aggregate.py`; results and design in `docs/qbit/BASELINE.md` ("E4: saving without duplicates"). The dev stream is 354 saves of 151 memories (203 merges possible) with exact, retitled, paraphrased, edited, updated and translated repeats, lookalike memories (same component, other aspect, subject or cause, and topic_key collisions), twins in another scope or project, English and Spanish, five `topic_key` behaviours. Baseline, upstream `11521f4` and the fork identical on every run: **64 duplicates left (31.5 %), 12 wrong merges (all topic_key collisions of lookalikes, silent overwrites), 12 memories with their latest facts lost**, candidate recall 87.5 % and precision 32.2 %; `mem_save` p95 27.5 ms upstream, 31.3 ms fork (2,000 background rows, a hypothesis only for the gap). So S3 means at most 32 duplicates left and 0 wrong merges on this stream. Open for T2: whether a same-`topic_key` save of a different memory counts as an update or a wrong merge is a labelling choice (reported separately as `lookalike_collide`). **S4 is not closed**: `internal/qbit/eval/testdata/e4_heldout.json` is committed empty with its schema, loader (tests skip while empty) and authoring rules in `testdata/README.md`; a second worker, who must not read the detection code or the E4 generator, has to fill it before any detection rule is judged.
- L3 (user, 2026-12-03): for a save whose topic_key already exists but whose content is about something else (the 12 `lookalike_collide` cases), chose «Guardar y avisar (recomendado)» — "Se actualiza como hoy (compatible con Engram y con los agentes), pero se guarda la versión anterior y la respuesta de mem_save avisa que el contenido cambió mucho, para que el agente decida si era otra memoria".
