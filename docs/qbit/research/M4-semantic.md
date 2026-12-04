# M4: semantic search, research report (T1, S1-S5)

Research only: no product code changed. Spike code is `internal/qbit/eval/m4_*.go` (build tag `eval`); models were downloaded by hand into a temp directory outside the repository and are not committed. Date: 2026-12-04. Branch `research/m4-semantic`, from `d0c2e72` (M4.1 shipped).

## Verdict (S5) and recommendation

> **Update after T4 (real memories, section [Real-memory measurement (T4)](#real-memory-measurement-t4)):** on the user's own memories the +10-point bar **is met when the search is scoped to the project** (RRF(product, embeddings) +15.2 points overall, 95 % CI +10.8 to +20.0; es->en +20.0) and **not met unscoped** (+8.4, CI +4.0 to +12.8). The verdict and recommendation below were written on synthetic data (T1); the updated recommendation is at the end of the T4 section.

**Do not build M4 option 2 as a default now.** The acceptance bar (recall@5 at least +10 points over the current product, latency and size inside the gates) is **not met**:

| Bar | Measured | Met |
| --- | --- | --- |
| recall@5 +10 points vs the current product (M4.1 tiers) | best fusion, RRF(product, embeddings): **E2 +1.6, held-out +1.6, held-out 2 +9.6** points; pooled over the 950 queries about +3.7. Embeddings alone are below the product on E2 and held-out (-5.6, -6.4) and equal on held-out 2 (+1.6, not significant). A transformer (multilingual-e5-small, pure Go) does worse: +0.7, -0.8, +1.2 | **No** (held-out 2 comes closest: +9.6, CI +5.6 to +13.6) |
| `mem_search` p95 at 10,000 at least 50 % below Engram (M11 workload) | embedding stage adds 0.85-1.21 ms p95 alone; fused p95 is **-56.8 %** (session 1) and **-47.1 %** (session 2) against Engram. Quick 6-round estimate, noisy; the gate method (20 rounds, bootstrap CI) was not run | **At the edge** (one session passes, one fails) |
| binary growth bounded | code +45,056 bytes (+0.19 %) on the release binary; the model is a download (128 MB int8 or 512 MB f32), never embedded | Yes |
| `mem_save` not blocked | 3.9 ms per memory in the spike (98 % of it my unoptimized tokenizer), in a background worker | Yes |

Why the gain is small (and why a bigger model is not the answer): M4.1 (function words, vocabulary expansion and the OR tiers) already moves es→en recall@5 from 0 % to 65-83 %. Static embeddings are good at topic and acceptable across languages (es→en 48-69 % alone; more on-topic results: same-topic@5 52 % against 48 % for the product), and they fix part of what the vocabulary table does not know (held-out 2, where the table covers 49 % of the Spanish content words: es→es 66 % to 78 %, es→en 65 % to 75 %), but they do not separate near-identical memories of one topic, which is what limits recall@5 on this corpus. The size of the gain depends on how well the vocabulary covers the user's real Spanish: +1.6 where it is well covered, +9.6 where it is not.

**If the user still wants it (T2):** build it opt-in, off by default, as sketched in [How it would be built](#how-it-would-be-built-if-the-user-decides-yes). The better order is the one M4 itself named: measure on real queries first (telemetry: zero-result rate, reformulations, query language) before paying for a 128-512 MB download. Upstream is not a reason to build or to wait (S2): it has an unmerged draft with a smaller scope and an incompatible storage format.

## Environment and method

| Item | Value |
| --- | --- |
| Machine | AMD Ryzen 7 7435HS, 16 threads, 15.5 GiB; Windows 11 + WSL2 Ubuntu (kernel 6.18.58.1), ext4 |
| Runs | recall (E2, held-out) on Windows `go1.27.4`; E4 twins, latency, speed and size in WSL, `go1.26.11`, `CGO_ENABLED=0`; model B on Windows `go1.27.4` (hugot needs Go 1.27) |
| Isolation | temporary `HOME`, `USERPROFILE`, `QBIT_JAY_DATA_DIR`, `PI_CODING_AGENT_DIR`, `QBIT_JAY_NO_IMPORT=1`; nothing of `~/.engram`, `~/.qbit-jay`, `~/.pi` touched |
| Corpus and sets | synthetic E2 corpus, seed `20261128`, 10,000 memories, 6 projects, mean 395 characters; E2 (450 queries), held-out (250), held-out 2 (250), `match_mode` all, limit 10, search scoped to the target's project, as in M4.1 |
| Controls reproduce the baseline | Engram (the tree before M4.1, `2080842`) and the shipped product give exactly the numbers of `BASELINE.md` (E2 85.8 % / 0.757, held-out 86.8 % / 0.738, held-out 2 70.8 % / 0.555; E4 56/64, 60/64, 40/74, 68/74, 35/69, 64/69) |
| Tuning rule | RRF `k`, the embedding weight and the similarity floor chosen on **E2 only**, then used unchanged on the held-out sets; the E4 floor on the E4 dev stream only |
| Model A | `minishlab/potion-multilingual-128M`, revision `73908c3`, MIT, `model.safetensors` sha256 `14b5eb39cb4ce566…` |
| Model B | `intfloat/multilingual-e5-small`, revision `614241f`, MIT, `onnx/model.onnx` sha256 `ca456c06b3a9505d…` |
| Port check (model A) | my pure-Go port against Python `model2vec` 0.11.0 on 1,258 texts (all queries, 300 memories, edge cases): **cosine 1.000000 (min), identical token ids** (`TestM4Reference`) |
| Same-topic@5 | share of the top-5 results with the target's topic (generator ground truth); a proxy for junk, as in the M4.1 precision test, not relevance |

Not run: the M11 gate protocol (20 interleaved rounds, bootstrap CI). The latency below is the "quick 6-round estimate", store level, two sessions, interleaved variants after a warm-up.

## S2: upstream (checked 2026-12-04)

Upstream `main` is still `11521f4` (2026-11-24), qbit-jay's starting commit: no commit after it (GitHub compare, 0 ahead); latest release `v3.7.2` (2026-11-14). The `embedding`, `embedding_model` and `embedding_created_at` columns exist (`internal/store/store.go:1635-1637`, migration `:1951-1953`) and **nothing on `main` reads or writes them**; they are documented as local-only and not synced (`store.go:15560`). Semantic search is in flight upstream as one open draft:

| Item | State | What it says |
| --- | --- | --- |
| [Issue #233](https://github.com/Gentleman-Programming/engram/issues/233) "Add semantic search layer on top of FTS5" | open, `status:approved`, opened 2026-04-25 | [maintainer 2026-05-27](https://github.com/Gentleman-Programming/engram/issues/233#issuecomment-4555254075): design-gated, no PR before a design. [danielgap's design](https://github.com/Gentleman-Programming/engram/issues/233#issuecomment-6114188152) (2026-10-11): reserved BLOB + brute-force cosine, OpenAI-compatible local provider (Ollama), opt-in, phases (lexical `any` retry, then semantic only to rescue empty results, no RRF). [dnlrsls's decision](https://github.com/Gentleman-Programming/engram/issues/233#issuecomment-6327385598) (2026-10-21): first MVP is **explicit, opt-in, semantic-only**; FTS5 and `all`/`any` unchanged; no rescue, no automatic indexing, no RRF, no universal threshold, no remote providers; explicit `engram embed`; errors instead of lexical fallback |
| [PR #2006](https://github.com/Gentleman-Programming/engram/pull/2006) "feat(search): add opt-in local semantic retrieval" | **draft, not merged**, opened 2026-10-22, last update 2026-11-07, 32 commits, +3,448/-57 in 38 files, `mergeable_state` dirty, CI and maintainer review pending | Ollama on loopback only (`ENGRAM_EMBEDDING_MODEL` required, no default model, never downloads weights); `search_mode=semantic` on CLI, HTTP and MCP; cache in the `embedding` BLOB as **JSON** (version, model identity and digest, dimensions, SHA-256 of every other column, float64 vector); any new save or pin invalidates the whole selected corpus, `engram embed` re-embeds everything; semantic failures are errors. A tester ([2026-11-07](https://github.com/Gentleman-Programming/engram/pull/2006#issuecomment-6712925968)) found a blocker (`truncate:false` makes long observations return HTTP 400 and abort the run) |
| [PR #139](https://github.com/Gentleman-Programming/engram/pull/139) hybrid FTS5 + RRF | closed unmerged 2026-04-12 | maintainer: Engram's core is one binary, one SQLite file, zero external dependencies; requiring Ollama or OpenAI breaks it |
| [#21](https://github.com/Gentleman-Programming/engram/issues/21), [#24](https://github.com/Gentleman-Programming/engram/issues/24), [#168](https://github.com/Gentleman-Programming/engram/issues/168), [#720](https://github.com/Gentleman-Programming/engram/issues/720) | closed: #21 and #24 as "long-term consideration" (2026-03-13), #168 not planned (2026-05-27), #720 not planned, duplicate of #233 (2026-08-24) | #720 is the Spanish-query-against-English-memory report; libSQL rejected on #21/#24 (CGO, no Windows) and sqlite-vec is CGO too (danielgap on #233) |
| #633-#639 (2026-07-20) | closed | created in upstream by mistake by a contributor and moved to their fork; not upstream work |

Field data posted on #233 that bears on this report: [simon-lee-1](https://github.com/Gentleman-Programming/engram/issues/233#issuecomment-5612483306) (2026-09-10, 142 real queries judged blind, one corpus, 1.2k memories, v2.0.0-rc.9): top-1 46.5 % default, 53.5 % with an `any` retry on empty, **59.9 % dense vectors (1024-d local model), 54.2 % RRF of the two**, i.e. RRF no better than its lexical half and worse than the vector half; [SantiPMendoza](https://github.com/Gentleman-Programming/engram/issues/233#issuecomment-6494987152) (2026-10-29, 812 memories, Spanish/English): bge-m3 83-91 % recall@3, equal-weight RRF **worse** (70-78 %), about 110 ms per query on CPU, 2.8 GB resident, 21 minutes to embed 1,194 chunks. Both point where my numbers do: fusion by RRF is not automatically better than the better single arm; M4.1 here plays the role of their lexical retry.

**Align or not.** Do not align the implementation; align the boundaries:

- Same reserved columns, derived and local-only, never in sync payloads: yes.
- Opt-in, default off, model identity recorded per row, never compare vectors of two models: yes (danielgap's and dnlrsls's points).
- Storage format: **no**. Upstream's JSON float64 plus a fingerprint of every column is incompatible with a compact binary vector and with background, incremental embedding. qbit-jay writes its own `embedding_model` identifier (`qbit:` prefix) and treats any other value as foreign and unreadable; upstream's reader fails closed on a malformed cache and asks for `engram embed`, so the two never read each other's vectors by accident. Engram import (`internal/qbit/engramimport`) is a whole-database backup copy, so an Engram cache written by PR #2006 would arrive in the three columns: qbit-jay must ignore any row whose `embedding_model` is not its own and may overwrite it (derived state).
- Search shape: **no**. Upstream's MVP is a separate `semantic` mode with no fusion and no fallback; M4's requirement is fusion with BM25 and the M4.1 tiers. There is no design to collide with, and no shared code to reuse (Ollama provider, full-corpus rebuild).
- Watch: monthly, as `UPSTREAM-WATCH.md` says. If PR #2006 merges, re-read the column contract once.

## S3: option survey

Languages: all rows below include Spanish and English. "Pure Go" means a build with `CGO_ENABLED=0` and no native library at run time. Speeds are this machine, measured by me where a number is given; "(vendor)" means a claim I did not verify.

| # | Option | License | Size on disk | Dim | Pure Go | Embed per memory (this machine) | Query embed | RAM | Verdict |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| A | **potion-multilingual-128M** (model2vec static; 101 languages; distilled from bge-m3) | MIT | 512 MB f32 (500,353 tokens x 256); 128 MB int8 (measured loss at most 0.4 points) | 256 | **Yes**: ~400 lines, port verified against Python | 3.9 ms single thread (98 % is my map-based tokenizer; the vector math is 0.07 ms), 0.38-0.44 ms with 16 threads | 0.09-0.13 ms | 623 MiB RSS table in RAM (f32), 354 MiB int8, 134 MiB with rows read from disk on demand, most of it the spike's tokenizer map (not measured separately) | **spiked** |
| B | potion-base-8M / 32M, potion-retrieval-32M | MIT | 30 / 129 / 129 MB | 256 | Yes | similar | similar | small | English models (the 8M config names the tokenizer `baai/bge-base-en-v1.5`): not usable for Spanish queries; not measured |
| C | static-similarity-mrl-multilingual-v1 (sentence-transformers static, 50 languages, Matryoshka) | Apache-2.0 | 434 MB f32, 108 MB int8 ONNX | 1024 (truncatable) | Yes in principle (WordPiece tokenizer to write) | like A | like A | 4x A's vectors | not spiked. Its card lists better bitext mining than A (50.6 against 40.7), retrieval 41.2 against 37.9, same mean (47.2 against 47.3) |
| D | **multilingual-e5-small** through hugot's pure-Go GoMLX backend (ONNX, 12 layers, 118M params, 100 languages) | MIT (hugot and GoMLX Apache-2.0) | 470 MB fp32 ONNX | 384 | **Yes** (no CGO) | **134 ms** (22.4 min for 10,000; batch 32 by length, 16 threads); 18.7 ms with `GOEXPERIMENT=simd` (128-memory sample, 11x faster; experimental flag of Go 1.27, vectors not compared with the plain build) | **32 ms** (4.0 ms with simd): more than the whole product p95 | heap 1.8-2.8 GiB while embedding | **spiked**; recall below |
| E | paraphrase-multilingual-MiniLM-L12-v2 (same size and architecture as D) | Apache-2.0 | 470 MB | 384 | Yes via hugot | like D | like D | like D | not measured; D's cost applies |
| F | Larger multilingual models: bge-m3 (MIT, 2.3 GB of weights), EmbeddingGemma-300M (Gemma terms, 303M; the card is gated, so its languages and memory were not checked), Qwen3-Embedding-0.6B (Apache-2.0), arctic-embed-m-v2.0 (Apache-2.0, 305M) | per model | 0.6-2.3 GB | 768-1024 | **No**: an external runtime: Ollama / llama.cpp server on loopback (upstream's PR #2006 route), or llama.cpp loaded with purego (no CGO at build, native library at run time: [yzma](https://github.com/hybridgroup/yzma), [kelindar/search](https://github.com/kelindar/search), MIT, Go 1.27) | field data on #233: bge-m3, 21 min for 1,194 chunks (about 1 s each) | about 110 ms (field data) | 2.8 GB resident (field data) | best quality, worst cost; not measured here |
| G | ONNX Runtime (any model) | MIT | native library + model | | **No**: a native library and, in hugot, the `ORT` build tag | | | | outside the "no CGO by default" rule |
| H | sqlite-vec / libSQL vector | Apache-2.0 | | | **No**: CGO or WASM; rejected upstream on #24 and #233 | | | | brute force in Go is enough at this size |
| I | No neural model: the M4.1 vocabulary, stems and tiers | the project's own | 218-entry text file | | Yes | 0 | 0 | 0 | shipped; what everything above is compared with |

Sources: Hugging Face API and model cards (sizes, licenses, languages, parameters, 2026-12-04); [hugot README](https://github.com/knights-analytics/hugot) ("the Go backend is designed for simpler workloads, environments that disallow cgo, and for smaller models such as all-MiniLM-L6-v2 ... move to a C backend such as XLA or ORT for performance requirements"; v0.9.0, 2026-11-24, Apache-2.0); [ken](https://github.com/townsendmerino/ken) (MIT, pure-Go BM25 + model2vec + RRF, fetches its 60 MB `potion-code-16M` model on first run: the same shape as the recommendation below). I found no maintained pure-Go GGUF inference engine for embedding models (GitHub searches 2026-12-04); GGUF routes go through llama.cpp.

**Brute-force cosine, top 10, one query** (random unit vectors; the cost depends only on count and dimension):

| Vectors | Dim | float32, 1 thread | float32, 16 threads | int8 + scale, 1 thread | RAM float32 / int8 |
| --- | --- | --- | --- | --- | --- |
| 10,000 | 256 (A) | 1.17 ms | 0.50 ms | 2.45 ms | 9.8 / 2.4 MiB |
| 100,000 | 256 (A) | 12.4 ms | 4.4 ms | 24.2 ms | 97.7 / 24.4 MiB |
| 10,000 | 384 (D) | 1.77 ms | 1.04 ms | 3.50 ms | 14.6 / 3.7 MiB |
| 100,000 | 384 (D) | 18.0 ms | 6.2 ms | 37.1 ms | 146.5 / 36.6 MiB |

int8 saves memory but is slower in pure Go (no SIMD). The search is project-scoped, so the real scan is over one project (on the E2 corpus, up to 3,063 memories: about 0.5 ms, measured below), not over all vectors.

**Computing embeddings without blocking `mem_save`** (all options): after the save commits, the id goes to a bounded in-memory queue; one low-priority worker embeds and writes `embedding`, `embedding_model`, `embedding_created_at` in its own short transaction; rows with a NULL or stale embedding are re-found by a periodic scan, which also does the backfill after the model is first enabled. A: about 4 ms per memory (40 s for 10,000 memories, one thread); D: seconds per hundred memories (below); F: HTTP to the daemon, slowest, needs retry and a "provider down" state.

## S4: spike measurements

### Recall@5 / MRR on the three query sets (model A, f32, 10,000 memories)

RRF = Reciprocal Rank Fusion, score = sum of w / (k + rank), over the lexical list (top 20, the store's cap) and the embedding list (top 20 by cosine in the project). Chosen on E2 only: **k = 10, embedding weight 0.5, no similarity floor** (grid k 10/30/60, weight 0.5/1/2, floor none/0.3/0.4/0.5; the optimum is at the edge of the grid; E2 recall@5 ranges 84.4-87.3 % across it for the product fusion). The row "k=60, weight 1" is the textbook setting, untuned.

**E2 (450 queries; es→en 69, es→es 162, en→en 138, en→es 81).** Zero-result rate in the last column.

| System | es→en | es→es | en→en | en→es | overall | zero |
| --- | --- | --- | --- | --- | --- | --- |
| Engram (BM25) | 0.0 / 0.000 | 73.5 / 0.672 | 69.6 / 0.640 | 8.6 / 0.058 | 49.3 / 0.449 | 44.0 % |
| product, function words only | 0.0 / 0.000 | 92.0 / 0.860 | 84.1 / 0.785 | 13.6 / 0.083 | 61.3 / 0.565 | 29.8 % |
| **product, M4.1 tiers (shipped)** | 78.3 / 0.588 | 98.8 / 0.913 | 97.8 / 0.901 | 45.7 / 0.347 | **85.8 / 0.757** | 0.9 % |
| embeddings only | 47.8 / 0.272 | 100.0 / 0.861 | 99.3 / 0.893 | 35.8 / 0.233 | 80.2 / 0.668 | 0.0 % |
| RRF(Engram, emb) | 47.8 / 0.264 | 100.0 / 0.905 | 99.3 / 0.902 | 38.3 / 0.252 | 80.7 / 0.688 | 0.0 % |
| RRF(product off, emb) | 46.4 / 0.253 | 100.0 / 0.923 | 99.3 / 0.913 | 40.7 / 0.251 | 80.9 / 0.696 | 0.0 % |
| **RRF(product tiers, emb)** | 82.6 / 0.566 | 99.4 / 0.925 | 100.0 / 0.902 | 45.7 / 0.326 | **87.3 / 0.755** | 0.0 % |
| RRF(product tiers, emb), k=60 w=1 | 71.0 / 0.503 | 99.4 / 0.918 | 100.0 / 0.906 | 43.2 / 0.316 | 85.1 / 0.743 | 0.0 % |
| RRF(product without the approximate tier, emb) | 78.3 / 0.597 | 100.0 / 0.922 | 99.3 / 0.913 | 40.7 / 0.251 | 85.8 / 0.749 | 0.0 % |
| append: product tiers, then embeddings | 84.1 / 0.609 | 99.4 / 0.919 | 100.0 / 0.908 | 45.7 / 0.347 | 87.6 / 0.765 | 0.0 % |

**Held-out (250: es→en 150, es→es 50, en→en 50)**, constants frozen from E2:

| System | es→en | es→es | en→en | overall | zero |
| --- | --- | --- | --- | --- | --- |
| Engram (BM25) | 0.0 / 0.000 | 40.0 / 0.372 | 52.0 / 0.520 | 18.4 / 0.178 | 74.0 % |
| product, function words only | 2.0 / 0.017 | 66.0 / 0.620 | 54.0 / 0.530 | 25.2 / 0.240 | 68.0 % |
| **product, M4.1 tiers (shipped)** | 82.7 / 0.642 | 88.0 / 0.823 | 98.0 / 0.940 | **86.8 / 0.738** | 0.8 % |
| embeddings only | 69.3 / 0.498 | 94.0 / 0.816 | 100.0 / 0.922 | 80.4 / 0.646 | 0.0 % |
| RRF(Engram, emb) | 69.3 / 0.496 | 94.0 / 0.796 | 100.0 / 0.917 | 80.4 / 0.640 | 0.0 % |
| RRF(product off, emb) | 69.3 / 0.488 | 94.0 / 0.873 | 100.0 / 0.907 | 80.4 / 0.649 | 0.0 % |
| **RRF(product tiers, emb)** | 83.3 / 0.656 | 92.0 / 0.833 | 100.0 / 0.960 | **88.4 / 0.752** | 0.0 % |
| RRF(product tiers, emb), k=60 w=1 | 79.3 / 0.610 | 94.0 / 0.848 | 100.0 / 0.960 | 86.4 / 0.728 | 0.0 % |
| RRF(product without the approximate tier, emb) | 72.7 / 0.605 | 94.0 / 0.850 | 100.0 / 0.910 | 82.4 / 0.715 | 0.0 % |
| append: product tiers, then embeddings | 82.7 / 0.643 | 90.0 / 0.843 | 100.0 / 0.960 | 87.6 / 0.747 | 0.0 % |

**Held-out 2 (250)**, constants frozen from E2:

| System | es→en | es→es | en→en | overall | zero |
| --- | --- | --- | --- | --- | --- |
| Engram (BM25) | 0.0 / 0.000 | 4.0 / 0.040 | 20.0 / 0.185 | 4.8 / 0.045 | 87.6 % |
| product, function words only | 0.7 / 0.007 | 14.0 / 0.140 | 24.0 / 0.220 | 8.0 / 0.076 | 82.0 % |
| **product, M4.1 tiers (shipped)** | 65.3 / 0.474 | 66.0 / 0.525 | 92.0 / 0.827 | **70.8 / 0.555** | 1.6 % |
| embeddings only | 65.3 / 0.454 | 66.0 / 0.514 | 100.0 / 0.890 | 72.4 / 0.553 | 0.0 % |
| RRF(Engram, emb) | 64.7 / 0.442 | 68.0 / 0.534 | 98.0 / 0.860 | 72.0 / 0.544 | 0.0 % |
| RRF(product off, emb) | 64.0 / 0.432 | 70.0 / 0.562 | 100.0 / 0.870 | 72.4 / 0.546 | 0.0 % |
| **RRF(product tiers, emb)** | 75.3 / 0.526 | 78.0 / 0.606 | 98.0 / 0.899 | **80.4 / 0.616** | 0.0 % |
| RRF(product tiers, emb), k=60 w=1 | 72.7 / 0.534 | 74.0 / 0.594 | 100.0 / 0.902 | 78.4 / 0.619 | 0.0 % |
| RRF(product without the approximate tier, emb) | 72.0 / 0.510 | 70.0 / 0.537 | 100.0 / 0.870 | 77.2 / 0.587 | 0.0 % |
| append: product tiers, then embeddings | 68.7 / 0.486 | 68.0 / 0.535 | 98.0 / 0.867 | 74.4 / 0.572 | 0.0 % |

**Paired against the shipped product** (overall recall@5 difference, 95 % bootstrap CI over queries; "lost" = queries whose top-5 hit the product had and the system does not; "gained" the reverse):

| System | E2 | Held-out | Held-out 2 |
| --- | --- | --- | --- |
| embeddings only | -5.6 (-8.9 to -2.2), lost 42, gained 17 | -6.4 (-12.0 to -0.8), 33 / 17 | +1.6 (-4.8 to +8.0), 33 / 37 |
| **RRF(product tiers, emb), tuned** | **+1.6** (-0.2 to +3.3), 5 / 12 | **+1.6** (-1.2 to +4.4), 5 / 9 | **+9.6** (+5.6 to +13.6), 2 / 26 |
| RRF(product tiers, emb), k=60 w=1 | -0.7 (-3.1 to +1.8), 16 / 13 | -0.4 (-4.4 to +3.6), 14 / 13 | +7.6 (+2.4 to +13.2), 15 / 34 |
| RRF(product without the approximate tier, emb) | +0.0 (-2.4 to +2.4), 15 / 15 | -4.4 (-9.6 to +0.8), 27 / 16 | +6.4 (+0.8 to +12.0), 18 / 34 |
| append: product tiers, then embeddings (keeps every product result in place) | +1.8 (+0.7 to +3.1), **0** / 8 | +0.8 (+0.0 to +2.0), **0** / 2 | +3.6 (+1.6 to +6.0), **0** / 9 |

Reading:

- Fusion without the lexical tiers is worse than the product: the vocabulary and the OR tiers find what the static model cannot (es→en: 78.3 / 82.7 % lexical against 47.8 / 69.3 % embeddings only). Fusion with the tiers is better than either, by +1.6 / +1.6 / +9.6 points. Only the **append** policy meets the M4.1 rule "the original results stay a prefix" (0 lost), at +1.8 / +0.8 / +3.6.
- Replacing the loose "approximate" tier by embeddings is not better (held-out -4.4): the tier is noisy but it has recall.
- Same-topic@5: embeddings only 52.3 / 51.1 / 53.1 %, product tiers 48.3 / 43.8 / 44.8 %, RRF(product, emb) 48.9 / 45.3 / 47.6 %: what embeddings add is mostly better-on-topic filler, which the recall metric under-counts.
- The corpus is synthetic and templated: thousands of memories share a topic and component and differ in the technology or a number, which embeddings cannot tell apart, so recall@5 of the target memory is capped for any dense model on it. Real memories vary more; that could favour embeddings. Not measurable here.
- int8 table (128 MB instead of 512 MB): embeddings only 80.2 / 80.8 / 72.4 % against 80.2 / 80.4 / 72.4 % for f32; RRF(product, emb) 87.3 / 88.0 / 80.4 % against 87.3 / 88.4 / 80.4 %: at most 0.4 points.

### Model B: multilingual-e5-small, pure-Go transformer

multilingual-e5-small, vectors computed outside the repository by hugot v0.9.0 (`NewGoSession`, pure Go, Go 1.27.4) with the model's prefixes (`passage: ` for memories cut at 800 characters, `query: ` for queries), cosine of normalized 384-d vectors; the same sets, fusion code and E2-chosen constants (k = 10, weight 0.5). Memories of the E2 corpus are embedded as title + content, as for model A.

| Set (overall recall@5) | embeddings only | RRF(product tiers, emb) vs product (95 % CI) | append vs product |
| --- | --- | --- | --- |
| E2 | 74.7 % (es→en **2.9 %**, es→es 98.8 %, en→en 98.6 %, en→es 46.9 %) | 86.4 %, **+0.7** (-0.7 to +2.2) | +0.7 (0.0 to +1.6), 0 lost |
| Held-out | 52.8 % (es→en **23.3 %**, es→es 96.0 %, en→en 98.0 %) | 86.0 %, **-0.8** (-4.0 to +2.4) | +0.8 (0.0 to +2.0), 0 lost |
| Held-out 2 | 41.6 % (es→en **12.0 %**, es→es 74.0 %, en→en 98.0 %) | 72.0 %, **+1.2** (-2.8 to +5.2) | +1.6 (+0.4 to +3.2), 0 lost |

The model is better than A inside one language (es→es 74.0 against 66.0 % on held-out 2, 96.0 against 94.0 % on held-out) and **much worse across languages**: a Spanish query ranks the Spanish memories of the same topic above the English target. The signal is there, drowned by the language bias: restricting the candidates to the English memories of the project (diagnostic only, it uses the memory language as ground truth) es→en recall@5 is 72.5 / 81.3 / 61.3 % for model B and 91.3 / 90.0 / 87.3 % for model A, against 2.9 / 23.3 / 12.0 % and 47.8 / 69.3 / 65.3 % over all memories. Model A (distilled from bge-m3) is the better cross-language retriever here, at 1/30 of the cost; model B's E4 twin candidates are about as good as A's (below). The k=60 / weight 1 fusion is -4.4 / -8.0 / -6.4 points against the product, so B's fusion also needs per-model tuning. Cost: 134 ms per memory and 32 ms per query in plain pure Go, 18.7 and 4.0 ms with `GOEXPERIMENT=simd` (an experimental flag; one 128-memory sample), against a whole-call `mem_search` p95 of 14.5-17.4 ms: **a transformer in pure Go cannot sit on the query path inside the latency gate**, and it would need 1.8-2.8 GiB of heap while embedding. A transformer is not the way to reach the bar here.

E4 with model B (same method, cosine range 0.80-0.95, floor chosen on dev = 0.94): T4 + embeddings 60/64 dev (same as T4), 69/74 held-out (+1), 65/69 held-out 2 (+1; translations 15/19 against 14/19); embeddings only 79.7 / 63.5 / 53.6 % recall at 54 / 100 / 100 % precision. Post-hoc floors 0.86-0.90: held-out 100 % recall at 45-75 % precision, held-out 2 translations 16-18 of 19 at 43-73 % precision. Same conclusion as for A: small extra, a precision price.

### E4: twin candidates (what `mem_save` shows as the memory a save probably repeats)

Same replay as T4 (MCP handler, 2,000 background rows, nothing merged); the embedding candidates (same project and scope, top 2 by cosine of the text of the save, from a floor) are added to what the handler returned. The floor was chosen on the **dev stream** by F1 of candidate recall and precision. Recall = strays shown their twin; precision = entries on repeat saves that are the same memory.

Floor sweep on the dev stream (selection data; "title + emb" = Engram's title candidates plus embeddings; "T4 + emb" = T4 plus up to 2 embedding extras):

| Floor | emb only: recall / precision / entries on first saves | T4 + emb: recall / precision |
| --- | --- | --- |
| 0.50 | 96.9 % / 29.3 % / 151 | 96.9 % / 20.8 % |
| 0.60 | 92.2 % / 35.7 % / 96 | 93.8 % / 23.2 % |
| 0.70 | 82.8 % / 47.4 % / 48 | 93.8 % / 27.5 % |
| 0.80 | 78.1 % / 74.2 % / 12 | 93.8 % / 32.1 % |
| 0.85 | 71.9 % / 90.9 % / 3 | 93.8 % / 33.5 % |
| 0.90 | 64.1 % / 96.2 % / 1 | 93.8 % / 33.6 % |

Chosen on dev: 0.85 (emb only), 0.85 (title + emb), 0.90 (T4 + emb). Result on all three streams (held-out sets run once):

| System | Dev (64 strays) | Held-out (74) | Held-out 2 (69) | Held-out 2 translations (19) |
| --- | --- | --- | --- | --- |
| Engram, title candidates only | 87.5 % / 32.2 % | 54.1 % / 66.7 % | 50.7 % / 71.4 % | 8 |
| **T4 lexical twins (shipped)** | 93.8 % / 32.5 % | 91.9 % / 77.3 % | 92.8 % / 82.1 % | 14 |
| embeddings only, floor 0.85 | 71.9 % / 90.9 % | 25.7 % / 100 % | 14.5 % / 100 % | 1 |
| title + embeddings, floor 0.85 | 89.1 % / 33.5 % | 66.2 % / 71.0 % | 59.4 % / 74.5 % | 8 |
| T4 + embeddings, floor 0.90 | 93.8 % / 33.6 % | 91.9 % / 77.3 % | 92.8 % / 82.1 % | 14 |

At the floors the dev stream chose, embeddings add nothing to T4 and alone are far below it: a static model's cosine between a text and its translation is below 0.85 (the dev translations, 11 strays: emb only 0 of 11, T4 7 of 11). A **post-hoc** look at lower floors, after the numbers above were fixed and not used to select anything, shows what the floor trades (T4 + emb, recall / precision; held-out 2 translations in brackets):

| Floor | Dev | Held-out | Held-out 2 |
| --- | --- | --- | --- |
| T4 alone | 93.8 / 32.5 % | 91.9 / 77.3 % | 92.8 / 82.1 % (14) |
| 0.70 | 93.8 / 27.5 % | 95.9 / 77.2 % | 94.2 / 81.2 % (15) |
| 0.60 | 93.8 / 23.2 % | 98.6 / 76.8 % | 95.7 / 75.0 % (16) |
| 0.50 | 96.9 / 20.8 % | 100 / 64.9 % | 97.1 / 59.8 % (17) |

So embeddings could add 2 to 5 of the 6 strays T4 misses at about the same precision (floor 0.6-0.7), mainly translations; but that floor is not what the dev stream supports and the dev stream gains nothing from it. **Verdict for E4: not a reason to build; a possible small extra if embeddings exist for search anyway.** T4 already beats Engram by 6 (dev) and 38-42 (held-out) points of recall; embeddings do not beat T4 at the floor the dev stream chose.

### Latency, size and speed

**`mem_search` p95 at 10,000 memories** (WSL ext4, FTS compacted, store level, 6 interleaved rounds after a warm-up, ms). Engram run in the same session right before (its own store call, no compaction). "Stage" = encode the query + scan the project's vectors (model A, f32 in RAM, 10,000 vectors); "fused" = store call at limit 20 + stage + RRF.

| Workload | Session | Engram p95 | Product p95 | Stage alone p50 / p95 | Fused p95 | Fused vs product | Fused vs Engram |
| --- | --- | --- | --- | --- | --- | --- | --- |
| M11 (300 queries; the gate) | 1 | 36.80 | 14.51 | 0.50 / 0.85 | 15.90 | +1.39 (+9.6 %) | **-56.8 %** |
| M11 | 2 | 38.92 | 17.40 | 0.63 / 1.21 | 20.57 | +3.17 (+18.2 %) | **-47.1 %** |
| E2 (450 queries; not a gate) | 1 | 43.54 | 57.25 | 0.59 / 1.22 | 60.35 | +3.10 (+5.4 %) | +38.6 % |
| E2 | 2 | 48.05 | 58.91 | 0.60 / 1.10 | 60.15 | +1.24 (+2.1 %) | +25.2 % |

Medians on M11: product 5.97 / 6.73 ms, fused 7.10 / 8.24 ms (+1.1 / +1.5 ms). Session 2 was noisier (per-round p95 of the product 14.7-19.6 ms): the product alone was -55.3 % against Engram there, against -60.6 % in session 1, which is the M4.1 margin (9-10 points) being spent. The embedding stage costs about 1 ms; the gate is held in one session and missed in the other, so **the margin is thin and the 20-round protocol is needed before any claim**. Levers, not measured: run the stage only when the lexical search returned fewer than 5 non-approximate results, keep the project partition warm, scan in parallel.

**Embedding speed, model A** (one process per storage mode; 2,000 memories of 396 characters, 77 tokens on average):

| Table held | Load | RSS after load | Per memory, 1 thread (tokenizing alone) | Per query | Per memory, 16 threads |
| --- | --- | --- | --- | --- | --- |
| f32 in RAM | 1.13 s | 623 MiB | 3.93 ms (3.85) | 0.099 ms | 0.38 ms |
| int8 in RAM | 1.50 s | 354 MiB | 4.34 ms (4.21) | 0.134 ms | 0.42 ms |
| rows read from disk on demand | 0.54 s | 134 MiB | 4.73 ms (3.97) | 0.110 ms | 0.39 ms |

The time is the tokenizer (a Unigram Viterbi over a 500,353-entry Go map, 98 % of the total); a trie should cut both the time and the map's memory; estimated, not measured.

**Size.** Release binary (`CGO_ENABLED=0`, `-trimpath -ldflags '-s -w'`, WSL): 23,953,570 bytes now; with the model-A loader, tokenizer and `x/text/unicode/norm` use linked in: 23,998,626 bytes, **+45,056 bytes (+0.19 %)**. Per memory in the database: 1,024 bytes (f32 x 256), 10 MB at 10,000, 98 MB at 100,000 (24 MB int8). The model itself is a separate file: 512 MB, or 128 MB re-quantized to int8.

## How it would be built, if the user decides yes

1. **Storage (reserved columns, own format).** `embedding` = a small header (magic, kind, dimension) and the little-endian float32 vector; `embedding_model` = `qbit:potion-multilingual-128M:73908c3:f32x256` (model revision, tokenizer and normalization version); `embedding_created_at` = UTC timestamp. A row is fresh when the model matches and `embedding_created_at >= updated_at`. A row with another `embedding_model` (for example, one imported from an Engram database that used PR #2006) is foreign: never read, overwritten by the worker only. The columns stay local-only: nothing in sync payloads.
2. **Background embedding.** After the save commits, enqueue the id in a bounded channel (a full queue is not an error: the periodic scan, on the same idle schedule as the FTS compaction of M11, finds rows with NULL or stale vectors); one low-priority worker embeds and writes in its own transaction under the existing write guard. The embedding is about 4 ms here (below 1 ms with a trie), against 55-95 ms for `mem_save` itself, so even this is far below the save, but it stays out of the save path. Backfill at enable time: 40 s for 10,000 memories on one thread.
3. **Index.** Built lazily at the first semantic search from the rows whose model matches: id, project, vector; partitioned by project; refreshed by a watermark (max id and max `updated_at`). Brute force dot product: 0.5 ms for the largest project at 10,000; at 100,000 total about 12 ms on one thread, so keep the per-project scan and add goroutine chunks over 50,000. No ANN, no sqlite-vec (CGO).
4. **Fusion.** Keep the whole M4.1 pipeline as it is. When the model is installed, take the lexical top 20 and the embedding top 20 of the project and fuse by RRF (k = 10, embedding weight 0.5; k = 60, weight 1 loses 2.2 points on E2) or, if the M4.1 prefix rule is wanted, **append** the embedding results behind the product's (0 lost, +0.8 to +3.6). Results found only by embeddings carry `match: semantic`, next to `expanded` and `approximate`. Switch `QBIT_JAY_SEARCH_SEMANTIC=off|auto`; with no model the search is byte-for-byte today's.
5. **Opt-in and delivery.** Off by default. `qbit-jay embeddings enable` downloads `model.safetensors` and `tokenizer.json` from Hugging Face (public, no account; MIT, so the license notice travels with the file) into the data directory, verifies the pinned SHA-256, re-quantizes to int8 (128 MB) and starts the backfill; `doctor` reports model, rows embedded, queue length. Embedding the model in the binary would add 128-512 MB (+530 % to +2,140 %), which the "binary growth bounded" bar rules out; a download keeps the binary at +45 KB and the no-internet default intact (the product works fully without it). Same shape as `ken`, which fetches its model on first run. Free-tier: nothing here is metered.
6. **Not part of it.** Remote or Ollama providers (upstream's route, F above) can be a later provider behind the same interface; E4 twin extras (post-hoc +2 to +5 hits, not supported by the dev stream); chunking of long memories.
7. **Before building, re-measure** the gate with the 20-round protocol, and run the telemetry M4 asked for on real queries, because the gain here depends on how poorly the vocabulary table covers the user's Spanish: +1.6 points where it covers well, +9.6 where it covers half.

## Not verified here

- Everything is the synthetic corpus and its LLM-written query sets (closed lexicon, templated memories): real Spanish/English memories were not used. Recall of the target memory, not relevance of the results, is measured; same-topic@5 is a proxy.
- Model B ran at 10,000 memories on one prefix convention (`query:` / `passage:`, memories cut at 800 characters); a different recipe may move it, but its language bias is a known property of the model family and is shown by the English-only diagnostic. Larger models (F) were not run; model C was not spiked; the `simd` speed-up is one sample on one machine.
- Latency is store level, two noisy sessions of 6 rounds, one machine; not through MCP, not at 100,000 memories in the product, no 20-round bootstrap. The M4.1 E2-workload overhead is as documented there.
- The tokenizer is an approximation of SentencePiece's precompiled normalizer (Unicode NFKC, control characters to spaces, plus the model's own punctuation rules); it is exact on the 1,258 reference texts, which include accents and a few unusual characters, not on all of Unicode. Truncation: 512 tokens, as model2vec.
- E4: the floor choice (F1 on the dev stream) is one defensible rule; another would give another floor. The post-hoc table is not a result.
- RRF constants sit at the edge of the E2 grid; a wider grid might gain a little on E2. The held-out numbers were not used to change anything, but the first held-out output was visible before the grid was widened, so no wider grid was run.

## Reproduce

From the repository root with the isolation variables set; models in a directory outside the repo (`huggingface.co/minishlab/potion-multilingual-128M`: `model.safetensors`, `tokenizer.json`, `config.json`).

```sh
# lexical top-20 per query (three trees: Engram = the tree before M4.1 with a copy of the dump test; product = QBIT_JAY_SEARCH_EXPAND=auto; off)
QBIT_JAY_M4_DUMP=<f> QBIT_JAY_SEARCH_EXPAND=auto go test -tags eval -run TestM4DumpLexical ./internal/qbit/eval/
# reference check against Python model2vec (pip install model2vec numpy tokenizers safetensors)
QBIT_JAY_M4_REF=<dir> go test -tags eval -run TestM4RefDump ./internal/qbit/eval/
python m4-reference.py <model dir> <dir>   # docs/qbit/research/m4-reference.py
QBIT_JAY_M4_MODEL=<model dir> QBIT_JAY_M4_REF=<dir> go test -tags eval -run TestM4Reference -v ./internal/qbit/eval/
# recall: E2 and both held-out sets (embeddings cached under QBIT_JAY_M4_CACHE; QBIT_JAY_M4_STORAGE=int8 for the int8 table)
QBIT_JAY_M4_MODEL=<model dir> QBIT_JAY_M4_LEX=engram=<f>,off=<f>,product=<f> go test -count=1 -tags eval -run TestM4Quality -v ./internal/qbit/eval/
# vectors from another embedder (model B): TestM4DumpTexts (and TestM4DumpE4Texts), embed outside with docs/qbit/research/m4-e5-spike.go.txt
# (a scratch Go module outside the repo: go 1.27, hugot v0.9.0; modes all / list / bench), then QBIT_JAY_M4_VECS=<dir> (TestM4Quality)
# or QBIT_JAY_M4_E4VECS=<dir> with QBIT_JAY_M4_FLOORS=0.80,0.84,0.88,0.92,0.94 (TestM4Twins)
# E4 twin candidates (about 95 s in WSL); QBIT_JAY_M4_POSTHOC=0.5,0.6,0.7 adds the post-hoc rows
QBIT_JAY_M4_MODEL=<model dir> go test -count=1 -tags eval -run TestM4Twins -v ./internal/qbit/eval/
# speed, scan and latency (WSL; one process per QBIT_JAY_M4_ONLY=f32|int8|disk for RSS)
QBIT_JAY_M4_MODEL=<model dir> go test -count=1 -tags eval -run TestM4Speed -v ./internal/qbit/eval/
QBIT_JAY_M4_LAT=1 QBIT_JAY_M4_MODEL=<model dir> go test -count=1 -tags eval -run TestM4Latency -v ./internal/qbit/eval/
```

`go test` caches results: use `-count=1` for every timed run (a first session-2 latency run here was a cached replay of session 1 and was discarded). Engram's latency came from a scratch tree at `11521f4` with the eval files adapted as in `BASELINE.md` (module path, `SearchExpand` and `env` lines of `load.go` removed). Model B was run from a scratch Go module outside the repository (`hugot` v0.9.0, `NewGoSession`).

## Real-memory measurement (T4)

Privacy: the corpus is a read-only copy of the user's Engram database (3,412 live memories, 68 projects, mostly Spanish, many mixed-language) and the 250 queries were written by an independent author (L4: 2-8 word paraphrases of each memory's title and opening text, 150 es->en, 50 es->es, 50 en->en, one query per distinct memory, written without seeing any search code, vocabulary table or result). Both stay outside the repository; the product store ran on further copies (it migrates the database it opens), the source file was never opened for writing, and only the aggregates below are committed. Test: `internal/qbit/eval/m4_real_test.go` (inputs only from environment variables, never prints text).

Nothing was retuned: the model is `potion-multilingual-128M` (f32), the fusion is RRF with k = 10 and embedding weight 0.5, no floor, and the append variant, exactly as chosen on E2 in T1. Engram = the tree before M4.1 (`2080842`, identical to upstream `11521f4`); product = M4.1 as shipped, `match_mode` all, limit 10 (lexical lists of 20 for the fusion). The groups are the author's; the memory language is the author's judgement and many memories mix both languages. "Scoped" = the project of the target memory, like an agent working in that project; "unscoped" = across all 68 projects. Cells are recall@5 / MRR.

**Scoped to the target's project**

| System | es->en (150) | es->es (50) | en->en (50) | Overall (250) | Zero results |
| --- | --- | --- | --- | --- | --- |
| Engram BM25 | 2.0 % / 0.013 | 40.0 % / 0.370 | 32.0 % / 0.320 | 15.6 % / 0.146 | 79.2 % |
| Product, M4.1 tiers | 72.7 % / 0.596 | 92.0 % / 0.767 | 92.0 % / 0.890 | 80.4 % / 0.689 | 14.8 % |
| Embeddings only | 88.0 % / 0.685 | 86.0 % / 0.714 | 100.0 % / 0.850 | 90.0 % / 0.724 | 0.0 % |
| **RRF(product, embeddings)** | 92.7 % / 0.771 | 100.0 % / 0.848 | 100.0 % / 0.967 | **95.6 % / 0.826** | 0.0 % |
| Append behind the product | 92.0 % / 0.733 | 100.0 % / 0.837 | 100.0 % / 0.960 | 95.2 % / 0.799 | 0.0 % |

**Unscoped, across all projects**

| System | es->en (150) | es->es (50) | en->en (50) | Overall (250) | Zero results |
| --- | --- | --- | --- | --- | --- |
| Engram BM25 | 2.0 % / 0.013 | 40.0 % / 0.354 | 32.0 % / 0.300 | 15.6 % / 0.139 | 73.2 % |
| Product, M4.1 tiers | 55.3 % / 0.444 | 84.0 % / 0.705 | 86.0 % / 0.820 | 67.2 % / 0.571 | 13.6 % |
| Embeddings only | 51.3 % / 0.372 | 62.0 % / 0.480 | 56.0 % / 0.482 | 54.4 % / 0.415 | 0.0 % |
| **RRF(product, embeddings)** | 67.3 % / 0.532 | 88.0 % / 0.789 | 88.0 % / 0.826 | **75.6 % / 0.642** | 0.0 % |
| Append behind the product | 64.7 % / 0.504 | 90.0 % / 0.752 | 90.0 % / 0.844 | 74.8 % / 0.621 | 0.0 % |

**Paired against the product** (recall@5 difference in points; 95 % bootstrap CI over queries, 10,000 resamples; "lost" = queries whose top-5 hit the product had and the system does not):

| Scope | System | Overall | es->en | Lost top-5 | Gained top-5 |
| --- | --- | --- | --- | --- | --- |
| Scoped | Embeddings only | +9.6 (+3.6 to +15.6) | +15.3 (+6.7 to +24.0) | 19 | 43 |
| Scoped | **RRF(product, embeddings)** | **+15.2 (+10.8 to +20.0)** | **+20.0 (+13.3 to +27.3)** | 1 | 39 |
| Scoped | Append behind the product | +14.8 (+10.4 to +19.6) | +19.3 (+13.3 to +26.0) | **0** | 37 |
| Unscoped | Embeddings only | -12.8 (-20.4 to -5.2) | -4.0 (-14.0 to +6.0) | 66 | 34 |
| Unscoped | **RRF(product, embeddings)** | **+8.4 (+4.0 to +12.8)** | **+12.0 (+6.7 to +18.0)** | 6 | 27 |
| Unscoped | Append behind the product | +7.6 (+4.4 to +11.2) | +9.3 (+4.7 to +14.0) | **0** | 19 |

**Verdict against S5's +10-point bar.**

- **Scoped (how an agent searches inside a project): met.** RRF +15.2 points overall (CI +10.8 to +20.0, the whole interval above 10) and +20.0 on es->en; append +14.8 (CI +10.4 to +19.6) with no query losing its top-5. Embeddings alone beat the product here (+9.6), the opposite of the synthetic sets: the real product is weaker (14.8 % of the queries still return nothing; the vocabulary table does not know the user's real Spanish).
- **Unscoped: not met.** RRF +8.4 (CI +4.0 to +12.8; es->en +12.0), append +7.6. Embeddings alone are 12.8 points below the product, and RRF loses 6 top-5 hits (append none): across 3,412 memories of 68 projects the static model separates topics less well than inside one project.
- Fusion beats embeddings alone in both scopes, and the product's tiers still matter (unscoped, embeddings alone lose 66 top-5 hits the product has). Most of the gain over Engram (15.6 % to 95.6 % scoped) is already M4.1 (80.4 %).
- Latency, size and `mem_save` gates were not re-measured here; they come from T1 (stage +0.5-1.2 ms p95 at 10,000 memories, gate at the edge, +45 KB of code, a 128-512 MB model download). A scoped scan over one project of a 3,412-memory store is smaller than the T1 case.

**Updated recommendation.** The reason T1 said "do not build" (the bar missed on synthetic data) does not hold for project-scoped search on real memories. For T2: **build it as an opt-in feature** (off by default, model downloaded on demand, own binary format in the reserved columns, background worker, as sketched above), fused by **RRF**, or by **append** if the product's results must never move (0 lost, 0.4 points less); search stays scoped to the current project by default, where the bar is met; do not promise it for cross-project search (+8.4, below the bar). Before shipping, re-run the M11 gate (20 rounds, bootstrap CI) on the fused path, since its margin was thin. The decision stays with the user.

**Limits.** One user's memories and one author's 250 queries (CIs about +-5 points); the queries paraphrase each memory's title and opening text, which also helps the lexical search; group labels are approximate because the corpus mixes languages; the candidate set includes session summaries and ODD mirrors (the sampled targets exclude them); one run, nothing stochastic; model and constants come from the synthetic E2 corpus and were not changed; no real agent loop; no latency re-measurement on this corpus.

Reproduce (private inputs by environment variable; temporary `HOME`, `USERPROFILE`, `QBIT_JAY_DATA_DIR`, `PI_CODING_AGENT_DIR`, `QBIT_JAY_NO_IMPORT=1`):

```sh
# lexical top-20 per query, scoped and unscoped: in the product tree (QBIT_JAY_SEARCH_EXPAND=auto) and in the tree before M4.1 (same file, only its first half compiles there)
QBIT_JAY_M4_REAL_DB=<copy> QBIT_JAY_M4_REAL_QUERIES=<json> QBIT_JAY_M4_REAL_WORK=<dir> QBIT_JAY_M4_REAL_OUT=<dump> go test -count=1 -tags eval -run TestM4RealDump ./internal/qbit/eval/
# the measurement (same three variables plus the model and the dumps)
QBIT_JAY_M4_MODEL=<model dir> QBIT_JAY_M4_REAL_LEX=engram=<dump>,product=<dump> go test -count=1 -tags eval -run TestM4RealQuality -v ./internal/qbit/eval/
```

## Gates on the product path (T6, S10)

Measured on `feat/m4-semantic` at `ccfba68` with the real model installed by `qbit-jay semantic install`; full tables, protocol and reproduction in `docs/qbit/BASELINE.md`, "M4 semantic gates". Measurement only; aggregates only for the real memories.

| Gate | Result | Verdict |
| --- | --- | --- |
| Synthetic recall on the product path (E2, held-out, held-out 2; scoped) | off reproduces T1 exactly (85.8 / 86.8 / 70.8 %); auto 87.3 / 87.6 / 74.4 % = **+1.6 / +0.8 / +3.6 points**, 0 lost top-5, T1 append +1.8 / +0.8 / +3.6 (one query of 450 apart on E2) | Met |
| Real memories, new independent set (250 queries, not the T4 set), scoped | off 78.0 %, auto 87.2 %: **+9.2 points (95 % CI +6.0 to +12.8)**, 0 lost, 23 gained; unscoped +6.8 (+4.0 to +10.0) | Not reproduced: T4 had +14.8 (+10.4 to +19.6); the +10 bar lies inside the interval |
| `mem_search` p95 at 10,000, 20 interleaved rounds, auto against Engram | Engram 41.80, off 18.16, auto 21.63 ms: **-48.3 %** (CI -49.7 to -47.4 %) | Not met (needs the whole CI below -50 %) |
| `mem_save` p95 with the worker running, auto against off | 92.47 against 113.93 ms: **+23.2 %** (CI +20.6 to +28.4 %); p50 +17.9 %; against Engram p95 +7.2 %, p50 -1.1 % | Not met (not unchanged) |

- **Backfill** at 10,000 memories (395 characters on average): 140.9 s in the background; process 138 MB peak (the gate runs: 154 / 171 MB end / peak with `auto`, 33 / 34 MB with the mode off). On the 3,414 real memories (2,586 characters on average): 432 s.
- **Where the cost is** (8 extra rounds): the mode off on the database that carries the vectors is already +19.7 % on `mem_search` p95, +30.7 % on `mem_context` and +13.3 % on `mem_save`; turning the mode on adds only +4.1 % to search (+0.3 ms) and +10.8 % to saves (the worker). The vectors in `observations.embedding`, with the FTS trigger churn of the embedding `UPDATE`, slow every read: the cause (row width or FTS state) is not isolated. T5's open question (a lighter write path) is answered yes by the numbers; a side table or no trigger fire are the candidates to test.
- **First CLI `search` with `auto`**: the model loads only when the lexical search leaves free slots; then the call takes about 1.1 s against about 45 ms off (1.2 s for `--all`). `semantic.Open` is 979 ms of it, all in the JSON decode of the 18 MB `tokenizer.json`; encoding the query is 0.1 ms and reading the project's vectors adds 80-200 ms. Hooks do not call the CLI `search`, so they are unaffected; suggestion: a compact tokenizer format (no change made).
- Per S10 the feature stays opt-in; the numbers are published as they came out. The real-memory gain is smaller on a second independent set than in T4, so the +10 bar for project-scoped search is not established by the two sets together: T4 +14.8, T6 +9.2.

### After the side table (L9, T6 re-run)

The user chose to optimize and measure again. Vectors now live in a side table `semantic_vectors` (the reserved columns are never written, which changes the build sketch above: "storage in the reserved columns" is superseded) and the tokenizer has a compact binary form prepared at install. Full tables in `docs/qbit/BASELINE.md`, "M4 semantic gates, side table".

| Gate | T6 (vectors in the row) | Side table | Verdict |
| --- | --- | --- | --- |
| `mem_search` p95 at 10,000, 20 rounds, auto against Engram, whole CI below -50 % | -48.3 % (CI -49.7 to -47.4) | **-58.5 %** (CI -60.7 to -55.8) | Met |
| `mem_save` p95 with the worker, auto against off, CI contains 0 | +23.2 % (CI +20.6 to +28.4) | **+1.9 %** (CI -0.6 to +6.6) | Met |
| Mode off on the database with the vectors, 8 rounds: search / context / save p95 | +19.7 / +30.7 / +13.3 % | -3.4 / -6.9 / -0.5 % (all CIs contain 0) | Met |
| First CLI `search` with free slots | about 1.1 s | about 0.14 s (`semantic.Open` 979 to 16 ms) | Fixed |
| Real-memory recall, scoped (second set), unscoped | +9.2 (CI +6.0 to +12.8), +6.8 | unchanged, to the digit | T4's +14.8 still not reproduced |

The save gate needed two more changes the measurement itself pointed to: the worker's passes after a save scanned the tables (a write transaction and 10,000 probes each), which showed as +20 % and then +11 % in two intermediate 20-round runs; a save now names the memory to embed. Token ids and vectors did not change with the compact tokenizer (3,010 texts identical on the real vocabulary, same digest for the reference texts, cosine against Python 0.99999991). The recommendation stands as in L6: opt-in, off by default; it now costs what the gates asked, and its real-memory gain is roughly +9 to +15 points scoped, +7 to +8 unscoped.

### After the review (L11): the relevance floor

Appended hits now need a cosine of at least 0.45 with the query, chosen on E2 only. It costs nothing on the synthetic sets and about half of the real-memory gain (scoped +9.2 to +4.0 points, unscoped +6.8 to +4.4, zero results 7.2 % to 4.0 %); the numbers above that quote +9.2 and +6.8 are the version without the floor. Detail in `docs/qbit/BASELINE.md`, "M4 fixes after review".
