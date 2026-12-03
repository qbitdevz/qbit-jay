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

## e4_heldout.json (M9 S4, evaluator E4)

The held-out set of E4 (saving): pairs of saves, written by someone who has
**not** seen the detection code or the dev stream's templates, that the same
runner and scorer replay through `mem_save` (`TestE4Heldout`, and `TestE4` when
`QBIT_JAY_E4=1`). It exists because rules tuned against the dev stream
(`GenerateE4`) would otherwise be validated only on the text they were designed
against (the lesson of M4.1). The file holds 150 pairs, authored on 2026-12-03
(see *Authorship* below); the tests skip only if it is ever emptied.

### Schema

```json
{
  "heldout": true,
  "note": "...",
  "procedure": "who wrote it, what they had read, what they had not",
  "fingerprint": "<sha256, see below>",
  "pairs": [
    {
      "id": "h001",
      "project": "tienda-web",
      "scope": "project",
      "lang": "es",
      "relation": "same",
      "note": "optional, free text",
      "first":  {"title": "...", "content": "...", "topic_key": "optional", "type": "decision", "keep": ["verbatim fact"]},
      "second": {"title": "...", "content": "...", "topic_key": "optional", "type": "decision", "keep": ["verbatim fact"]}
    }
  ]
}
```

- `relation`: `same` (the second save is the first memory again: a repeat, a
  retitle, a paraphrase, a small edit, a translation), `update` (the same topic
  with a changed fact; the second facts must survive and one memory remains) or
  `different` (two different memories that read alike; they must stay two rows
  and neither may overwrite the other).
- `keep`: one or more substrings that identify the facts of that save and appear
  **verbatim** in its own `content` (the loader checks it). After the replay a
  memory is "lost" when the keep facts of its latest save are stored nowhere.
  For `same` and `update` pairs the second save's `keep` is the latest version.
- `topic_key` is what the agent would send, or absent when it would not. `type`
  defaults to `decision`, `scope` to `project`. `lang` is `en` or `es`.
- Different pairs must use different topics (and, ideally, components): the
  loader replays every `first` save in file order, then every `second` save, in
  one database, so other memories come between the two saves of a pair.
- `fingerprint` pins the pairs (`E4PairsFingerprint`). While it is empty the
  loader refuses a non-empty set. Pin it once, after authoring:

```sh
QBIT_JAY_E4_PRINT_FINGERPRINT=1 go test -tags eval -run TestE4HeldoutFingerprint -v ./internal/qbit/eval/
```

### Authoring rules

1. The author must not read any detection code (`internal/store`, the candidate
   or duplicate logic of `internal/mcp`, anything M9 adds), the dev stream
   generator or its templates (`e4_gen.go`, `TestE4Dump` output), the E4
   results, `BASELINE.md`'s E4 sections, or the Log of `odd/tasks/qbit-jay-m9-dedupe.md`. They may read this section and the
   schema above, and nothing else about E4.
2. Write the saves as an agent would, in everyday developer English or Spanish,
   with titles and content of the usual lengths (a sentence to a short
   paragraph, the What/Why/Where/Learned shape is fine but not required). Vary
   the phrasing; do not reuse one template for every pair.
3. Cover at least: exact-ish repeats with a new title, paraphrases with
   synonyms and reordering, small edits, an update of one fact, a Spanish save
   of an English memory (and the reverse), pairs with and without `topic_key`,
   pairs with a different `topic_key` for the same memory, and, in at least a
   third of the pairs, `different` memories that share the component and most of
   their words but differ in the decision or the bug.
4. Aim for roughly equal numbers of `same`/`update` pairs and `different` pairs
   so that wrong merges are measured as well as duplicates.
5. Synthetic content only: no real project, customer or personal data.
6. Never rewrite a pair after the first measurement, never tune detection
   against it. If it must change, write a new set (a new file or a changed
   fingerprint recorded in the ODD log), not an edit.

