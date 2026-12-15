# Local-text upgrade eval results

Synthetic vaults of 6 documents, plus 2 imports after the upgrade, with stand-in hash-vector embedding servers. Each upgrade vault is created with the daemon at `780f4e63` (before the routing reader, PR #14), approved, stopped and opened by the daemon under test. Before is the daemon at `ee89eaea` (PR #14 and the eval consolidation, no fix); after is this branch. The `fresh` vault is created by the daemon under test. Regenerate with the commands in the eval's package comment.

Lexical indexing needs no consent, because the local-text reader runs on this host. Consent gates the embeddings, so `semantic_available` and `consent_active_after` show the loss. A vault that was approved once and never revoked is granted again as undecided, so `granted` did not break before the fix.

Before = before, After = after.

### fresh

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| indexed | 6 | 6 | 0 |
| jobs_interrupted | 1 | 1 | 0 |
| jobs_quarantined | 1 | 0 | -1 |
| jobs_replayed | 0 | 1 | +1 |
| name_hits | 6 | 6 | 0 |
| name_hits_with_warnings | 6 | 0 | -6 |
| semantic_available | 1 | 1 | 0 |

### upgrade/granted

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| consent_active_after | 1 | 1 | 0 |
| consent_active_before | 1 | 1 | 0 |
| consent_withdrawn_reason | 0 | 0 | 0 |
| imports | 2 | 2 | 0 |
| imports_indexed | 2 | 2 | 0 |
| indexed_after | 6 | 6 | 0 |
| indexed_before | 6 | 6 | 0 |
| name_hits | 8 | 8 | 0 |
| name_hits_with_warnings | 8 | 0 | -8 |
| semantic_available | 1 | 1 | 0 |
| status_on | 1 | 1 | 0 |

### upgrade/revoked-reapproved

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| consent_active_after | 0 | 1 | +1 |
| consent_active_before | 1 | 1 | 0 |
| consent_withdrawn_reason | 1 | 0 | -1 |
| imports | 2 | 2 | 0 |
| imports_indexed | 2 | 2 | 0 |
| indexed_after | 6 | 6 | 0 |
| indexed_before | 6 | 6 | 0 |
| name_hits | 8 | 8 | 0 |
| semantic_available | 0 | 1 | +1 |
| status_on | 0 | 1 | +1 |

### upgrade/saved-server

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| consent_active_after | 0 | 1 | +1 |
| consent_active_before | 1 | 1 | 0 |
| consent_withdrawn_reason | 0 | 0 | 0 |
| imports | 2 | 2 | 0 |
| imports_indexed | 2 | 2 | 0 |
| indexed_after | 6 | 6 | 0 |
| indexed_before | 6 | 6 | 0 |
| name_hits | 8 | 8 | 0 |
| semantic_available | 0 | 1 | +1 |
| status_on | 0 | 1 | +1 |
