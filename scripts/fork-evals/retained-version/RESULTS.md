# Retained-version eval results

Synthetic set: 12 text documents, each processed as version 1, then replaced by
an unreviewed version 2. Every fenced operation reads version 1 once per
document. Before is the binary built at the PR base commit (`e0b2972e`), driven
through `EVAL_BIN`. After is this branch. Latency is one machine, 12 samples,
and varies from run to run. Regenerate with the commands in the eval's package
comment.

Before = before, After = after.

### failed fenced reads of version 1

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| as_of_validity | 12 | 0 | -12 |
| coverage | 12 | 0 | -12 |
| document_summary | 12 | 0 | -12 |
| fence_resolve | 12 | 0 | -12 |
| mcp_answer_question | 12 | 0 | -12 |
| mcp_get_document | 12 | 0 | -12 |
| mcp_search_documents | 12 | 0 | -12 |
| rendition_select | 12 | 0 | -12 |
| rendition_text | 12 | 0 | -12 |
| rendition_window | 12 | 0 | -12 |
| search | 12 | 0 | -12 |
| total | 132 | 0 | -132 |

### unfenced search

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| documents | 12 | 12 | 0 |
| documents_found_at_version_2 | 12 | 12 | 0 |
| results_naming_version_1 | 0 | 0 | 0 |

### fenced search latency ms

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| p50 | 0.547 | 0.794 | +0.247 |
| p95 | 1.188 | 1.855 | +0.667 |
