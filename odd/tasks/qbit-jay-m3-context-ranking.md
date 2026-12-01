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

- [x] T1 (S1, S2, S4, S5 store side, S6 fallback) `ContextRanker` in the store context path, upstream default, qbit-jay ranker with combined score inside the same byte budget, reasons carried per item. Route: worker. Commit: `104dfbf`
- [x] T2 (S3, S6) Signals: git branch/status/subfolder with cache and 50 ms timeout, active ODD mirrors, `query` parameter on `mem_context` and GET /context; wire the ranker into MCP, HTTP and compaction. Route: worker (with T1, same behavior). Commit: `0843eab`
- [x] T3 (S7) Recent Sessions without empty sessions. Route: inline or with T1. Commit: `104dfbf` (store code is shared with T1)
- [ ] T4 (S5 web) Reasons visible in the dashboard/web UI context view. Route: after T1-T2. Commit: —
- [ ] T5 (S8) E1 evaluator with signals: hit rate vs recency, bytes, p95; evidence, review, PR. Route: after T1-T3. Commit: —

## Log

- L1 (user, 2026-12-01): chose "Saltear M2 y seguir con M3 (recomendado)" — "Dejo anotado en la spec que la premisa no se cumple en tu base, archivo la M2 con la medición y paso al contexto por relevancia, que sí mejora algo medible".
- L2 (decision, 2026-12-01): default ranker is **relevance**; `QBIT_JAY_CONTEXT_RANKER=recency` restores upstream (nil ranker, no signals, byte-identical, pinned by goldens made before the seam existed). Unknown values select the default. Reason: M3 only pays off if it is on by default; the escape hatch is one variable.
- L3 (decision): reasons are **not** in the agent text or in the MCP result. A reason on every bullet adds bytes, and the MCP envelope is what the agent reads. Reasons are exposed only on HTTP, opt-in with `reasons=true` on `GET /context` and `GET /context/compaction` (`items`: id, sync_id, type, title, reason). Default responses keep upstream's `{"context": "..."}` shape because upstream tests and strict clients decode it as a string map. T4 (web UI) must pass `reasons=true`.
- L4 (decision): a sixth reason, `subcarpeta`, for the working-subfolder signal; the five listed (`rama`, `archivo modificado`, `espejo ODD`, `consulta`, `reciente`) do not describe it honestly.
- L5 (decision): same byte budget = the byte total of the recency window's bullets plus the bytes freed by omitting empty sessions (H13). Relevant items replace the least relevant recent ones, at most half of the window; recency-only items never use the freed slots. With no signals the observations equal recency's. The context is never larger than the recency context for the same data (tested, compact and unbounded).
- L6 (decision): T3 applies only under the relevance ranker, so recency stays byte-identical to upstream. A store whose only session is empty now answers "No previous session memories found." under relevance (upstream still renders the stats footer); the upstream test that checked the footer pins `QBIT_JAY_CONTEXT_RANKER=recency`.
- L7 (evidence, 2026-12-01): `git status --porcelain` takes about 100 ms on the Windows development machine, so the proposed 50 ms limit always falls back to recency there. Default stays 50 ms (spec); `QBIT_JAY_CONTEXT_GIT_TIMEOUT_MS` (1-2000) was added so it can be raised. Failures are cached for 5 s so a slow git is not retried on every call. T5 must measure with the timeout that will actually ship.
- L8 (limits): `older_history=true` keeps upstream's own recent selection (not ranked). The CLI `qbit-jay context` still uses the upstream path (not one of the three listed paths). Session-start and compaction hooks do not send `cwd` or `query`, so they get ODD-mirror and recency behavior but no git signals until the plugins send `cwd` (plugin files were outside this task's edit surface). The compaction ranker only reorders and replaces inside the session's own observations (the strict one-session boundary is unchanged).
- L9 (safety): git runs as `git -C <dir> -c core.fsmonitor=false status --porcelain=v1 -b --untracked-files=all` with `GIT_OPTIONAL_LOCKS=0`, through `internal/command`. `cwd` on HTTP is the existing project-detection parameter; `query` is capped at 500 bytes.
- L10 (verification, 2026-12-01): `internal/store`, `internal/server`, `internal/qbit/...` pass. `internal/mcp` passes after regenerating the agent contract and adding the approved `query` delta to the tool-contract ratchet. `cmd/qbit-jay` fails 11 tests on this Windows host (Codex hook scripts and a symlink privilege in `TestCompatibilityPublicBinary`); none touch context code, not re-run on the base commit.
