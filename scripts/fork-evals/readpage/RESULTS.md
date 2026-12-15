# Read-page eval results

Synthetic page text and a fake converter. Before is `ee45b43b`; after is `28ad4999` (the shared PDF page reader, PR #8). Regenerate with the commands in `readpage_eval_test.go`.

Before = before, After = after.

### cases

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| count | 12 | 12 | 0 |
| units_total | 11 | 8 | -3 |

### Changed samples

| Sample | Attribute | Before | After |
| --- | --- | --- | --- |
| page_count_mismatch | completeness | complete | - |
| page_count_mismatch | detail | - | converted PDF page counts disagree |
| page_count_mismatch | family | word | - |
| page_count_mismatch | outcome | ok | error:policy_rejected |
| page_count_mismatch | text_sha256 | 03473cce2c3f179b | - |
| page_count_mismatch | usage | {Requests:1 Retries:0 InputBytes:8704 OutputBytes:28 Units:3} | - |
| page_count_mismatch | warnings | converted_format | - |
| page_read_deadline | outcome | error:policy_rejected | error:capacity |
| page_read_rss_limit | outcome | error:policy_rejected | error:capacity |
