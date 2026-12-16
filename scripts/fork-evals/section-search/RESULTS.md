# Section search eval results

Ten synthetic Markdown documents (made-up pseudo-words only), each a title and six `##` sections. Every section has a heading word and a body word found nowhere else, and repeats the same filler words, so a document match says little about which of its sections answers. There are 60 authored section queries (30 by a body word, 30 by a heading word) and 12 absent-topic queries, run through `POST /api/v1/search` in lexical and hybrid mode at document and section granularity, with local text indexing on and a stand-in hash-vector embedding server. Hybrid measurements start once every document is fully covered by the embedding index. Before is `827cb938` (`origin/main` when this branch last merged it; it has no `granularity` and no search locator). After is this branch. Regenerate with the commands in the eval's package comment.

A section hit is relevant when it names the right document and its locator carries the section's `anchor_id` (as the text outline reports it). Before, a hit has no locator and `granularity: "section"` is rejected with HTTP 422, so section MRR is 0 there.

- **Document rankings are unchanged.** All 144 query/mode runs (72 queries, lexical and hybrid) return the same ordered paths before and after.
- **No phantom hits.** At section granularity every result carries a locator: 60 of 60 lexical and 600 of 600 hybrid hits. Each vault holds the legacy plain-text build next to the real rendition, as the legacy migration leaves it; section search hides that shadow while a real rendition covers the version, and keeps it as the only result for a version that has none. An earlier run of this eval returned 120 lexical hits for 60 locators, the second 60 being those unanchored shadows.
- **Section ranking.** Lexical and hybrid section MRR@10 and recall@5 are 1. Sections here are longer than one embedding chunk, so a chunk lies inside one section and the semantic lane places it exactly through the stored rendition pieces. A chunk that crosses a heading names the section holding most of it, and a chunk whose pieces cannot be proven names none (covered by unit tests, not by this corpus).
- **Locators.** Every lexical section locator is complete (anchor, heading path, hash, line and rune span) and reads back through `/api/v1/text-citations/section`.
- **Absent topics.** Lexical returns no hit for all 12 absent queries at both granularities; hybrid always returns nearest neighbours, as before.
- **Latency.** End-to-end HTTP latency below is wall-clock on one developer machine and varies run to run. Hybrid section granularity is slower (p50 about 65 ms against 24 ms): it resolves every chunk instead of the best per document and reads each build's rendition units to place it.

## Store-level latency, SQLite and PostgreSQL

`internal/store/search_section_latency_test.go` (build tag `docbank_eval`) times `SearchExplainedLexicalCandidates` directly on both backends over the same shape of corpus (10 documents of 6 sections, each also holding the legacy plain-text build), 240 timed queries per row, PostgreSQL 17 in an isolated, disposable container. Before is the same query on `origin/main`.

| Backend | Granularity | Before p50 / p95 (ms) | After p50 / p95 (ms) |
| --- | --- | --- | --- |
| SQLite | document | 0.108 / 0.182 | 0.106 / 0.150 |
| SQLite | section | not available | 0.108 / 0.156 |
| PostgreSQL | document | 1.659 / 1.883 | 1.624 / 1.926 |
| PostgreSQL | section | not available | 1.666 / 2.011 |

Section granularity costs no measurable time at the store on either backend on this corpus; the end-to-end hybrid cost above comes from the semantic lane, not the store.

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
| hits_with_locator | - | 600 | n/a |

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
| latency_ms_p50 | 20.361 | 24.195 | +3.834 |
| latency_ms_p95 | 35.861 | 33.344 | -2.517 |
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
| latency_ms_p50 | 0 | 64.786 | +64.79 |
| latency_ms_p95 | 0 | 104.972 | +105 |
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
| latency_ms_p50 | 0.676 | 0.663 | -0.013 |
| latency_ms_p95 | 0.876 | 0.889 | +0.013 |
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
| latency_ms_p50 | 0 | 0.64 | +0.64 |
| latency_ms_p95 | 0 | 0.825 | +0.825 |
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