### Authorship (2026-12-03)

- **Who and how:** written by hand, once, by an LLM (Claude, task M9 S4) acting
  as the independent author. Before writing it had read only the Specs, Tasks and
  L1 of the M9 feature document, the schema and authoring rules above, and the
  fixture loader and its tests (`e4_heldout.go`, `e4_heldout_test.go`). It did not
  open the dev stream generator or its templates, any detection code, the E4
  results or `BASELINE.md`, or L2 onwards of the feature document, and it ran no
  detection or measurement. No templates or scripts were used: every title and
  body is free text, and the pairs were checked only for the loader's rules (keep
  facts verbatim, unique ids).
- **Counts:** 150 pairs, ids `h001`-`h150`: 60 `same` (`h001`-`h060`), 30 `update`
  (`h061`-`h090`), 60 `different` (`h091`-`h150`). 90 pairs are `en` and 60 `es`.
  Twelve fictional projects (`tienda-web`, `api-gateway`, `pagos-core`,
  `mobile-app`, `data-pipeline`, `infra-k8s`, `auth-service`, `docs-site`,
  `cli-tools`, `ml-ranker`, `notif-hub`, `billing-ui`), 11-15 pairs each. Pair
  `lang` is the language of the first save.
- **`same`:** retitles with near-identical bodies, paraphrases and reorderings,
  small edits, and 11 translations (`h013` es to en; `h003`, `h022`, `h035`,
  `h042`, `h054` es to en and `h010`, `h020`, `h030`, `h038`, `h047` en to es).
  `topic_key`: absent in both saves in most pairs; the same key in both
  (`h002`, `h019`, `h029`, `h036`, `h041`, `h048`, `h050`); a different key for
  the same memory (`h009`, `h015`, `h037`, `h060`); on one save only (`h005`,
  `h013`, `h022`, `h026`, `h032`, `h044`, `h053`, `h057`).
- **`update`:** a changed value plus at least one new fact in the second save
  (limits, windows, providers, schedules, tooling, policies); the second save's
  `keep` lists only the new facts. Nine (`h061`, `h064`, `h067`, `h070`, `h073`, `h077`, `h079`, `h083`,
  `h087`) carry the same `topic_key` in both saves.
- **`different`:** 50+ share the component and most of their words and differ in
  the decision, cause or aspect (two bugs with the same symptom, two settings of
  one component, a rule and its counterpart such as B2B/B2C or hard bounce/spam
  complaint). Others are the same project with another subject, `personal`-scope
  preference pairs (`h131`-`h133`) and cross-project title twins (`h134`-`h137`
  reuse a title of a `same` pair in `pagos-core`, `cli-tools`, `auth-service`
  or `api-gateway`, with other content). Five pairs (`h104`, `h111`,
  `h116`, `h121`, `h140`) carry two different `topic_key`s; no `different` pair
  shares a `topic_key`.
- **Rules not fully met:** (1) A pair has one project and one scope, so a twin in
  another project or scope exists only across pairs, never as the two saves of a
  pair; only `h131`-`h133` use `personal` scope. (2) `topic_key` appears in 33
  pairs, a minority; the other pairs send none, as many agents do. (3) The
  loader's replay order puts every `first` before every `second`, so pairs within
  a project interleave; the author wrote each pair independently of that order.
  (4) The author is the same model family as the dev-stream author; independence
  rests on not having seen the generator or detection code, not on a different
  model.

## e4_heldout2.json (M9 T4, second E4 held-out set)

A second, independently authored held-out set of E4 (saving), with the schema
and rules of `e4_heldout.json` above (loaded by the same `LoadE4Heldout`, which
takes a path). It exists so the candidate-recall work of T4 is measured on
pairs that neither the dev stream nor the first held-out set shaped. Never tune
against it, never rewrite a pair after the first measurement; a changed set is
a new file. `e4_heldout2_test.go` pins it (`e4Heldout2Fingerprint`, the
`E4PairsFingerprint` of the pairs, also stored in the file) and its
composition.

