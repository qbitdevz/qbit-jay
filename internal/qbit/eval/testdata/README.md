# E2 query fixture

`e2_queries.json` is the ground truth of evaluator E2 (search): 450 synthetic
queries, three for each of the first 150 memories of the synthetic corpus
(`Generate(DefaultSeed, n)`, seed 20261128, Spanish and English memories).

All content is synthetic. No real user data is involved (spec 10.3).

## How it was generated

Once, by an LLM (Claude, working as the coding agent of task T0.8), not by a
template. The 150 memories (title and content) were printed with
`TestDumpE2Memories`, read, and three queries were written per memory:

| kind | language | what it is |
| --- | --- | --- |
| `same` | the memory's | a natural-language paraphrase, as a person would ask |
| `kw` | the memory's | two to four keywords, as an agent would search |
| `cross` | the other one | a natural-language query in the other language: Spanish against an English memory, English against a Spanish one |

So half of the `cross` queries are Spanish queries against English memories,
as spec 10.2 requires. The memory key (`m00042`) names the target.

`corpus_fingerprint` is a SHA-256 over those 150 memories. If the generator
changes, `LoadFixture` fails and the queries must be rewritten for the new
memories; do not just update the fingerprint.

## Regenerating

```sh
QBIT_JAY_EVAL_DUMP=/tmp/memories.txt \
  go test -tags eval -run TestDumpE2Memories ./internal/qbit/eval/
# write /tmp/queries.txt: one line per memory, "key|same|keywords|cross"
QBIT_JAY_EVAL_BUILD_FIXTURE=/tmp/queries.txt \
  go test -tags eval -run TestBuildFixture ./internal/qbit/eval/
```

A sample can be reviewed by eye: open the JSON and compare a few queries with
their memories in the dump.

## m41_agent_expansions.json (M4.1, option a)

The agent step of the protocol-only experiment: for each of the 231 Spanish E2
queries, the English equivalents of its key terms (`english`) and a few
synonyms (`synonyms`), as an agent would add them after reading the candidate
`mem_search` description (the texts are stored in `descriptions`).

- Generated once by an LLM (Claude, the coding agent of task M4.1-T1) from the
  Spanish query text alone. It had not read any memory, the corpus generator or
  its lexicon, and saw no search result. Never regenerated or tuned after the
  first measurement; `procedure` records this.
- `e2_queries_sha256` ties it to `e2_queries.json` (any change to the E2 queries
  invalidates it) and `fingerprint` covers the procedure, the descriptions, the
  hash and every expansion. `LoadAgentFixture` checks all three.
- `e2_queries.json` and its `corpus_fingerprint` are not touched by M4.1
  (`TestM41FixtureStable` pins them).

Rebuild (only if the E2 queries or the description texts change):

```sh
# lines: "<memory number><s|k|c>|<english>|<synonyms>", one per Spanish query
QBIT_JAY_EVAL_BUILD_AGENT=/tmp/expansions.txt \
  go test -tags eval -run TestM41BuildAgentFixture ./internal/qbit/eval/
```

## e2_heldout_queries.json (held-out, for validating the Spanish→English vocabulary)

250 queries over 250 memories **outside** the 150 of `e2_queries.json`, so
nothing here was ever used to build or tune a vocabulary table. The file has
the E2 fixture schema (`seed`, `memories`, `corpus_fingerprint`, `queries` with
`mem`/`lang`/`kind`/`query`) plus `heldout: true`, a `note`, `sampling_seed` and
`queries_sha256`.

| group | count | query language | memory language | `kind` |
| --- | --- | --- | --- | --- |
| cross | 150 | es | en | `cross` |
| same-en | 50 | en | en | `same` |
| same-es | 50 | es | es | `same` |

Procedure:

1. Population: `Generate(DefaultSeed, 10000)` (seed 20261128, the E2 size), minus
   the first 150 memories (the E2 fixture) and minus ODD mirrors (their titles
   are only a component name and make poor queries).
