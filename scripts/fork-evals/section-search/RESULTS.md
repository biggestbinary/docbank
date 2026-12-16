# Section search eval results

Ten synthetic Markdown documents (made-up pseudo-words only), each a title and six `##` sections. Every section has a heading word and a body word found nowhere else, and every section repeats the same filler words, so a document match says little about which of its sections answers. There are 60 authored section queries (30 by a body word, 30 by a heading word) and 12 absent-topic queries, run through `POST /api/v1/search` in lexical and hybrid mode at document and section granularity, with local text indexing on and a stand-in hash-vector embedding server. Before is `59513c08` (the PR base, which has no `granularity` and no search locator); after is this branch. Regenerate with the commands in the eval's package comment. Hybrid measurements start once every document is fully covered by the embedding index. Latency is wall-clock per request on a developer machine and varies between runs; PostgreSQL parity is covered by the backend contract tests, not this eval.

A section hit is relevant when it names the right document and its locator carries the section's `anchor_id` (as the text outline reports it). Before, a hit has no locator and `granularity: "section"` is rejected with HTTP 422, so section MRR is 0 there.

- **Document rankings are unchanged.** All 72 queries return the same ordered paths before and after, in lexical and hybrid mode (no ranking sample differs).
- **Locators.** At document granularity every hit in this corpus now names its best section (all 660 hits in the two modes); lexical section hits all carry an anchor, heading path, content hash, and line and rune span, and every one matches the outline and reads back through `/api/v1/text-citations/section`.
- **Section ranking.** Lexical section MRR@10 and recall@5/@10 are 1 (all 60 queries find their own section first). Hybrid section MRR@10 is 0.775 with recall@5 and @10 of 1: the semantic lane embeds chunks that can span neighbouring short sections and names the section holding most of the chunk, so it sometimes ranks a neighbour above the exact section. 540 of 600 hybrid section hits carry a locator; the rest are semantic hits whose chunk the retained units cannot place in one section, and they carry none rather than a guess.
- **Absent topics.** Lexical returns no hit for all 12 absent queries at both granularities; hybrid always returns nearest neighbours, as before.

### locators/hybrid/document

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| hits | 600 | 600 | 0 |
| hits_with_locator | 0 | 600 | +600 |

### locators/hybrid/section

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| hits | - | 600 | n/a |
| hits_with_locator | - | 540 | n/a |

### locators/lexical/document

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| hits | 60 | 60 | 0 |
| hits_with_locator | 0 | 60 | +60 |

### locators/lexical/section

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| complete | 0 | 60 | +60 |
| hits | 0 | 120 | +120 |
| hits_with_locator | 0 | 60 | +60 |
| pct_complete | 0 | 100 | +100 |
| pct_resolving | 0 | 100 | +100 |
| resolving | 0 | 60 | +60 |

### quality/hybrid/document

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_queries | 12 | 12 | 0 |
| absent_with_no_hits | 0 | 0 | 0 |
| answerable_queries | 60 | 60 | 0 |
| document_mrr_at_10 | 1 | 1 | 0 |
| document_recall_at_10 | 1 | 1 | 0 |
| document_recall_at_5 | 1 | 1 | 0 |
| latency_ms_p50 | 22.056 | 23.683 | +1.627 |
| latency_ms_p95 | 31.709 | 46.991 | +15.28 |
| section_mrr_at_10 | 0 | 1 | +1 |
| section_recall_at_10 | 0 | 1 | +1 |
| section_recall_at_5 | 0 | 1 | +1 |
| supported | 1 | 1 | 0 |

### quality/hybrid/section

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_queries | 0 | 12 | +12 |
| absent_with_no_hits | 0 | 0 | 0 |
| answerable_queries | 0 | 60 | +60 |
| document_mrr_at_10 | 0 | 0.992 | +0.992 |
| document_recall_at_10 | 0 | 1 | +1 |
| document_recall_at_5 | 0 | 1 | +1 |
| http_status | 422 | 0 | -422 |
| latency_ms_p50 | 0 | 23.243 | +23.24 |
| latency_ms_p95 | 0 | 34.811 | +34.81 |
| section_mrr_at_10 | 0 | 0.775 | +0.775 |
| section_recall_at_10 | 0 | 1 | +1 |
| section_recall_at_5 | 0 | 1 | +1 |
| supported | 0 | 1 | +1 |

### quality/lexical/document

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_queries | 12 | 12 | 0 |
| absent_with_no_hits | 12 | 12 | 0 |
| answerable_queries | 60 | 60 | 0 |
| document_mrr_at_10 | 1 | 1 | 0 |
| document_recall_at_10 | 1 | 1 | 0 |
| document_recall_at_5 | 1 | 1 | 0 |
| latency_ms_p50 | 0.668 | 0.693 | +0.025 |
| latency_ms_p95 | 0.831 | 0.975 | +0.144 |
| section_mrr_at_10 | 0 | 1 | +1 |
| section_recall_at_10 | 0 | 1 | +1 |
| section_recall_at_5 | 0 | 1 | +1 |
| supported | 1 | 1 | 0 |

