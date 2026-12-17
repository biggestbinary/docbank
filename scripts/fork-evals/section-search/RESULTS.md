# Section search eval results

Two synthetic corpora, made-up pseudo-words only, run through `POST /api/v1/search` in lexical and hybrid mode at document and section granularity, with local text indexing on and a stand-in hash-vector embedding server. Hybrid measurements start once every document is fully covered by the embedding index. "Before" is `origin/main` before this branch (`59513c08`, no `granularity`, no locator). "After" is this branch at the simplified `VerifiedUnitCuts`. Regenerate with the commands in the eval's package comment.

**Ordinary corpus**: 10 documents of a title and six `##` sections, each also carrying the legacy plain-text build; 60 authored section queries and 12 absent-topic queries. A section hit is relevant when it names the right document and its locator's `anchor_id` is the section's (as the text outline reports it).

- Lexical and hybrid section MRR@10 and recall@5 are both 1 in lexical and hybrid mode; before, `granularity: "section"` is rejected (HTTP 422) and no hit has a locator.
- Every section hit has a locator (60 of 60 lexical, 120 of 120 hybrid); every lexical locator resolves through `/api/v1/text-citations/section`.
- Document rankings are unchanged: 144 of 144 query runs return the same ordered paths.
- Lexical returns no hit for all 12 absent queries; the legacy plain-text shadow of a sectioned rendition is hidden at section granularity.
- End-to-end latency (one developer machine, varies): lexical p50 1.476 ms, hybrid section p50 77.556 ms / p95 105.823 ms.

## Hard corpus: where raw Markdown and rendition disagree

Eight documents whose raw Markdown is hard to cut: a heading dropped as raw HTML, a quoted heading promoted by the sanitizer, a dropped heading followed by a promoted one with the same title, duplicate heading titles, headings with emphasis, entities, autolinks and nested URL parentheses, a cross-section reference link, a same-section reference link, and a 300-section document. Every section repeats one marker word, so the text a locator reads back says whether the placement is right. For every hit on these documents at section granularity (lexical and hybrid) the eval reads the hit's locator back through `/api/v1/text-citations/section`:

- **wrong placement**: the locator names a section whose text lacks the marker the hit matched;
- **lost locator**: the hit has no locator.

The simplified design may lose a locator where placement cannot be proven (a missing locator is acceptable) but must never place one wrongly (wrong placements must be zero, and the eval fails if they are not).

| Hard document | Previous design (42112d50): hits / lost / wrong | Simplified design: hits / lost / wrong |
| --- | --- | --- |
| html-heading | 9 / 1 / 0 | 9 / 1 / 0 |
| promoted | 9 / 1 / 0 | 9 / 1 / 0 |
| dropped-then-promoted | 5 / 1 / 0 | 4 / 0 / 0 |
| duplicate-titles | 8 / 0 / 0 | 8 / 0 / 0 |
| formatted-headings | 8 / 0 / 0 | 8 / 0 / 0 |
| cross-section-reference | 6 / 0 / 0 | 7 / 1 / 0 |
| same-section-reference | 4 / 0 / 0 | 4 / 0 / 0 |
| large | 299 / 0 / 0 | 298 / 0 / 0 |
| **all** | 348 / 3 / 0 | 347 / 3 / 0 |

Neither design places anything wrongly on this corpus (wrong placements: 0 of 348 and 0 of 347 hits). Lost locators are 3 of 348 and 3 of 347, all hybrid: the previous design lost one on each of the HTML-heading, promoted-heading and dropped-then-promoted documents; the simplified one loses the same two on the HTML-heading and promoted-heading documents, places the dropped-then-promoted document, and loses one on the cross-section-reference document, which the previous design placed. That last loss is the intended cost: a reference link defined in another section renders differently in a piece sanitized alone, so the unit places nothing. Hard-corpus section MRR@10 is 1.0 lexical and 0.812 hybrid for both designs (the hybrid shortfall is the lost locators above).

## Cost of `VerifiedUnitCuts`

`BenchmarkVerifiedUnitCuts -benchmem`, one unit of N sections, per verification (once per unit per query):

| Sections | Previous (42112d50) | Simplified |
| --- | --- | --- |
| 3 | 0.5-2.0 ms, 362 KB, 2,336 allocs | 0.7 ms, 416 KB, 2,903 allocs |
| 100 | 7-32 ms, 10.6 MB, 64,092 allocs | 18-29 ms, 13.1 MB, 93,064 allocs |
| 400 | 26-110 ms, 41.9 MB, 255,213 allocs | 80-87 ms, 52.1 MB, 372,105 allocs |
| 1,500 | 216-330 ms, 158.6 MB, 955,942 allocs | 277-299 ms, 195.3 MB, 1,395,227 allocs |

Runtime is noisy on this machine (ranges are two runs each); the simplified design allocates about 20-45% more and costs about one sanitize call per stored piece, linear in the unit and bounded by the 4,000,000-byte source bound and the 4096-heading cap. Net change in non-test code against `42112d50`: **-119 lines** (document/rendition_markdown.go -89, document/rendition_locators.go -30); `VerifiedUnitCuts` goes from 53 to 38 lines.

## Before and after, ordinary corpus

### hard/cross-section-reference/hybrid

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| hits | 0 | 4 | +4 |
| lost_locators | 0 | 1 | +1 |
| placed | 0 | 3 | +3 |
| queries | 0 | 1 | +1 |
| section_mrr_at_10 | 0 | 0.5 | +0.5 |
| supported | 0 | 1 | +1 |

### locators/hybrid/document

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| hits | 342 | 342 | 0 |
| hits_with_locator | 0 | 342 | +342 |

### locators/hybrid/section

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| hits | - | 120 | n/a |
| hits_with_locator | - | 120 | n/a |

### locators/lexical/document

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| hits | 60 | 60 | 0 |
| hits_with_locator | 0 | 60 | +60 |

### locators/lexical/section

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| complete | 0 | 60 | +60 |
| hits | 0 | 60 | +60 |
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
| latency_ms_p50 | 61.368 | 112.056 | +50.69 |
| latency_ms_p95 | 127.226 | 167.9 | +40.67 |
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
| document_mrr_at_10 | 0 | 1 | +1 |
| document_recall_at_10 | 0 | 1 | +1 |
| document_recall_at_5 | 0 | 1 | +1 |
| http_status | 422 | 0 | -422 |
| latency_ms_p50 | 0 | 77.556 | +77.56 |
| latency_ms_p95 | 0 | 105.823 | +105.8 |
| section_mrr_at_10 | 0 | 1 | +1 |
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
| latency_ms_p50 | 1.398 | 1.513 | +0.115 |
| latency_ms_p95 | 2.836 | 3.717 | +0.881 |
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
| latency_ms_p50 | 0 | 1.476 | +1.476 |
| latency_ms_p95 | 0 | 2.98 | +2.98 |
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
