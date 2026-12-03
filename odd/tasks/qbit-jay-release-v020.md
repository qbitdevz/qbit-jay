# qbit-jay — release v0.2.0 (Phase 1)

Requirement: user decision of 2026-12-04 after Phase 1 closed (PRs #35-#45). Branch `release/v0.2.0`.

## Specs

User decision (verbatim, L1): «Release v0.2.0 (recomendado)» — "Publicar las mejoras de la Fase 1 (búsqueda español→inglés y velocidad activas; contexto y gemelas opcionales) con notas claras, verificar instaladores (curl, PowerShell, Homebrew, Scoop) y empezar a usarlo de verdad. La Fase 2 se decide con datos de uso real, así que usarlo es el paso que la habilita".

- **S1** CHANGELOG `Unreleased` becomes `v0.2.0` with every Phase 1 change since v0.1.0, grouped as: on by default (M4.1 search expansion and function words, M11 speed and FTS compaction, M1 ODD mirrors), opt-in (M3 `QBIT_JAY_CONTEXT_RANKER=relevance`, M9 `QBIT_JAY_SAVE_DEDUPE=candidates|auto`), compatibility notes (mem_save/mem_search additive fields, `match` marker, `rank` now bm25 for short-word queries, oversized-query guard), project changes (independent from Engram, upstream watch). Each item cites its measured result vs Engram from `docs/qbit/BASELINE.md`, honestly (what did not beat Engram stays opt-in and says so).
- **S2** The GitHub release notes for v0.2.0 are clear for users (not only a commit list): a short hand-written summary on top, then the generated changelog limited to commits since v0.1.0. The origin repo also carries upstream Engram tags (v1.x-v3.x); make sure release tooling uses v0.1.0 as the previous tag (e.g. `GORELEASER_PREVIOUS_TAG` or equivalent) and that installers/version checks pick qbit-jay versions, not upstream ones.
- **S3** Release dry-run before tagging: goreleaser `check` / snapshot build of all targets succeeds; version string shows 0.2.0.
- **S4** After the tag (parent pushes it): archives, checksums, Homebrew formula and Scoop manifest updated; installers verified in temp dirs (curl script in WSL, PowerShell script on Windows, `go install`), each prints `qbit-jay version 0.2.0`; Homebrew/Scoop manifests point to 0.2.0 with correct sha256.

## Tasks

- [x] T1 (S1-S3) Changelog, release notes, previous-tag fix, dry run. Route: worker. Commit: see `git log` of `release/v0.2.0` (`docs: CHANGELOG v0.2.0...`, `ci: ...`)
- [ ] T2 Review, PR, merge, tag v0.2.0, watch release workflow. Route: inline. Commit: —
- [ ] T3 (S4) Verify installers and tap/bucket. Route: worker. Commit: —

## Log

- L1 (user, 2026-12-04): «Release v0.2.0 (recomendado)» (verbatim above).
- L2 (worker, 2026-12-03, T1): S1 `CHANGELOG.md`: `Unreleased` is empty and `v0.2.0 — 2026-12-04` has on by default / opt-in / compatibility notes / project, numbers from `docs/qbit/BASELINE.md` with what did not beat Engram (search expansion cost on Spanish workloads, `any` unchanged, M11 no gain on high-match workloads, M3 latency with git signals, M9 speed gate -13.4 % not met); the upstream sections stay under `## Engram base (inherited, shipped in v0.1.0)`; preamble no longer points to Engram's releases page. S2 `.github/release-notes/v0.2.0.md` (English summary, opt-in how-to, upgrade note, Spanish paragraph) passed to GoReleaser as `--release-header` by a new `release.yml` step that also sets `GORELEASER_PREVIOUS_TAG` to `git describe --match 'v[0-9]*' <tag>^` (user correction: origin carries only qbit-jay tags, so this is a small guard, not a fix); `.goreleaser.yaml` changelog now also skips scoped `docs(x):`/`test(x):`/`ci(x):` and `Merge ` commits. Installers: both use `releases/latest/download`, no tag reading, nothing changed. S3 (WSL, Linux-fs clone of origin with its own `.git`, only tag `v0.1.0`, branch fetched from a bundle, goreleaser v2.20.3, Go 1.26.11, temp HOME): `goreleaser check` exits 1 only because `brews` is deprecated (valid config, same on the base; release still succeeds); `GORELEASER_CURRENT_TAG=v0.2.0 GORELEASER_PREVIOUS_TAG=v0.1.0 goreleaser release --snapshot --clean --skip=publish --release-header=...` built the six archives, checksums, formula and manifest; linux binary prints `qbit-jay 0.2.0-SNAPSHOT-<sha>`. Snapshot mode does not print the generated changelog; the range was checked with git instead: `v0.1.0..HEAD` is 147 commits, 59 after the filters, first `chore(eval): measure version history compression...`, last `refactor(store,cmd): one ParseSaveDedupeMode...` (sorted asc), no upstream commit.
