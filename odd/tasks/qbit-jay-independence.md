# qbit-jay — independent project with upstream watch

Requirement: user decision of 2026-12-03 after reviewing project risks. qbit-jay stops being a thin fork of Engram (`Gentleman-Programming/engram`) and becomes an independent project that keeps compatibility where users and agents depend on it, and watches upstream by hand. Branch `docs/independence`.

## Specs

User decision (verbatim, L1): «Independiente con vigilancia (recomendado)» — "qbit-jay deja de ser «fork fino»: no sincronizamos automáticamente ni exigimos parecernos a Engram en el código. Mantenemos: importar la base de Engram, los mismos nombres de herramientas MCP para los agentes, y un chequeo mensual de los cambios de Engram para traer a mano solo arreglos de seguridad o bugs que nos apliquen. Se actualiza la spec y se apaga el workflow de sync".

- **S1** The spec (`docs/qbit-jay — Especificación para el agente de código.md`) no longer requires a thin, synced fork: principles 5 and the "Fork delgado" acceptance criteria, section 6 (fork strategy) and every rule that measures "touches upstream core in few points" are rewritten for an independent project. Kept and stated as hard requirements: MIT license and attribution to Engram; import of an Engram database (`~/.engram`) with no data loss; the same MCP tool names, input schemas and documented behaviour agents rely on (changes only additive, or versioned); measurement against Engram unchanged at `11521f4` as the "beat Engram" bar (the evaluators keep running against it).
- **S2** Automatic upstream sync is retired: `scripts/sync-upstream.sh` is removed or replaced by a read-only watch script that lists upstream commits since the last reviewed one and flags security/bug fixes; a monthly manual review procedure is documented (where the last reviewed upstream commit is recorded, how a fix is ported: a normal PR citing the upstream commit).
- **S3** `UPSTREAM-DELTA.md` and `docs/qbit/PARITY.md` are reframed: no longer a delta budget to minimise, but a record of origin and of the compatibility guarantees in S1; nothing claims upstream sync.
- **S4** README/AGENTS/CONTRIBUTING (whichever mention the fork or sync) say: independent project, originally forked from Engram (credit and license), compatible with Engram data and MCP tool names.
- **S5** No product behaviour change in this feature (docs, scripts, CI only). Build and tests unchanged.

## Tasks

- [x] T1 (S1-S5) Rewrite spec sections, retire sync, add the watch script and procedure, reframe delta/parity docs and README mentions. Route: worker. Commit: —
- [ ] T2 Review, PR, merge. Route: inline. Commit: —

## Log

- L1 (user, 2026-12-03): «Independiente con vigilancia (recomendado)» (verbatim above), in answer to: "Sobre Engram, mi recomendación es separarnos, pero sin cortar del todo." The user had written: "sobre los riesgos si consideras no sincronizar con engram y hacerlo como un proyecto totalmente aparte lo hacemos. la idea es que esto quede super."
- L2 (worker, 2026-12-03): T1 done. Spec: sections 0, 1, 2 (principle 5, gate "Compatibilidad"), 5 (dated entry quoting L1 and a before/after table), 6 and 6.1 (origin, independence, hard compatibility requirements, monthly watch), 6.2 (module path cost, "no se renombra"), 6.4 (no contact-point budget; `UPSTREAM-DELTA.md` is a record), 11 (T0.4 note, new recurring monthly watch task and the delta convention), 12.1 (two risk rows) and 12.2 (Q2). `scripts/sync-upstream.sh` removed (no sync workflow existed under `.github/workflows`, so none to disable); new `scripts/upstream-watch.sh` (POSIX sh, read-only, `--no-tags`, FETCH_HEAD only) and `docs/qbit/UPSTREAM-WATCH.md` (last reviewed `11521f4`, monthly procedure, review log). `UPSTREAM-DELTA.md`, `docs/qbit/PARITY.md`, `docs/qbit/README.md` reframed; README, CONTRIBUTING and AGENTS.md say independent project originally forked from Engram. No test referenced `sync-upstream.sh`. `scripts/qbit/rewrite-module-path.sh` is outside the allowed surfaces and still mentions the removed script in a comment and an exclude path; it is kept and unused. No product code changed (S5).