2. Sample: English and Spanish memories are shuffled separately with
   `math/rand/v2` PCG, sampling seed **41041** (`heldoutSeed`). The first 150
   English memories get a Spanish query, the next 50 an English one; the first
   50 Spanish memories get a Spanish one. The draw is random, not stratified;
   the 150 cross memories cover all 40 topics (checked) and a wide spread of
   components (`TestHeldoutFixture` logs the topic count).
3. Queries: written once by an LLM (Claude, task M4.1 T1 held-out) after reading
   only the sampled memories (`TestHeldoutDump`), without the vocabulary table,
   its tests, any search result or the E2 Spanish queries. Spanish queries are
   paraphrases in everyday developer Spanish, with anglicisms where natural
   (`rate limiter`, `deploy`, `cold start`...), 2-8 words, not word-by-word
   translations of the title.
4. Fingerprint: `queries_sha256` is a SHA-256 over seeds, population, the corpus
   fingerprint and every query (`HeldoutFixture.ComputeFingerprint`).
   `TestHeldoutFixture` pins it (`heldoutFingerprint`) and checks the counts,
   that the sample is the one the seed draws from the current generator, and that
   no memory is in the E2 fixture.

Rules: never tune a vocabulary against this set, never rewrite a query after
measuring. If the generator changes, draw and write a new set; do not just update
the fingerprint.

```sh
QBIT_JAY_HELDOUT_DUMP=/tmp/heldout_memories.txt \
  go test -tags eval -run TestHeldoutDump ./internal/qbit/eval/
# write /tmp/heldout_queries.txt: one line per sampled memory, "key|query"
QBIT_JAY_HELDOUT_BUILD=/tmp/heldout_queries.txt \
  go test -tags eval -run TestHeldoutBuild ./internal/qbit/eval/
# then pin the printed fingerprint in e2_heldout_test.go
```

## e2_heldout2_queries.json (second held-out set, final validation)

250 more queries with the same schema, groups and counts as
`e2_heldout_queries.json` (150 cross es→en, 50 same-en, 50 same-es), written to
validate the finished Spanish→English vocabulary once. The first held-out set was
available while the table was tuned; this one is not to be used for tuning at all.

Procedure (same as the first set, with these differences):

1. Population: `Generate(DefaultSeed, 10000)` minus the first 150 memories (the
   E2 fixture), minus ODD mirrors, and minus all 250 memories of the first
   held-out set (`heldoutSample` is reused to exclude them).
2. Sample: English and Spanish memories shuffled separately with PCG, sampling
   seed **82082** (`heldout2Seed`); same slicing as the first set.
3. Queries: written once by an LLM (Claude, task M4.1 S2 held-out 2) after
   reading only the sampled memories (`TestHeldout2Dump`), without the
   vocabulary table, any M4.1 file, the E2 Spanish queries, the queries of the
   first held-out set or any search result. Everyday developer Spanish with
   synonyms, inflections and anglicisms where natural, 2-8 words, not
   word-by-word title translations. Not measured before being committed.
4. Fingerprint: `queries_sha256` (`heldout2Hash`, domain-separated from the first
   set) pinned as `heldout2Fingerprint` in `e2_heldout2_test.go`, which also checks
   counts, that the sample is reproducible from the seed, and that no memory is in
   the E2 fixture, an ODD mirror or the first held-out set.

Rules as for the first set: never tune against it, never rewrite a query after
measuring; if the generator changes, draw and write a new set.

```sh
QBIT_JAY_HELDOUT2_DUMP=/tmp/heldout2_memories.txt \
  go test -tags eval -run TestHeldout2Dump ./internal/qbit/eval/
# write /tmp/heldout2_queries.txt: one line per sampled memory, "key|query"
QBIT_JAY_HELDOUT2_BUILD=/tmp/heldout2_queries.txt \
  go test -tags eval -run TestHeldout2Build ./internal/qbit/eval/
# then pin the printed fingerprint in e2_heldout2_test.go
```
