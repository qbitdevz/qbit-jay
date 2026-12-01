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

## Which ranker runs

The default is **recency**, upstream's behavior byte for byte (decision L13 of the
feature document: S8 was not met, so by the spec's own rule the improvement stays
opt-in until a measurement beats Engram). `QBIT_JAY_CONTEXT_RANKER=relevance` turns
the relevance ranker on; any other value, or none, keeps recency. The dashboard page
`/dashboard/context` can preview the relevance ranker without changing the setting
(`?ranker=relevance`).

## Relevance ranker (opt-in)

Candidates: the recent window upstream would render, plus bounded matches
(30 per source) for the signals:

- active ODD mirrors (`odd/*/tasks` updated in the last 14 days, judged on the
  ranker's clock, `RelevanceContextRanker.Now`, which tests and the evaluator set
  to replay a past moment) and the mirror the branch names
  (`feat/website-v2` is `odd/website-v2/tasks`) whatever its age. They are read in
  the same statement as the recent window, through the topic-key index, so
  they cost no extra query;
- memories whose **title or topic key** contains a query token, and (separately,
  so one cannot crowd out the other) one of the branch, folder or file-name tokens
  or the branch slug. At most 6 terms per group, longest first (a long word is
  rarer and more specific); only the newest 500 memories of the project are
  examined, in one statement, so the cost does not grow with the store. Body-only
  matches are not looked for: a word in the title or topic key says what a memory
  is about, one in its body is incidental and costs a scan to find.

With no git signal, no folder, no files and no query, the ranker runs exactly the
queries recency runs. Each candidate scores `recency + signals`:

| Signal | Reason | Score |
| --- | --- | --- |
| `query` tokens (topic key 2, title 1.5, body 0.75 each, x1.5) and the whole phrase (+2) | `consulta` | up to 6; see evidence rules |
| modified file path (full) / file name in text | `archivo modificado` | 4 / 2.5 |
| branch tokens and slug (`feat/website-v2` ↔ `odd/website-v2/tasks`) | `rama` | up to 5 |
| active ODD mirror | `espejo ODD` | 1.5 |
| working subfolder tokens | `subcarpeta` | up to 2 |
| none (recency only) | `reciente` | recency is `1 / (1 + position / window)` |

Evidence rules for the `query` (free text carries words that appear everywhere):
a token counts only when it is in the title or topic key, or the whole query
appears verbatim, or at least two distinct query tokens are in the body; a single
body-only token scores nothing. Title and topic-key hits weigh more than body
hits. When the query is the only signal (no branch, folder or file agrees with
it) it may replace at most a quarter of the window instead of half.

Selection keeps the best scores under the **byte total of the recency window**
(plus bytes freed by omitting empty sessions) and the same item count (plus as
many extra items as the freed bytes hold, relevant ones only). Relevant
memories replace the least relevant recent ones, at most half of the window; the
context is never larger than the recency context for the same data. The reason
travels with each item (`GET /context?reasons=true`); it is not written into the
agent text.

## Seeing the reasons: `GET /dashboard/context`

`qbit-jay serve` renders `/dashboard/context` (templ, `internal/localdash`; design:
`design/context-view/01-ordered-ledger.html`): the memories in injection order with
their reason, the bytes used (against the budget when the ranker has one; the recency
ranker reports none, so the page shows the bytes without a meter), the signals in effect with their values and
the fallback notice when git failed. The JSON equivalent is the `report` object of
`GET /context?reasons=true` (field list in DOCS.md). Both are built by
`ctxrank.BuildReport`, so they cannot disagree. The page uses the configured ranker;
`?ranker=relevance` previews the opt-in ranker and says so on the page.

Access: the page and the `report` object show signals, modified file names and
git state, so they are stricter than the plain `GET /context` read. When
`QBIT_JAY_HTTP_TOKEN` is set the page needs `Authorization: Bearer <token>`, and
`GET /context?reasons=true` leaves the `report` out unless the request carries the
token (the context text and `items` are served as before, and the default
`GET /context` stays open). The page also answers only loopback `Host` headers
(`localhost`, `127.0.0.0/8`, `::1`) on the server's own port, so a DNS-rebinding
page cannot read it. The report is computed only for `reasons=true`; the default
request passes no report to the store and is byte-identical to upstream's.
`budget_source` in the report is `ranker` when the ranker held its selection to
`budget_bytes`, and `used` when none did (recency): `budget_bytes` then just equals
`bytes_used` and is not a limit.

## Signals and git

`internal/qbit/ctxrank` reads one `git status --porcelain=v1 -b` per directory
(cached 5 s, failures included; concurrent requests for one directory share a
single `git status`; the cache holds 64 directories and evicts the expired or
oldest entry) with a 50 ms timeout (`QBIT_JAY_CONTEXT_GIT_TIMEOUT_MS`; `git status` takes about 100 ms on the Windows development machine, so raise it there); `core.fsmonitor` is
disabled and optional locks are off. The working subfolder comes from walking up
to `.git` (no process). Missing git, non-repository, timeout or error leave no
git signals, i.e. plain recency. Hooks that want git signals must send
`cwd=<dir>` to `GET /context`; MCP uses the server process's working directory.
