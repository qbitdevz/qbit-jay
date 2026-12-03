# qbit-jay — release v0.2.0 (Phase 1)

Requirement: user decision of 2026-12-04 after Phase 1 closed (PRs #35-#45). Branch `release/v0.2.0`.

## Specs

User decision (verbatim, L1): «Release v0.2.0 (recomendado)» — "Publicar las mejoras de la Fase 1 (búsqueda español→inglés y velocidad activas; contexto y gemelas opcionales) con notas claras, verificar instaladores (curl, PowerShell, Homebrew, Scoop) y empezar a usarlo de verdad. La Fase 2 se decide con datos de uso real, así que usarlo es el paso que la habilita".

- **S1** CHANGELOG `Unreleased` becomes `v0.2.0` with every Phase 1 change since v0.1.0, grouped as: on by default (M4.1 search expansion and function words, M11 speed and FTS compaction, M1 ODD mirrors), opt-in (M3 `QBIT_JAY_CONTEXT_RANKER=relevance`, M9 `QBIT_JAY_SAVE_DEDUPE=candidates|auto`), compatibility notes (mem_save/mem_search additive fields, `match` marker, `rank` now bm25 for short-word queries, oversized-query guard), project changes (independent from Engram, upstream watch). Each item cites its measured result vs Engram from `docs/qbit/BASELINE.md`, honestly (what did not beat Engram stays opt-in and says so).
- **S2** The GitHub release notes for v0.2.0 are clear for users (not only a commit list): a short hand-written summary on top, then the generated changelog limited to commits since v0.1.0. The origin repo also carries upstream Engram tags (v1.x-v3.x); make sure release tooling uses v0.1.0 as the previous tag (e.g. `GORELEASER_PREVIOUS_TAG` or equivalent) and that installers/version checks pick qbit-jay versions, not upstream ones.
- **S3** Release dry-run before tagging: goreleaser `check` / snapshot build of all targets succeeds; version string shows 0.2.0.
- **S4** After the tag (parent pushes it): archives, checksums, Homebrew formula and Scoop manifest updated; installers verified in temp dirs (curl script in WSL, PowerShell script on Windows, `go install`), each prints `qbit-jay version 0.2.0`; Homebrew/Scoop manifests point to 0.2.0 with correct sha256.

## Tasks

- [ ] T1 (S1-S3) Changelog, release notes, previous-tag fix, dry run. Route: worker. Commit: —
- [ ] T2 Review, PR, merge, tag v0.2.0, watch release workflow. Route: inline. Commit: —
- [ ] T3 (S4) Verify installers and tap/bucket. Route: worker. Commit: —

## Log

- L1 (user, 2026-12-04): «Release v0.2.0 (recomendado)» (verbatim above).
