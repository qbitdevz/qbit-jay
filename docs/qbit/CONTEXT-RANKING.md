# Context ranking (Phase 1, M3)

How qbit-jay chooses the observations in the context injected at session start
(`mem_context`, `GET /context`, `GET /context/compaction`). User-facing
parameters are in [DOCS.md](../../DOCS.md) (`GET /context`, `mem_context`,
`QBIT_JAY_CONTEXT_RANKER`).

## Seam

`store.ContextRanker` (`internal/store/context_ranker.go`) picks the unpinned
observations of `### Recent Observations`. `ContextOptions.Ranker == nil` is
upstream's code path untouched; `RecencyContextRanker` runs the same query
through the interface. Both are pinned by byte-for-byte goldens
(`internal/store/testdata/context_*.golden`, generated from the code before the
seam existed). Pinned observations, prompts and the older-history overview are
not ranked.

## Relevance ranker (default)

Candidates: the recent window upstream would render, plus bounded matches
(30 per source) for the signals: topic keys containing a branch or query token,
active ODD mirrors (`odd/*/tasks` updated in the last 14 days), and full-text
matches for the query and for the git tokens. Each candidate scores
`recency + signals`:

| Signal | Reason | Score |
| --- | --- | --- |
| `query` tokens and phrase (title, topic key, body) | `consulta` | up to 6 |
| modified file path (full) / file name in text | `archivo modificado` | 4 / 2.5 |
| branch tokens and slug (`feat/website-v2` ↔ `odd/website-v2/tasks`) | `rama` | up to 5 |
| active ODD mirror | `espejo ODD` | 1.5 |
| working subfolder tokens | `subcarpeta` | up to 2 |
| none (recency only) | `reciente` | recency is `1 / (1 + position / window)` |

Selection keeps the best scores under the **byte total of the recency window**
(plus bytes freed by omitting empty sessions) and the same item count (plus as
many extra items as the freed bytes hold, relevant ones only). Relevant
memories replace the least relevant recent ones, at most half of the window; the
context is never larger than the recency context for the same data. The reason
travels with each item (`GET /context?reasons=true`); it is not written into the
agent text.

## Signals and git

`internal/qbit/ctxrank` reads one `git status --porcelain=v1 -b` per directory
(cached 5 s, failures included) with a 50 ms timeout (`QBIT_JAY_CONTEXT_GIT_TIMEOUT_MS`; `git status` takes about 100 ms on the Windows development machine, so raise it there); `core.fsmonitor` is
disabled and optional locks are off. The working subfolder comes from walking up
to `.git` (no process). Missing git, non-repository, timeout or error leave no
git signals, i.e. plain recency. Hooks that want git signals must send
`cwd=<dir>` to `GET /context`; MCP uses the server process's working directory.