### quality/lexical/section

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_queries | 0 | 12 | +12 |
| absent_with_no_hits | 0 | 12 | +12 |
| answerable_queries | 0 | 60 | +60 |
| document_mrr_at_10 | 0 | 1 | +1 |
| document_recall_at_10 | 0 | 1 | +1 |
| document_recall_at_5 | 0 | 1 | +1 |
| http_status | 422 | 0 | -422 |
| latency_ms_p50 | 0 | 0.765 | +0.765 |
| latency_ms_p95 | 0 | 1.044 | +1.044 |
| section_mrr_at_10 | 0 | 1 | +1 |
| section_recall_at_10 | 0 | 1 | +1 |
| section_recall_at_5 | 0 | 1 | +1 |
| supported | 0 | 1 | +1 |

### setup

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| documents | 10 | 10 | 0 |
| queries | 72 | 72 | 0 |
| sections | 60 | 60 | 0 |

Before = before, After = after.

### locators/hybrid/document

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| hits | 600 | 600 | 0 |
| hits_with_locator | 0 | 600 | +600 |

### locators/hybrid/section

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| hits | - | 600 | n/a |
| hits_with_locator | - | 540 | n/a |

### locators/lexical/document

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| hits | 60 | 60 | 0 |
| hits_with_locator | 0 | 60 | +60 |

### locators/lexical/section

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| complete | 0 | 60 | +60 |
| hits | 0 | 120 | +120 |
| hits_with_locator | 0 | 60 | +60 |
| pct_complete | 0 | 100 | +100 |
| pct_resolving | 0 | 100 | +100 |
| resolving | 0 | 60 | +60 |

### quality/hybrid/document

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_queries | 12 | 12 | 0 |
| absent_with_no_hits | 0 | 0 | 0 |
| answerable_queries | 60 | 60 | 0 |
| document_mrr_at_10 | 1 | 1 | 0 |
| document_recall_at_10 | 1 | 1 | 0 |
| document_recall_at_5 | 1 | 1 | 0 |
| latency_ms_p50 | 21.486 | 22.635 | +1.149 |
| latency_ms_p95 | 44.272 | 48.843 | +4.571 |
| section_mrr_at_10 | 0 | 1 | +1 |
| section_recall_at_10 | 0 | 1 | +1 |
| section_recall_at_5 | 0 | 1 | +1 |
| supported | 1 | 1 | 0 |

### quality/hybrid/section

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_queries | 0 | 12 | +12 |
| absent_with_no_hits | 0 | 0 | 0 |
| answerable_queries | 0 | 60 | +60 |
| document_mrr_at_10 | 0 | 0.992 | +0.992 |
| document_recall_at_10 | 0 | 1 | +1 |
| document_recall_at_5 | 0 | 1 | +1 |
| http_status | 422 | 0 | -422 |
| latency_ms_p50 | 0 | 24.448 | +24.45 |
| latency_ms_p95 | 0 | 59.454 | +59.45 |
| section_mrr_at_10 | 0 | 0.775 | +0.775 |
| section_recall_at_10 | 0 | 1 | +1 |
| section_recall_at_5 | 0 | 1 | +1 |
| supported | 0 | 1 | +1 |

### quality/lexical/document

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_queries | 12 | 12 | 0 |
| absent_with_no_hits | 12 | 12 | 0 |
| answerable_queries | 60 | 60 | 0 |
| document_mrr_at_10 | 1 | 1 | 0 |
| document_recall_at_10 | 1 | 1 | 0 |
| document_recall_at_5 | 1 | 1 | 0 |
| latency_ms_p50 | 0.677 | 0.692 | +0.015 |
| latency_ms_p95 | 0.805 | 0.832 | +0.027 |
| section_mrr_at_10 | 0 | 1 | +1 |
| section_recall_at_10 | 0 | 1 | +1 |
| section_recall_at_5 | 0 | 1 | +1 |
| supported | 1 | 1 | 0 |

### quality/lexical/section

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_queries | 0 | 12 | +12 |
| absent_with_no_hits | 0 | 12 | +12 |
| answerable_queries | 0 | 60 | +60 |
| document_mrr_at_10 | 0 | 1 | +1 |
| document_recall_at_10 | 0 | 1 | +1 |
| document_recall_at_5 | 0 | 1 | +1 |
| http_status | 422 | 0 | -422 |
| latency_ms_p50 | 0 | 0.748 | +0.748 |
| latency_ms_p95 | 0 | 0.974 | +0.974 |
| section_mrr_at_10 | 0 | 1 | +1 |
| section_recall_at_10 | 0 | 1 | +1 |
| section_recall_at_5 | 0 | 1 | +1 |
| supported | 0 | 1 | +1 |

### setup

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| documents | 10 | 10 | 0 |
| queries | 72 | 72 | 0 |
| sections | 60 | 60 | 0 |
