# qbit-jay Phase 1 — M2: efficient version history

Requirement: spec `docs/qbit-jay — Especificación para el agente de código.md`, Fase 1, M2 (H1, H3, G4). Chosen by the user on 2026-12-01 after M1. Branch `feat/m2-version-compression`.

## Specs

Source text (verbatim):

**M2. Historial de versiones eficiente** (H1, H3, G4)

- Problema: cada revisión guarda el contenido completo. En la base del usuario son 56 MB, el 92 % de espejos ODD.
- Especificación:
  - Comprimir el contenido de `observation_versions` (por ejemplo zstd con `klauspost/compress`, Go puro) o guardar diferencias contra la versión siguiente. Elegir con una medición sobre la base del usuario.
  - Migración aditiva (columna o marca de codificación), legible por las rutas existentes, sin cambiar el formato de sync ni las respuestas de la API.
- Aceptación: reducir el tamaño del historial al menos un 70 % en la copia de la base del usuario (meta a confirmar tras medir); leer cualquier versión devuelve el contenido idéntico; sin empeorar el p95 de `mem_save`.

- **S1** Compress `observation_versions` content (e.g. zstd with `klauspost/compress`, pure Go) or store diffs against the next version; choose by measuring on a copy of the user's database.
- **S2** Additive migration (a column or encoding marker), readable by existing paths, without changing the sync format or API responses.
- **S3** Acceptance: history size reduced at least 70 % on the copy of the user's database ("meta a confirmar tras medir"); reading any version returns identical content; `mem_save` p95 not worse.

## Tasks

- [x] T1 (S1, S3) Measure on the database copy: history share of the db, zstd per row (levels, with and without a trained dictionary) vs diff against the next version; read cost; record numbers in Log and pick the method. Route: worker. Commit: 018b1dd
- [~] T2 (dropped, L4) (S1, S2, S3) Implement the chosen encoding with an additive migration, transparent reads on every path (versions API, MCP history, sync/export, Cloud), tests for identical content and `mem_save` p95 (E3), docs. Route: worker. Commit: —
- [~] T3 (dropped, L4) Evidence: size reduction on the copy, E3 vs baseline, UPSTREAM-DELTA/CHANGELOG, review, PR. Route: inline. Commit: —

## Log

- L1 (user, 2026-12-01): after M1, "ok" to the recommendation "M2, comprimir el historial de versiones"; answered "Sí, M2" and "Sí, copiá la DB" to: "La spec pide elegir el método midiendo sobre tu base real. ¿Puedo copiar tu DB a una carpeta temporal para medir? Solo leo la copia y nunca escribo en la original."
- L2 (2026-12-01): database copy at `C:/Users/QuBit/AppData/Local/Temp/m2-dbcopy/engram.db` (+ `-wal`, `-shm`), copied from the user's `~/.engram` (75.9 MB db + 73.4 MB WAL). Delete it when M2 is done. Never write to the original.
- L3 (2026-12-01, T1 measurement, numbers only; tool: `go run -tags eval ./internal/qbit/eval/m2measure -db <copy>`, works on its own temp copy of db+wal+shm). **The premise of the spec does not hold on this copy.** After applying the WAL the db is 72.39 MB; `observation_versions` is 212 rows over 119 observations (longest chain 7), 0.47 MB of content, 0.55 MB of pages = 0.8 % of the db. ODD mirror topics (`odd/*/tasks`) are 121 of those rows, 56 % of history bytes. The db is dominated by `observations_fts_data` 31.2 MB (43 %), `sync_mutations` 15.8 MB (22 %; 3269 observation upserts carry 10.8 MB of payload), `observations` 12.0 MB (16.5 %; 3398 rows, 8.2 MB content, 115 ODD rows with 0.19 MB). The "56 MB, 92 % ODD" in the spec is not in this copy.
  Methods on the history content (raw 0.47 MB; timings µs per row, mean of 20 runs, sample ≈1500 rows = all 212):

  | method | reduction | enc p50/p95 | dec p50/p95 |
  |---|---|---|---|
  | zstd per row L1 | 43.1 % | 0 / 75 | 0 / 50 |
  | zstd per row L3 (default) | 46.1 % | 0 / 101 | 0 / 50 |
  | zstd per row L7 | 46.2 % | 0 / 126 | 0 / 51 |
  | zstd per row L11 (best) | 47.4 % | 50 / 385 | 0 / 75 |
  | L3 + trained dict 32 KB (held-out rows 51.2 %) | 51.3 % | 50 / 132 | 0 / 58 |
  | delta vs next newer version (zstd raw dict), L3, full chain | 63.8 % | 60 / 710 | 0 / 76 |
  | same, keyframe every 10 | 63.8 % | 54 / 905 | 0 / 54 |
  | same, L11 | 65.1 % | 227 / 18879 | 0 / 75 |

  Delta chain: mean 1.9 decodes to read a version, worst case (oldest of the 7-version chain) 7 decodes, under 0.1 ms. A 112 KB dict gave the same 51.2 %; dict must be stored once and versioned. No method reaches 70 % on this history; delta reaches 64–65 %.
  Read paths (no version content is read by sync/export/Cloud): `GetObservationVersionPage` (`internal/store/store.go:13445`, bounded to 50 by default, 100 max) is called from MCP `include_history` (`internal/mcp/mcp.go:2530`) and the HTTP versions endpoint (`internal/server/server.go:1028`); `GetObservationVersions` (`store.go:13389`, all versions) has no non-test caller; writes are `captureObservationVersionTx` (`store.go:13369`) from `store.go:4797` and `store.go:6019`. `internal/sync` and `internal/cloud` never touch `observation_versions` (sync uses `sync_mutations` payloads of live observations). The only delete is the FK `ON DELETE CASCADE` (`store.go:1614`), per observation, so a delta chain is never broken by deleting one newer version; no prune path exists today.
- L4 (decision, 2026-12-01): the premise does not hold on the user's database (history 0.47 MB of 72.39 MB, 0.8 %; the spec's 56 MB / 92 % came from a database we cannot find: no `~/.engram` in WSL). The best method (delta vs next newer version) reaches 64-65 %, below the 70 % target, for about 0.4 MB saved. The user chose "Saltear M2 y seguir con M3". M2 is archived with this measurement; T2 and T3 are dropped. The measurement tool and its `klauspost/compress` dependency were removed before merging (kept in history as 018b1dd). What actually takes space: `observations_fts_data` 31.2 MB (43 %), `sync_mutations` 15.8 MB (22 %), `observations` 12.0 MB. The database copies were deleted.
