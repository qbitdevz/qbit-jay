# qbit-jay Phase 1 — M1: ODD mirrors without silent truncation

Requirement: spec `docs/qbit-jay — Especificación para el agente de código.md`, Fase 1, M1 (fixes H2, G3; Phase 0 evidence L6 and the pinned truncation test in `internal/qbit/compat`). Chosen by the user on 2026-11-30 as the first Phase 1 improvement. Branch `feat/m1-odd-mirrors`.

## Specs

Source text (verbatim):

**M1. Espejos ODD sin truncado silencioso** (H2, G3)

- Problema: `MaxObservationLength` (50.000) corta el final del contenido. En espejos ODD eso elimina el progreso más reciente y rompe la relectura que exige ODD.
- Especificación:
  - Límite configurable más alto para documentos (propuesta: 1 MB) aplicado a los `topic_key` que coincidan con una lista de patrones configurable, por defecto `odd/*/tasks`. El resto de memorias mantiene los 50.000.
  - Por encima del límite duro: **error explícito** en lugar de truncar en silencio, para que ODD marque el espejo como pendiente según su contrato.
  - Las previews de búsqueda y contexto no cambian de tamaño.
  - Revisar los límites de sync y Cloud (`ENGRAM_CLOUD_MAX_PUSH_BYTES`, tamaño de chunks) para que un documento grande se replique bien.
- Aceptación: guardar un espejo de 120.000 caracteres y leerlo con `mem_get_observation` devuelve exactamente los mismos bytes; los tokens de contexto no cambian; sync y Cloud lo replican; test de regresión incluido.
- Candidata a proponerse a upstream (con permiso del usuario).

- **S1** Documents whose `topic_key` matches a configurable pattern list (default `odd/*/tasks`) accept up to a higher configurable limit (proposal 1 MB); every other memory keeps 50,000.
- **S2** Above the hard limit: an explicit error instead of silent truncation ("**error explícito** en lugar de truncar en silencio").
- **S3** Search and context previews do not change size.
- **S4** Sync and Cloud limits (`ENGRAM_CLOUD_MAX_PUSH_BYTES`, chunk size) let a large document replicate.
- **S5** Acceptance: "guardar un espejo de 120.000 caracteres y leerlo con `mem_get_observation` devuelve exactamente los mismos bytes; los tokens de contexto no cambian; sync y Cloud lo replican; test de regresión incluido."

## Tasks

- [x] T1 (S1, S2, S3, S5 local part) Store/MCP/HTTP: per-topic-pattern limit, explicit error above the hard limit, previews unchanged, config + env (`QBIT_JAY_*` with `ENGRAM_*` fallback), update the Phase 0 compat test that pinned truncation, docs. Route: worker. Commit: 947b795
- [ ] T2 (S4, S5 replication part) Sync chunks and Cloud push limits replicate a 120,000-character mirror; tests. Route: inline or worker after T1. Commit: —
- [ ] T3 Evidence: E1 context bytes unchanged vs baseline, UPSTREAM-DELTA/CHANGELOG entry, PR. Route: inline. Commit: —

## Log

- L1 (user, 2026-11-30): "continuemos.. en que estado esta esto? en relacion a engram esta mejor?" — then chose "M1: espejos ODD sin truncado (recomendado)".
- L2 (assumption, 2026-11-30): the error above the hard limit is a validation error returned by `mem_save`/`mem_update` and HTTP 4xx; nothing is stored and existing data is unchanged. Exact wording decided in T1 and recorded here.
- L3 (decision, 2026-11-30, T1): exact wording of the explicit error above the hard limit: `document observation too large: content is <bytes> bytes, the limit for topic_key "<topic_key>" is <limit> bytes (QBIT_JAY_DOCUMENT_MAX_LENGTH); nothing was saved`. `mem_save`/`mem_update` return it as a tool error (`isError: true`, prefixed `Failed to save: ` / `Failed to update memory: `), the HTTP API as `413 Request Entity Too Large` (`POST /observations`, `PATCH /observations/{id}`, managed-runtime update), the CLI `save` as a fatal error. Size is measured in bytes after private-tag stripping and trimming. Matching is `path.Match` on the normalized topic_key (`*` does not match `/`). A `QBIT_JAY_DOCUMENT_MAX_LENGTH` at or below 50,000 disables the feature; an invalid env value is logged and ignored. Non-document memories keep the upstream 50,000-byte truncation unchanged (upstream contract). Documented in DOCS.md and docs/INTEGRATION.md (G3).
