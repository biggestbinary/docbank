# Provenance eval results

Synthetic receipt set: three origins, one document re-collected twice (three
versions), and identical bytes from two origins, eight versions in all. Before
is the binary built at `ee89eaea` (the PR base), driven through its two-call
path: upload, then `POST /nodes/{id}/provenance`. After is this branch, which
sends the fact in the upload. Latency is one machine, 40 timed uploads per
case after 5 warm-ups, and varies from run to run. Regenerate with the commands
in the eval's package comment.

Before = before, After = after.

### failure injection

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| attempts | 8 | 8 | 0 |
| writes_without_provenance | 8 | 0 | -8 |

### recoverability

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| receipt_bound_to_version_pct | 0 | 100 | +100 |
| receipt_lookup_returns_exact_version_pct | 0 | 100 | +100 |
| receipt_on_node_pct | 100 | 100 | 0 |
| versions_published | 8 | 8 | 0 |

### upload latency ms

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| with_fact_p50 | 62.416 | 59.038 | -3.378 |
| with_fact_p95 | 109.419 | 139.779 | +30.36 |
| without_fact_p50 | 79.098 | 70.396 | -8.702 |
| without_fact_p95 | 208.24 | 124.916 | -83.32 |
