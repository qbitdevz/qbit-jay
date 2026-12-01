# qbit-jay Phase 1 — M3: context by relevance

Requirement: spec `docs/qbit-jay — Especificación para el agente de código.md`, Fase 1, M3 (H4, H13). Chosen by the user on 2026-12-01 after M2 was archived. Branch `feat/m3-context-ranking`.

## Specs

Source text (verbatim):

**M3. Contexto por relevancia** (H4, H13)

- Problema: `FormatContext` elige solo por recencia. Acertó en el 44 % de las sesiones evaluadas; añadiendo relevancia, en el 62 %.
- Especificación:
  - Interfaz `ContextRanker` en el punto donde hoy se eligen las 20 observaciones recientes. Implementación por defecto = la de upstream.
  - Implementación de qbit-jay: candidatos = recientes + memorias que coinciden con señales del momento, ordenadas por una puntuación combinada.
  - Señales, todas locales y baratas: tokens del nombre de la rama de git (por ejemplo `feat/website-v2` ↔ `odd/website-v2/tasks`), subcarpeta de trabajo, archivos modificados en `git status`, espejos ODD activos del proyecto y un parámetro opcional nuevo `query` en `mem_context` (aditivo y compatible).
  - **Mismo presupuesto en bytes**: las memorias relevantes sustituyen a las recientes menos relevantes; nunca se añaden encima.
  - Cada memoria inyectada lleva un motivo corto ("rama", "archivo modificado", "reciente"), visible en la interfaz web; en el texto para el agente, solo si no aumenta los tokens.
  - Llamadas a git con caché y un tiempo límite (propuesta: 50 ms). Si git no está o falla, se vuelve a la recencia. El mismo ranker se aplica en todas las rutas que arman contexto: mem\_context (MCP), GET /context (HTTP, el que usan los hooks de inicio de sesión) y el contexto de compactación. En el bloque "Recent Sessions" se omiten las sesiones sin memorias ni resumen (H13); el espacio liberado se usa para memorias relevantes.
- Aceptación: en el evaluador de contexto (sección 10), al menos +10 puntos de acierto sobre la recencia; bytes inyectados ≤ línea base; p95 de `mem_context` ≤ línea base + 5 %.

- **S1** `ContextRanker` interface where the 20 recent observations are chosen today; default implementation = upstream's.
- **S2** qbit-jay ranker: candidates = recent + memories matching signals of the moment, ordered by a combined score.
- **S3** Signals, all local and cheap: git branch name tokens (e.g. `feat/website-v2` ↔ `odd/website-v2/tasks`), working subfolder, files modified in `git status`, active ODD mirrors of the project, and a new optional `query` parameter in `mem_context` (additive, compatible).
- **S4** Same byte budget: relevant memories replace the least relevant recent ones; never added on top.
- **S5** Each injected memory carries a short reason ("rama", "archivo modificado", "reciente"), visible in the web UI; in the agent text only if it does not increase tokens.
- **S6** Git calls cached with a time limit (proposal 50 ms); if git is missing or fails, fall back to recency. The same ranker applies on every context path: `mem_context` (MCP), GET /context (HTTP, used by session-start hooks) and the compaction context.
- **S7** (H13) "Recent Sessions" omits sessions without memories or summary; the freed space goes to relevant memories.
- **S8** Acceptance: in the context evaluator (section 10), at least +10 points of hit rate over recency; injected bytes ≤ baseline; `mem_context` p95 ≤ baseline + 5 %.

## Tasks

- [ ] T1 (S1, S2, S4, S5 store side, S6 fallback) `ContextRanker` in the store context path, upstream default, qbit-jay ranker with combined score inside the same byte budget, reasons carried per item. Route: worker. Commit: —
- [ ] T2 (S3, S6) Signals: git branch/status/subfolder with cache and 50 ms timeout, active ODD mirrors, `query` parameter on `mem_context` and GET /context; wire the ranker into MCP, HTTP and compaction. Route: worker (with T1, same behavior). Commit: —
- [ ] T3 (S7) Recent Sessions without empty sessions. Route: inline or with T1. Commit: —
- [ ] T4 (S5 web) Reasons visible in the dashboard/web UI context view. Route: after T1-T2. Commit: —
- [ ] T5 (S8) E1 evaluator with signals: hit rate vs recency, bytes, p95; evidence, review, PR. Route: after T1-T3. Commit: —

## Log

- L1 (user, 2026-12-01): chose "Saltear M2 y seguir con M3 (recomendado)" — "Dejo anotado en la spec que la premisa no se cumple en tu base, archivo la M2 con la medición y paso al contexto por relevancia, que sí mejora algo medible".
