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
- [x] T2 (S4, S5 replication part) Sync chunks and Cloud push limits replicate a 120,000-character mirror; tests. Route: inline or worker after T1. Commit: 88ad7b3
- [x] T3 Evidence: E1 context bytes unchanged vs baseline, UPSTREAM-DELTA/CHANGELOG entry, PR. Route: inline. Commit: —

## Log

- L1 (user, 2026-11-30): "continuemos.. en que estado esta esto? en relacion a engram esta mejor?" — then chose "M1: espejos ODD sin truncado (recomendado)".
- L2 (assumption, 2026-11-30): the error above the hard limit is a validation error returned by `mem_save`/`mem_update` and HTTP 4xx; nothing is stored and existing data is unchanged. Exact wording decided in T1 and recorded here.
- L3 (decision, 2026-11-30, T1): exact wording of the explicit error above the hard limit: `document observation too large: content is <bytes> bytes, the limit for topic_key "<topic_key>" is <limit> bytes (QBIT_JAY_DOCUMENT_MAX_LENGTH); nothing was saved`. `mem_save`/`mem_update` return it as a tool error (`isError: true`, prefixed `Failed to save: ` / `Failed to update memory: `), the HTTP API as `413 Request Entity Too Large` (`POST /observations`, `PATCH /observations/{id}`, managed-runtime update), the CLI `save` as a fatal error. Size is measured in bytes after private-tag stripping and trimming. Matching is `path.Match` on the normalized topic_key (`*` does not match `/`). A `QBIT_JAY_DOCUMENT_MAX_LENGTH` at or below 50,000 disables the feature; an invalid env value is logged and ignored. Non-document memories keep the upstream 50,000-byte truncation unchanged (upstream contract). Documented in DOCS.md and docs/INTEGRATION.md (G3).
- L4 (finding, 2026-11-30, T2): replication limits on every path a mirror up to the 1,000,000-byte document limit takes.
  - Git Sync chunks (`internal/sync/sync.go` writeGzip/readGzip, `io.ReadAll`): no size cap; round trip byte-identical at 120,000 and 1,000,000 bytes. Not changed, regression test only.
  - Cloud export chunks: `cloudExportMaxChunkBytes` = 4 MiB (`internal/sync/sync.go:689`), a lone mutation larger than that ships alone. A full-size mirror is ~3.3 MB (markdown), ~3.5 MB (newline-heavy), ~6.0 MB (quote-only) as a chunk, ~13 MB only for control-character-only text. Not changed.
  - Cloud server body limit: `defaultMaxPushBodyBytes` = 8 MiB (`internal/cloud/cloudserver/cloudserver.go:96`, `internal/cloud/config.go:31`, env `QBIT_JAY_CLOUD_MAX_PUSH_BYTES` / `ENGRAM_CLOUD_MAX_PUSH_BYTES`), applied by `MaxBytesReader` on `/sync/push` and `/sync/mutations/push` and to the decoded size of a gzip chunk (`chunkcodec.DefaultMaxDecodedBytes`, 8 MiB, same value). Holds a full-size mirror for markdown/quote/newline text. Not changed; control-character-dense text near the limit needs a higher env value and gets an explicit 413. Other body limits (login, prompt/session authority) are not on the mirror path.
  - **Real break, fixed:** autosync `pushPage` sent up to `PushBatchSize` = 100 mutations (`internal/cloud/autosync/manager.go`) in one request with no byte bound, so about ten pending 900 KB mirrors made one 12.6 MB body, a permanent 413 on the same page (RED observed). Now each project's entries are split by payload bytes (`PushBatchMaxBytes`, default 4 MiB, a single larger entry ships alone, order and per-sub-batch acks preserved). Wire format, API responses and the server's 100-entry cap are unchanged.
  - Server pull has no byte limit besides the 100-mutation page; the client decodes the response unbounded. Postgres stores payloads as JSONB (byte-faithful for strings; a NUL `\u0000` is rejected by JSONB, pre-existing and not a mirror concern). Store apply paths (`applyObservationUpsertTx`, `Import`) do not truncate.
  - Tests: `internal/sync/odd_mirror_replication_test.go` (git chunks, cloud export chunks, pulled mutations, escape-heavy worst cases), `internal/cloud/autosync/odd_mirror_push_test.go` (RED then GREEN), `internal/cloud/cloudserver/odd_mirror_limits_test.go` (fake store, no Postgres), `internal/cloud/cloudstore/odd_mirror_postgres_test.go` (needs `CLOUDSTORE_TEST_DSN`, skipped here, NOT executed), `internal/cloud/config_test.go` (QBIT_JAY prefix).
- L5 (evidence, 2026-11-30): context tokens (S3/S5) are covered by tests asserting FormatContext, `mem_context` and `mem_search` output for a 120,000-char mirror equals the output with the feature off; the E1 evaluator was not re-run because its loader deliberately keeps the 50,000 config (baseline stability) and so cannot show a change. Postgres round trip written but runs only in CI (PostgreSQL Integration Tests). UPSTREAM-DELTA and CHANGELOG updated.
- L6 (decision, 2026-11-30, T2 follow-up): changing a document `topic_key` to a key with a lower limit without new content is rejected with the same explicit `ObservationTooLargeError` (HTTP 413, tool error) when the stored content exceeds the new key's limit; nothing changes. Reason: otherwise a mirror above 50,000 bytes would sit under a non-document key and be cut by the next save. Moves between document keys, and moves of content that fits, stay allowed. Also: the managed-runtime update path now propagates a failed read of the current observation instead of falling back to an empty topic; `mem_update` reports a `ContentTruncationForTopic` error instead of discarding it; the PostgreSQL mirror test derives its chunk id with `chunkIDFromPayload` (the helper `WriteChunk`, the server and the exporter share via `chunkcodec.ChunkID`).
- L7 (finding, 2026-11-30, T2 review): the managed update topic lookup returned `sql.ErrNoRows` for a missing id, which the server mapped to 409 "requires the current attachment", while the baseline (origin/main) answered 404 "managed observation not found". Fixed by mapping the lookup's no-rows error to `ErrObservationNotFound`; pinned by `TestManagedObservationUpdateContentOnMissingObservation`. Also added `TestManagerPushLaterSubBatchFailureStopsProjectButNotOthers` (error, short-accepted and nil result on a later sub-batch; verified to fail when `break` becomes `continue`).
- L8 (evidence, 2026-12-01): merged as a5d906e (PR #35). PR macOS jobs never got a runner (GitHub actions/runner#4833); the user chose to merge; CI on main a5d906e passed every job including macOS.
