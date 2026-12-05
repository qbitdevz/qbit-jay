# Changelog

All notable changes to qbit-jay are documented here. Entries below `## Engram base` come from upstream Engram and shipped in the fork's starting point (v0.1.0).

This project follows [Conventional Commits](https://www.conventionalcommits.org/) and uses [GoReleaser](https://goreleaser.com/) to auto-generate GitHub Release notes from commit history on each tag push.

## Where to Find Release Notes

Full release notes with changelogs per version live on the **[GitHub Releases page](https://github.com/qbitdevz/qbit-jay/releases)**.

GoReleaser generates them automatically from commits, filtering by type:

- `feat:` / `fix:` / `refactor:` / `chore:` commits appear in the release notes
- `docs:` / `test:` / `ci:` commits are excluded from the generated changelog

## Breaking Changes

Breaking changes are always marked with a `type:breaking-change` label and documented in the release notes with a migration path. The `fix!:` and `feat!:` commit format triggers a major version bump.

## Unreleased

<!-- Changes that are merged but not yet released are tracked here until the next tag. -->

### Opt-in (off by default)

- **feat(search) — semantic search, `QBIT_JAY_SEMANTIC=auto` (M4).** With the model downloaded (`qbit-jay semantic install`, 531 MB from a pinned Hugging Face commit, sha256 of every file verified, MIT; `semantic status` shows the state), `mem_search`, `GET /search` and `qbit-jay search` fill the slots the other results leave, up to the limit, with the memories closest in meaning to the query, marked `match: semantic` and always after the results that were there, which do not change. Embeddings are computed in the background by `mcp`, `serve` and `run` (never on the `mem_save` path) into a side table, `semantic_vectors` (model `qbit:<model>@<sha prefix>`; the `embedding` columns upstream reserved are never written, and the table is created only when the worker first runs); project, scope, org and type filters apply as in the lexical search. Off (the default), and `auto` with no model installed, are byte-identical to before (differential tests on MCP, HTTP, CLI and stored rows). **Measured:** recall@5 with one user's real memories, scoped to the project, +4.0 points on an independent set of 250 queries on the product path (78.0 to 82.0 %, 95 % CI +1.6 to +6.4; +9.2 without the relevance floor, and the research spike had +14.8 on another set) and +4.4 across projects (CI +2.0 to +7.2), 0 top-5 hits lost; synthetic sets +0.8 to +3.6. An appended hit needs a cosine of at least 0.45 (so a query about nothing is not answered with the rest of the project); `install --force` swaps the files safely and a download that stalls for 60 s stops with a clear error. Latency at 10,000 memories, 20 interleaved rounds against Engram: `mem_search` p95 with `auto` **-58.5 %** (CI -60.7 to -55.8 %), equal to the mode off within noise; `mem_save` p95 with the worker running **+1.9 %** against the mode off (CI -0.6 to +6.6 %); with the mode off a database that holds vectors is as fast as one without. The first version kept the vectors in the memory's row and failed both gates (search -48.3 %, save +23.2 %, and +13 to +31 % on every read even with the mode off): the side table and a compact tokenizer file (`semantic install` prepares it; opening the model went from about 1 s to 16 ms) fixed that. **Limits:** one user and two authors' query sets; the +10 point bar is inside the interval of the second set; the model is a 531 MB download and about 120 MB resident with 10,000 vectors; the first CLI `search` that leaves free slots takes about 140 ms (about 280 ms `--all`) against about 40 ms off; the in-memory index holds the newest 50,000 vectors; one machine, one session. **Cost:** binary +192,512 bytes (+0.80 %). Contract: only the `mem_search` guarantee text changed (tool description and input schema are the same). Details: DOCS.md, "Semantic search (opt-in)".

## v0.2.1 — 2026-12-04

- **fix(build):** `go install github.com/qbitdevz/qbit-jay/cmd/qbit-jay@latest` now works. The spec file had a non-ASCII name (`docs/qbit-jay — Especificación ...md`), which Go rejects in module zips, so v0.1.0 and v0.2.0 cannot be installed with `go install`. It is now `docs/qbit-jay-spec.md`, and a test checks every tracked path.

## v0.2.0 — 2026-12-04

Phase 1: qbit-jay measured against Engram (`docs/qbit/BASELINE.md`) and changed where it could beat it. Data stays compatible with Engram and with v0.1.0; there is no migration. Numbers below are the maintainer's own benchmarks on synthetic corpora (10,000 memories unless noted), not a production guarantee; what did not beat Engram says so.

### On by default

- **feat(search) — Spanish queries over English memories (M4.1).** When a search returns no result or one, `mem_search`, `GET /search` and `qbit-jay search` append results from a Spanish to English vocabulary and a looser match, each marked `match: expanded` or `match: approximate`; original results come first and are never repeated. Function words (`de`, `la`, `the`, ...) are dropped from `match_mode=all` queries. Spanish→English recall@5 went from 0 % (Engram) to 78.3 % on the E2 set and 82.7 % / 65.3 % on two held-out sets written without the vocabulary; Spanish→Spanish and English→English also rise (E2 overall 49.3 % to 86.2 %). **Limits:** the vocabulary knows about half of the Spanish words of unseen queries, most appended results on unseen sets are the `approximate` tier, and `match_mode=any` is unchanged from Engram (the function-word gain there was removed to avoid losing results). **Cost:** on a mostly-Spanish workload the p95 of `mem_search` is 24 to 30 % *higher* than Engram's because many searches trigger the expansion; on English keyword queries it is 58 to 62 % lower. `QBIT_JAY_SEARCH_EXPAND=off` turns it off.
- **perf(store) — speed (M11).** New context indexes and automatic background compaction of the full-text index (`QBIT_JAY_FTS_COMPACT=off` disables it). MCP p95 against Engram at 10,000 memories: `mem_context` -63.6 %, `mem_search` -65.6 %, `mem_save` -20.2 % (-15.8 % pooled over eight rounds, a thin margin against a noisy Engram). **Did not beat Engram everywhere:** on a workload where every word matches thousands of memories, `mem_search` and `mem_save` are equal to Engram (+0.5 % / -1.4 %; only `mem_context` stays -72 %); store-level `mem_save` is slightly slower (more indexes to maintain); binary +3.7 %, database +4 %, MCP start +9.7 % and peak RSS +13 to 20 % over Engram. Search and save gains need the compaction to have run.
- **feat(store) — ODD mirrors without truncation (M1).** Memories whose `topic_key` matches `odd/*/tasks` (`QBIT_JAY_DOCUMENT_TOPIC_PATTERNS`) are stored up to 1,000,000 bytes (`QBIT_JAY_DOCUMENT_MAX_LENGTH`) instead of Engram's 50,000-byte cut; above it `mem_save`/`mem_update` fail with an explicit error and nothing is saved. Other memories keep the 50,000-byte limit. A behaviour change, not a speed claim: no benchmark against Engram, and `mem_context` output is unchanged for such mirrors.
- **fix(cloud):** autosync splits push pages by bytes so pages of large mirrors no longer hit the server's 8 MiB limit forever.
- **feat(plugins):** session-start and compaction hooks pass their working directory as `cwd`.

### Opt-in (off by default)

- **feat(context) — relevance ranking (M3):** `QBIT_JAY_CONTEXT_RANKER=relevance` chooses session context with the git branch, modified files, working subfolder, active ODD mirrors and an optional `query`, inside the same byte budget; `qbit-jay serve` shows `/dashboard/context` with the reason for each memory. In the synthetic realistic world it beats recency by +18.1 points at 1,000 memories and +6.8 at 10,000 (16,384-byte budget), but with git signals `mem_context` p95 is +24 to +39 % over recency and a `query` alone is below recency at 10,000 memories (-4.3 points). It stays off because of that cost and because the right default for `query` is still open.
- **feat(save) — twin candidates (M9):** `QBIT_JAY_SAVE_DEDUPE=candidates` makes MCP `mem_save` list, among `candidates[]`, up to two memories that say the same under another title, in other words or in the other language, marking close ones `likely_duplicate`; nothing is merged. On an independent set it finds 92.8 % of the twins (Engram's candidate list: 50.7 %) with 82.1 % precision and 0 wrong marks out of 10. `=auto` also merges a save into a recent memory that says exactly the same without losing text (duplicates left on the dev stream 64 to 31, but only 74 to 72 on the held-out set, short of the target of 37). **Did not beat Engram:** the speed target for `mem_save` (p95 at least 15 % below Engram) is not met with candidates on (-13.4 %; `off` is -20.9 %), which is why it is opt-in; same-`topic_key` collisions of different memories still replace the older text silently, as in Engram (kept in the version history).

### Compatibility notes

- `mem_save` (with `QBIT_JAY_SAVE_DEDUPE` set) and `mem_search` gain additive fields: `candidates[]` entries with `similarity` and `likely_duplicate`, and `match` on results the query as written did not return. With the defaults of the opt-in features and `QBIT_JAY_SEARCH_EXPAND=off`, responses are Engram's.
- `rank` of a `match_mode=all` search whose only short words are function words is now a real FTS5 bm25 value (it was `0`, newest first, from the substring scan). Results of the substring scan and appended results keep `rank` `0`.
- Oversized-query guard: a query of more than 768 terms, or one containing `/` (topic-key style), is answered as written and never expanded.
- `mem_context` gains an optional `query` and `cwd`, ignored unless the relevance ranker is on.
- Database: the new indexes are created at first start and `observations_fts_config` gets `usermerge=2`; Engram ignores both. Opening the database with Engram or v0.1.0 keeps working.

### Project

- qbit-jay is independent from Engram (own releases, module and docs); upstream is watched by hand once a month (`docs/qbit/UPSTREAM-WATCH.md`, `scripts/upstream-watch.sh`). Merged PRs #35 to #45.

## Engram base (inherited, shipped in v0.1.0)

### Fixed

- Claude's Windows native write/session hook can recover a refused default managed-local server, verify instance continuity, and retry the owner lookup once without weakening session attribution (#1956). Explicit endpoints, redirects and non-refusal failures remain fail-closed.

### Core release recovery (Engram 3.3.2)

- **chore(deps):** classify the existing `modernc.org/libc v1.70.0` requirement as direct so the unchanged release module-tidy gate passes; dependency versions and runtime behavior are unchanged.
- The Engram `v3.3.1` binary release stopped at that gate before GoReleaser. Preserve its existing tag and Cloud image; `gentle-engram@0.4.1` is already published and is not republished by this recovery.

### Patch release preparation (Engram 3.3.1 / gentle-engram 0.4.1)

- **chore(release):** align the Pi package and core installer on `gentle-engram@0.4.1`, including idempotent upgrades from `0.4.0` without changing unrelated Pi settings or MCP configuration.
- **fix(pi):** include the already-merged correction reserving session summaries for explicit closure (#1771) in the new Pi package artifact.

### Memory core

- **fix(claude):** bind the PreToolUse write gate to the session's registered owner project instead of re-deriving it from the hook cwd (#1717). Writes from a registered session now succeed wherever the shell is — subfolders, sibling or cloned repositories, removed worktrees, and ambiguous directories no longer deny the gate. The cwd names the project only on first registration. Denials now name their actual cause (`already ended`, `session_project_conflict` with owner and requested projects, project-resolution failures with the server's reason) instead of the single generic "registration could not be confirmed" message shared with #1624.

- **feat(mcp):** add an optional validated `project` argument to `mem_get_observation` for response context. Observation lookup remains ID-based and is not filtered by project ownership.
- **fix(store):** upgrade the embedded SQLite runtime to 3.51.3, which includes SQLite's upstream WAL-reset integrity fix. Engram's WAL and network-filesystem policies are unchanged.

- **fix(project):** make project-scoped reads consistent across CLI and local HTTP. Omitted selectors now resolve the canonical current project; use `--all` or `all_projects=true` for an intentional global read. Search, timeline, stats, export, Obsidian export, conflict inspection, recent lists, review, prompts, and sync status now validate explicit selectors through the shared resolver. Sync status rejects `all_projects=true` because it has no aggregate provider. This is a compatibility change for callers that relied on omitted reads being global.
- **fix(project):** scan child repositories until EOF, the 200ms deadline, or the second repository. Large noisy directories can no longer auto-promote an early repository while a later repository makes the cwd ambiguous.
- **fix(store):** establish project ownership forward on legacy sessions instead of rejecting their writes. A database upgraded from the schema where `sessions.project` was nullable still holds sessions that identify no project; those sessions now adopt the project of the write landing on them, in the same transaction and journaled like any other ownership move, so the record and its session agree rather than the write failing permanently. Adoption is refused only when the unowned session already parents a record owned by a different project, which would split that record from its session. Both ownership errors answer `409` with a `code` and a `remedy` naming the exact repair.
- **feat(cli):** add `engram projects rescue-ownership --project <name> [--session <id>] [--observation <id>] [--prompt <id>]`. It performs the same ownership repair as `POST /projects/rescue-ownership` against the local store, so recovery no longer requires `ENGRAM_HTTP_TOKEN` to be configured.
- **fix(store):** resolve the whole rescue plan before mutating anything. The session pass previously claimed dependent parent sessions before any record's ownership was examined, so an unowned session parenting a record owned by another project was moved while the record was left behind — a split in the mirror direction of the case the rescue guards. Sessions and records are now decided together and applied afterwards.
- **fix(server):** report rescue outcomes unambiguously. The response carries `complete` and a `blocked` list naming every item left behind with its reason, and `status` is `partially_rescued` rather than `rescued` when anything was; a partial outcome is no longer indistinguishable from a clean one.
- **fix(store):** read `sessions.project` as nullable in `GetSession`, so a legacy NULL row no longer fails every caller that inspects the session with an opaque scan error.
- **fix(doctor):** read `sessions.project` through `ifnull()` in the diagnostic queries, so `engram doctor` no longer dies with `converting NULL to string is unsupported` on a database upgraded from the schema where the column was nullable. That population is precisely the one the `project_ownership_required` remedy sends to doctor, and it previously got no report at all.
- **fix(doctor):** report grouped `orphaned_observation_session` findings when active or soft-deleted observations reference a missing local session. The diagnostic is report-only because the canonical session cannot be reconstructed automatically; `engram doctor repair` rejects it and creates no backup.
- **fix(store):** read `sessions.project` through `ifnull()` at every remaining site that scanned it raw. An audit of the whole store found the same crash in `RecentSessions` and `AllSessions` (so a single legacy row denied the user `engram context`, `mem_context`, and the TUI session list), in `Export` (the way data leaves the store before a repair), and in `DeleteSession`, `EndSession`, and the `CreateSession` readback (so a legacy session could not be deleted, ended, or re-registered). `sessions.project` is the only column in the schema that is nullable in practice but declared `NOT NULL`: the table is only ever created with `CREATE TABLE IF NOT EXISTS`, so the declaration never reaches rows written before it, and no migration rewrites or backfills the column.
- **feat(doctor):** add the `unowned_session_project` check. It reports every session that identifies no project — NULL or blank — and carries the exact `engram projects rescue-ownership --project <name> --session <id>` repair, so the legacy ownership state doctor can now read is also surfaced instead of silently passing. The listing is unscoped by design: an unowned session belongs to no project, so `--project` cannot filter it away.
- **fix(pi):** surface background capture failures on stderr instead of discarding them, so a user whose passive memories stopped being saved gets a signal.
- **feat(pi):** add `mem_list_projects`, `mem_pin`, and `mem_unpin` Pi-native tools, bringing the plugin to tool parity with the Engram agent MCP profile. `mem_list_projects` enumerates known projects through the new `GET /projects` route; `mem_pin`/`mem_unpin` toggle local observation pin state through the existing pin routes.
- **fix(store):** reject empty or whitespace-only observation titles consistently on create and update, before any side effect. `engram save` and `mem_save` now refuse a titleless write before opening the store or creating a session, `POST /observations` validates the title before the session lookup so a bad session or project can no longer mask the documented `400`, and `PATCH /observations/{id}` answers `400` rather than `404`. Persisting a titleless observation also enqueues a cloud upsert that the sync validators reject, which blocks every later mutation for the project.
- **feat(server):** add `GET /projects`, the HTTP view of `mem_list_projects` backed by the same `ListProjectsWithStats` store query as the MCP tool and `engram projects list`, so CLI, MCP, and HTTP clients never diverge. An empty store answers `200` with an empty listing.

### Cloud sync

- **fix(cloud):** make chunk and mutation push payload limits configurable with `ENGRAM_CLOUD_MAX_PUSH_BYTES` while preserving the 8 MiB default.

### Cloud user token management (`cloud-user-token-management`)

- **feat(cloud):** add principal/human-user/token/project-grant/audit storage foundation (`cloud_principals`, `cloud_human_users`, `cloud_principal_tokens`, `cloud_project_grants`, `cloud_auth_audit_log`) alongside existing sync tables.
- **feat(cloud):** enforce managed-principal project grants for sync chunk/mutation push and pull while preserving legacy `ENGRAM_CLOUD_ALLOWED_PROJECTS` behavior.
- **feat(cloud):** add managed admin API handlers (`/admin/users`, `/admin/users/{id}/tokens`, `/admin/users/{id}/grants`, and related enable/disable/revoke routes) and dashboard managed-user UX, with audit-backed mutations.
- **feat(cloud):** add dashboard managed-principal sessions and first-admin dashboard bootstrap (`/dashboard/bootstrap`), including audit coverage for admin login and legacy-recovery actions.
- **feat(cloud):** add `engram cloud bootstrap admin --username <name> [--email <email>] [--grant-project <project>]... [--issue-token [name]]` CLI command to create the first managed admin headlessly, with duplicate-bootstrap refusal and `bootstrap.cli` audit events.
- **feat(cloud):** add `ENGRAM_CLOUD_TOKEN_PEPPER` for dedicated managed-token hashing, distinct from `ENGRAM_JWT_SECRET`.
- **feat(cloud):** wire managed-token authentication into `engram cloud serve` — the runtime principal resolver now checks managed token storage first, then falls back to the legacy `ENGRAM_CLOUD_TOKEN`/`ENGRAM_CLOUD_ADMIN` credentials, on every `/sync/*`, `/admin/*`, and dashboard-login request. Requires `ENGRAM_CLOUD_TOKEN_PEPPER` to be set; without it, managed-token auth is disabled and the server starts in legacy-only mode exactly as before. See [DOCS.md — Managed users, tokens, and CLI bootstrap](DOCS.md#managed-users-tokens-and-cli-bootstrap).
- **fix(cloud):** dashboard login/bootstrap audit events no longer send the legacy admin/sync principal's synthetic ID (e.g. `legacy:admin`) as `ActorPrincipalID`, which the real Postgres-backed audit table rejects (a non-numeric value against a `BIGINT` foreign key); this previously would have made every legacy admin dashboard login fail with a 500 once an admin identity store was configured.

### Pi package (`pi-engram`)

- **fix(pi):** stop adding `pi-mcp-adapter` in `engram setup pi` and `pi-engram init`. Pi 0.99.0 and later ship built-in MCP that reads `mcp.json`, and an installed `pi-mcp-adapter` replaces it, so setup no longer runs `pi install npm:pi-mcp-adapter` or declares it in `settings.json`; an existing adapter entry is left untouched. The package also drops its optional `pi-mcp-adapter` peer dependency.
- **fix(plugin):** declare `@earendil-works/pi-tui` as an optional peer dependency instead of a hard `^0.74.0` dependency. The extension only renders `Text` from it while running inside pi, which always ships its own copy; the hard dependency gave npm a legal reason to hoist a `0.74.x` over the `^0.84.x` range declared by the installed pi-coding-agent and crash every pi child spawn with `SyntaxError: ... does not provide an export named 'TuiMainScreen'`. With the peer declaration the host's copy wins, npm never auto-installs a second pi-tui, and the range `>=0.74.0` accepts both pi-tui lines the plugin is verified against ([#853](https://github.com/Gentleman-Programming/engram/issues/853)).
- **fix(plugin):** allow `mem_session_summary` to accept an explicit `project` fallback when automatic project detection is unavailable.
- **fix(plugin):** fall back to local `.engram/config.json` and surface a clearer version-mismatch diagnostic when the running Engram server lacks `/project/current`.
- **feat(plugin):** add `gentle-engram` package for Pi marketplace installs, with HTTP event capture, Memory Protocol prompt injection, safe `engram mcp` launcher config, and `pi-engram init` setup helper.

### Cloud dashboard visual parity (`cloud-dashboard-visual-parity`)

New and updated routes registered in `internal/cloud/dashboard/dashboard.go`:

- **feat(dashboard):** add `/dashboard/projects/list` HTMX partial with paginated project list and "Paused" badge when sync is disabled
- **feat(dashboard):** add `/dashboard/projects/{name}/observations|sessions|prompts` HTMX partials for project detail tabs
- **feat(dashboard):** add `/dashboard/contributors/list` HTMX partial with paginated contributor list
- **feat(dashboard):** add `/dashboard/contributors/{contributor}` detail page showing recent sessions, observations, and prompts
- **feat(dashboard):** add `/dashboard/admin/users` and `/dashboard/admin/users/list` (admin-gated)
- **feat(dashboard):** add `/dashboard/admin/health` (admin-gated)
- **feat(dashboard):** add `POST /dashboard/admin/projects/{name}/sync` toggle for per-project sync pause (admin-gated; HTTP 409 on paused push)
- **feat(dashboard):** add `/dashboard/sessions/{project}/{sessionID}`, `/dashboard/observations/{project}/{sessionID}/{syncID}`, `/dashboard/prompts/{project}/{sessionID}/{syncID}` composite-ID detail pages
- **fix(dashboard):** removed dead route `/dashboard/admin/contributors`; user/contributor management consolidated under `/dashboard/admin/users`
- **feat(dashboard):** type pills on browser page sourced from `ListDistinctTypes` DB query
- **feat(dashboard):** principal display name bridged via `MountConfig.GetDisplayName`; falls back to `"OPERATOR"` when nil or empty
- **feat(dashboard):** detail page URL scheme uses `{syncID}` (not `{chunkID}`) as the tertiary path segment

### Cloud autosync restoration (`cloud-autosync-restoration`)

Background mutation-based replication for `engram serve` and `engram mcp`:

- **feat(autosync):** `internal/cloud/autosync.Manager` — lease-guarded background push/pull goroutine enabled by `ENGRAM_CLOUD_AUTOSYNC=1` + `ENGRAM_CLOUD_TOKEN` + `ENGRAM_CLOUD_SERVER`
- **feat(cloudserver):** add `POST /sync/mutations/push` (batch up to 100 mutations, configurable body cap defaulting to 8 MiB, per-project auth + pause gate returning HTTP 409 `sync-paused`)
- **feat(cloudserver):** add `GET /sync/mutations/pull?since_seq=N&limit=M` (server-side filtered by enrolled projects; fail-closed when `EnrolledProjectsProvider` not implemented)
- **feat(autosync):** phases: `idle`, `pushing`, `pulling`, `healthy`, `push_failed`, `pull_failed`, `backoff`, `disabled`
- **feat(autosync):** reason codes: `transport_failed`, `auth_required`, `policy_forbidden`, `server_unsupported`, `internal_error`, `sync-paused`
- **feat(autosync):** exponential backoff — base 1s, max 5min, ×2 per failure, ±25% jitter, ceiling at 10 consecutive failures
- **feat(autosync):** `StopForUpgrade` / `ResumeAfterUpgrade` for upgrade-window pause without releasing the sync lease
- **fix(autosync):** SIGTERM cancels context → `releaseLease()` deferred in `Run()` for graceful shutdown

### MCP write-tool project selection (historical correction)

An earlier version of this changelog incorrectly stated that MCP write tools
removed or discarded the `project` field. That statement is not the current
contract. Current-project writes may use an explicit project override where the
tool schema supports it; `mem_session_end` and `mem_capture_passive` continue
to resolve their project from the current process context.

**Current behavior:** explicit project values are resolved and validated by the
server for the supported write tools. When no override is supplied, Engram
uses its normal process override and cwd-detection precedence.

**Migration:**

- When no explicit project override is supplied, use `mem_current_project` to inspect which project Engram will use before writing; it reports cwd-based detection.
- An explicit project override takes precedence over process and cwd detection. Invalid or unbacked explicit names fail without fallback.
- If the cwd is ambiguous (multiple git repos), Engram returns a structured error with `available_projects`. Navigate to one of the repos before writing.
- Read tools (`mem_search`, `mem_context`, `mem_timeline`, `mem_stats`) accept an optional `project` override validated against the store. `mem_get_observation` also accepts one for response context only; lookup remains by ID and is not filtered by ownership.

### New tool: `mem_current_project`

Returns detection result including `project`, `project_source`, `project_path`, `cwd`, `available_projects`, and `warning`. Never errors — returns success even when the cwd is ambiguous. Recommended as the first call when starting a session to confirm which project will receive writes.

- **feat(project):** add project name auto-detection via git remote and normalization (lowercase + trim + collapse) on all read/write paths
- **feat(cli):** add `engram projects list|consolidate|prune` commands for project hygiene
- **feat(mcp):** add `mem_merge_projects` tool for agent-driven project consolidation
- **feat(mcp):** auto-detect project at MCP startup via `--project` flag, `ENGRAM_PROJECT` env, or git remote
- **feat(mcp):** similar-project warnings when saving to a new project that resembles an existing one
- **fix(sync):** use git remote detection instead of `filepath.Base(cwd)` for project name