### Authorship (2026-12-03)

- **Who and how:** written by hand, once, by an LLM (Claude, task M9 T4) acting
  as the independent author. Before writing it had read only the Specs, Tasks
  and L1 of the M9 feature document, the schema and authoring rules of the
  first set in this README, and the loader `e4_heldout.go` (schema only). It did
  not open the dev stream generator or its templates, the first held-out set
  (`e4_heldout.json`), any duplicate, candidate, merge or search code, the
  E4/M9 sections of `BASELINE.md`, or L2 onwards of the feature document, and it
  ran no detection, search or measurement. No templates or generators: every
  title and body is free text. Mechanical steps only: the pairs were checked for
  the loader's rules (keep facts verbatim, unique ids) and sorted by id.
  Before the set was pinned, a few pairs were reworded by the author so that a
  `different` pair could not be read as a repeat of a `same` pair (ground-truth
  clarity); nothing changed after the fingerprint was pinned.
- **Counts:** 150 pairs, ids `g001`-`g150`: 60 `same` (`g001`-`g060`), 30
  `update` (`g061`-`g090`), 60 `different` (`g091`-`g150`); 97 `en` and 53 `es`
  (`lang` is the first save's language). Eight new fictional projects:
  `fw-sensorhub` (embedded firmware, 22), `etl-lakehouse` (data pipelines, 21),
  `app-fitrun` (mobile, 19), `game-arena` (game servers, 22), `comply-audit`
  (compliance, 19), `iac-terraform` (infra as code, 16), `ml-trainer` (ML
  training, 15), `pay-fx` (payments in CLP, JPY, MXN, BRL, COP, KWD, 16).
- **`same`:** paraphrased bodies and titles, reorderings, small edits and 19
  translations (9 en to es: `g003`, `g006`, `g009`, `g023`, `g024`, `g030`,
  `g046`, `g048`, `g057`; 10 es to en: `g022`, `g027`, `g034`, `g042`, `g050`,
  `g052`, `g054`, `g058`, `g059`, `g060`). `topic_key`: the same key in both
  saves in 10 pairs, a different key for the same memory in 3 (`g017`, `g046`,
  `g060`), on one save only in 7 (`g005`, `g014`, `g016`, `g022`, `g032`, `g044`,
  `g057`), absent otherwise.
- **`update`:** the second save changes a value and adds new facts; its `keep`
  lists only the new or changed facts. 11 pairs carry the same `topic_key` in
  both saves.
- **`different`:** same component and most of the words but another decision,
  cause or aspect (two bugs with one symptom, two settings of one component,
  rule and counterpart); same project, another subject; four `personal`-scope
  preference pairs (`g095`, `g118`, `g129`, `g148`); 9 pairs with two different
  `topic_key`s and none sharing one; about eight pairs whose title copies or
  closely echoes a title of a `same` pair in another project (`g109`, `g130`,
  `g131`, `g132`, `g134`) or in the same project with other content (`g124`,
  `g135`, `g143`).
- **Rules not fully met:** (1) A pair has one project and one scope, so a twin
  in another project or scope exists only across pairs, never as the two saves
  of one pair. (2) `topic_key` appears in 40 of 150 pairs, a minority, as many
  agents send none. (3) The loader replays every `first` before every
  `second`, so pairs of one project interleave; each pair was written without
  regard to that order. (4) Same model family as the other authors:
  independence rests on not having seen the generator, the first set or any
  detection code. (5) The brief named L10 of the feature document, which does
  not exist yet (the log ends before it); nothing was read in its place. (6)
  Because pairs are replayed in one database, a few near-titled `different`
  pairs in one project (`g124`, `g135`, `g143`) sit close to a `same` or
  `update` pair of the same project; they differ in the fact, which is what
  they test, but a measurement may count them as hard cases.
