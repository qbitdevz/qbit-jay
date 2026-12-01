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

- [ ] T1 (S1, S3) Measure on the database copy: history share of the db, zstd per row (levels, with and without a trained dictionary) vs diff against the next version; read cost; record numbers in Log and pick the method. Route: worker. Commit: —
- [ ] T2 (S1, S2, S3) Implement the chosen encoding with an additive migration, transparent reads on every path (versions API, MCP history, sync/export, Cloud), tests for identical content and `mem_save` p95 (E3), docs. Route: worker. Commit: —
- [ ] T3 Evidence: size reduction on the copy, E3 vs baseline, UPSTREAM-DELTA/CHANGELOG, review, PR. Route: inline. Commit: —

## Log

- L1 (user, 2026-12-01): after M1, "ok" to the recommendation "M2, comprimir el historial de versiones"; answered "Sí, M2" and "Sí, copiá la DB" to: "La spec pide elegir el método midiendo sobre tu base real. ¿Puedo copiar tu DB a una carpeta temporal para medir? Solo leo la copia y nunca escribo en la original."
- L2 (2026-12-01): database copy at `C:/Users/QuBit/AppData/Local/Temp/m2-dbcopy/engram.db` (+ `-wal`, `-shm`), copied from the user's `~/.engram` (75.9 MB db + 73.4 MB WAL). Delete it when M2 is done. Never write to the original.
