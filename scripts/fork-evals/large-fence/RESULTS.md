# Large-fence eval results

Synthetic vault: 9,000 qualified documents, 1,000 unqualified documents that
repeat the query term most often, and 500 qualified documents whose file later
received a stronger replacement version outside the fence. The fence names the
9,000 qualified versions, so a hit on a replacement or an unqualified document
is a leak. The true top 20 are spread across every 4,096-version shard (three
shards at this size). The run used `EVAL_FENCE_DOCS=9000`: a 27,000-document
build indexes too slowly on one machine to finish in a session, and the shard
count, not the document count, is what the workaround depends on.

Every seeded, unqualified and replacement version is searched through a fence
naming only that version, until it is returned, before any measurement starts,
so the results do not depend on upload order. Before is the binary built at the
PR's old base (`7087382c`, 4,096 cap); after is this branch. Both runs build
their own vault, so shard membership differs between runs. Latency is one
machine and varies per run; the build takes tens of minutes (after: seeded
versions indexed in 19 min, replacements in 22 min).

## Result

Before, one request fails with HTTP 422. After, one request returns the true
top 20, in true rank order, with no leaked hit.

The sharded workaround depends on how its client merges. Each lexical-only
shard has one lane, so the fused score is only `1/(60+rank)` inside that shard:
every shard's best hit ties, and merging by it cannot order shards. That is a
reciprocal-rank tie, not a BM25 tie (13 adjacent ties in the top 20 for both
binaries). Merging by the raw `lexical_score` (BM25) restores the true top 20 on
both binaries, so the workaround is available to a client that knows to do it;
it costs one request per shard and a merge step. The cap change does not alter
either merge's quality (fused: recall 13 before, 15 after, a different vault
build each time; BM25: 20 and 20).

### single request with the whole fence

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| fence_versions | 9000 | 9000 | 0 |
| http_status | 422 | 200 | -222 |
| latency_p50_ms | 0 | 3344.145 | +3344 |
| latency_p95_ms | 0 | 8964.768 | +8965 |
| leaked_hits | 0 | 0 | 0 |
| rank_exact_at_20 | 0 | 20 | +20 |
| recall_at_20 | 0 | 20 | +20 |
| succeeded | 0 | 1 | +1 |

### client-side sharding merged by lexical_score (BM25)

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| latency_p50_ms | 1786.25 | 2173.986 | +387.7 |
| latency_p95_ms | 2056.679 | 3401.24 | +1345 |
| leaked_hits | 0 | 0 | 0 |
| rank_exact_at_20 | 20 | 20 | 0 |
| recall_at_20 | 20 | 20 | +0 |
| requests | 3 | 3 | 0 |
| tied_adjacent_in_top_20 | 0 | 0 | 0 |

### client-side sharding merged by fused score (1/(60+rank))

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| latency_p50_ms | 1798.611 | 6154.249 | +4356 |
| latency_p95_ms | 2602.046 | 6621.894 | +4020 |
| leaked_hits | 0 | 0 | 0 |
| rank_exact_at_20 | 1 | 2 | +1 |
| recall_at_20 | 13 | 15 | +2 |
| requests | 3 | 3 | 0 |
| tied_adjacent_in_top_20 | 13 | 13 | 0 |

Latency of the sharded sets differs between runs by more than the cap change
can explain (the after run's vault was larger on disk and ran beside other
load); read latency as indicative only.

## Populated 65,536-version store benchmark

`BenchmarkLargeFenceLanes` in `internal/store` seeds 65,600 documents (a
65,536-version fence plus 64 outside documents that have the strongest text and
vector) with extracted text and an original-file embedding each, publishes the
vector index through the production update path, and runs one search per lane
with the full fence: the production lexical query, the semantic path (authority,
ANN rows for the fence, candidate resolution) and both together for hybrid
(fusion is in `internal/retrieval` and does not see the fence size). Each
iteration asserts that the top 20 are exactly the in-fence winners and that no
outside document leaks. One search, ms per operation, 3 iterations on SQLite and
1 on PostgreSQL 17 with pgvector (an isolated container, removed afterward):

| Lane | SQLite | PostgreSQL |
| --- | --- | --- |
| lexical | 712 | 1,327 |
| semantic | 11,442 | 5,871 |
| hybrid (both lanes) | 4,112 | 4,896 |

The semantic SQLite figure is dominated by scoring 65,536 stored vectors
through the Kit vector store; the earlier flat-index implementation measured
2,862 ms on the same data before merging upstream's vector-store change, so that
lane's cost is a property of upstream's index, not of the fence cap.

## Limits

- The HTTP eval covers the lexical lane only; semantic and hybrid need
  embeddings for the whole vault, which the benchmark covers instead.
- The CLI cannot pass 65,536 `--source-version` flags (OS argument limits); the
  HTTP route is the path for long lists.
- The eval ran at 9,000 documents, not 27,000 (see above).
