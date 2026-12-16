# Large-fence eval results

Synthetic vault: 27,000 qualified documents, 1,000 unqualified documents that
repeat the query term most often, and 500 qualified documents whose file later
received a stronger replacement version outside the fence. The fence names the
27,000 qualified versions, so a hit on a replacement or an unqualified document
is a leak. The true top 20 are spread across every 4,096-version shard.

Before is the binary built at the PR base commit, driven through `EVAL_BIN`.
After is this branch. Both runs build their own vault, so shard membership
differs between runs. Latency is one machine and varies per run; the vault build
and index run for tens of minutes. Regenerate with the commands in the eval's
package comment.

Before, one request fails with HTTP 422, so the sharded client-side workaround
is the only way to search the whole fence. After, one request returns the true
top 20 in true rank order. The sharded workaround loses recall because each
shard scores its own versions, so merged scores are not comparable. Neither way
leaks a hit outside the fence.

### client-side sharding in 4096-version requests

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| latency_p50_ms | 4288.596 | 3507.79 | -780.8 |
| latency_p95_ms | 5567.922 | 4729.856 | -838.1 |
| leaked_hits | 0 | 0 | 0 |
| rank_exact_at_20 | 1 | 1 | 0 |
| recall_at_20 | 16 | 17 | +1 |
| requests | 7 | 7 | 0 |

### single request with the whole fence

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| fence_versions | 27000 | 27000 | 0 |
| http_status | 422 | 200 | -222 |
| latency_p50_ms | 0 | 2414.682 | +2415 |
| latency_p95_ms | 0 | 3141.761 | +3142 |
| leaked_hits | 0 | 0 | 0 |
| rank_exact_at_20 | 0 | 20 | +20 |
| recall_at_20 | 0 | 20 | +20 |
| succeeded | 0 | 1 | +1 |
