# PDF OCR eval results

Synthetic six-document set with stand-in renderer and OCR service. Before is `bc27594e` (before the per-page fallback PR #5); after is `ee45b43b`. `sim_ms_per_page` is fake time inside a synctest bubble: it counts stand-in OCR latency and retry delays and does not depend on the host. Regenerate with the commands in the eval's package comment.

## Base: native text layer only

Before = before, After = after.

### mixed

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| aborted | 0 | 0 | 0 |
| ocr_requests | 0 | 1 | +1 |
| omitted_pages | 1 | 0 | -1 |
| pages | 3 | 3 | 0 |
| pages_with_text | 2 | 3 | +1 |
| placeholder_pages | 0 | 0 | 0 |
| sim_ms_per_page | 0 | 1.667 | +1.667 |
| text_recall | 0.667 | 1 | +0.333 |

### mixed-permanent-failure

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| aborted | 0 | 0 | 0 |
| ocr_requests | 0 | 3 | +3 |
| omitted_pages | 2 | 0 | -2 |
| pages | 3 | 3 | 0 |
| pages_with_text | 1 | 2 | +1 |
| placeholder_pages | 0 | 1 | +1 |
| sim_ms_per_page | 0 | 5.333 | +5.333 |
| text_recall | 0.333 | 0.733 | +0.4 |

### mixed-transient-once

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| aborted | 0 | 0 | 0 |
| ocr_requests | 0 | 3 | +3 |
| omitted_pages | 2 | 0 | -2 |
| pages | 3 | 3 | 0 |
| pages_with_text | 1 | 3 | +2 |
| placeholder_pages | 0 | 0 | 0 |
| sim_ms_per_page | 0 | 5.333 | +5.333 |
| text_recall | 0.333 | 1 | +0.667 |

### scan-only

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| aborted | 0 | 0 | 0 |
| ocr_requests | 0 | 4 | +4 |
| omitted_pages | 4 | 0 | -4 |
| pages | 4 | 4 | 0 |
| pages_with_text | 0 | 4 | +4 |
| placeholder_pages | 0 | 0 | 0 |
| sim_ms_per_page | 0 | 5 | +5 |
| text_recall | 0 | 1 | +1 |

### scan-only-one-bad-page

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| aborted | 0 | 0 | 0 |
| ocr_requests | 0 | 5 | +5 |
| omitted_pages | 4 | 0 | -4 |
| pages | 4 | 4 | 0 |
| pages_with_text | 0 | 3 | +3 |
| placeholder_pages | 0 | 1 | +1 |
| sim_ms_per_page | 0 | 6.5 | +6.5 |
| text_recall | 0 | 0.8 | +0.8 |

### summary

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| aborted | 0 | 0 | 0 |
| documents | 6 | 6 | 0 |
| mean_sim_ms_per_page | 0 | 3.972 | +3.972 |
| mean_text_recall | 0.389 | 0.922 | +0.533 |
| ocr_requests | 0 | 16 | +16 |
| omitted_pages | 13 | 0 | -13 |
| pages_with_text | 7 | 18 | +11 |
| placeholder_pages | 0 | 2 | +2 |

### text-only

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| aborted | 0 | 0 | 0 |
| ocr_requests | 0 | 0 | 0 |
| omitted_pages | 0 | 0 | 0 |
| pages | 3 | 3 | 0 |
| pages_with_text | 3 | 3 | 0 |
| placeholder_pages | 0 | 0 | 0 |
| sim_ms_per_page | 0 | 0 | 0 |
| text_recall | 1 | 1 | 0 |

### Changed samples

| Sample | Attribute | Before | After |
| --- | --- | --- | --- |
| mixed | warnings | - | machine_ocr |
| mixed-permanent-failure | warnings | - | machine_ocr,partial_ocr_failure,degraded_provenance |
| mixed-transient-once | warnings | - | machine_ocr |
| mode | mode | base: native text layer only | per-page embedded-text-else-OCR |
| scan-only | warnings | - | machine_ocr |
| scan-only-one-bad-page | warnings | - | machine_ocr,partial_ocr_failure,degraded_provenance |

## Base: whole-document OCR

The second base path sends every page to OCR and fails the document when any page fails.

Before = before-whole, After = after.

### mixed

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| aborted | 0 | 0 | 0 |
| ocr_requests | 3 | 1 | -2 |
| omitted_pages | 0 | 0 | 0 |
| pages | 3 | 3 | 0 |
| pages_with_text | 3 | 3 | 0 |
| placeholder_pages | 0 | 0 | 0 |
| sim_ms_per_page | 5 | 1.667 | -3.333 |
| text_recall | 1 | 1 | 0 |

### mixed-permanent-failure

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| aborted | 1 | 0 | -1 |
| ocr_requests | 4 | 3 | -1 |
| omitted_pages | 0 | 0 | 0 |
| pages | 3 | 3 | 0 |
| pages_with_text | 0 | 2 | +2 |
| placeholder_pages | 0 | 1 | +1 |
| sim_ms_per_page | 6.667 | 5.333 | -1.334 |
| text_recall | 0 | 0.733 | +0.733 |

### mixed-transient-once

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| aborted | 0 | 0 | 0 |
| ocr_requests | 4 | 3 | -1 |
| omitted_pages | 0 | 0 | 0 |
| pages | 3 | 3 | 0 |
| pages_with_text | 3 | 3 | 0 |
| placeholder_pages | 0 | 0 | 0 |
| sim_ms_per_page | 6.667 | 5.333 | -1.334 |
| text_recall | 1 | 1 | 0 |

### scan-only

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| aborted | 0 | 0 | 0 |
| ocr_requests | 4 | 4 | 0 |
| omitted_pages | 0 | 0 | 0 |
| pages | 4 | 4 | 0 |
| pages_with_text | 4 | 4 | 0 |
| placeholder_pages | 0 | 0 | 0 |
| sim_ms_per_page | 5 | 5 | 0 |
| text_recall | 1 | 1 | 0 |

### scan-only-one-bad-page

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| aborted | 1 | 0 | -1 |
| ocr_requests | 3 | 5 | +2 |
| omitted_pages | 0 | 0 | 0 |
| pages | 4 | 4 | 0 |
| pages_with_text | 0 | 3 | +3 |
| placeholder_pages | 0 | 1 | +1 |
| sim_ms_per_page | 3.75 | 6.5 | +2.75 |
| text_recall | 0 | 0.8 | +0.8 |

### summary

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| aborted | 2 | 0 | -2 |
| documents | 6 | 6 | 0 |
| mean_sim_ms_per_page | 5.347 | 3.972 | -1.375 |
| mean_text_recall | 0.667 | 0.922 | +0.255 |
| ocr_requests | 21 | 16 | -5 |
| omitted_pages | 0 | 0 | 0 |
| pages_with_text | 13 | 18 | +5 |
| placeholder_pages | 0 | 2 | +2 |

### text-only

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| aborted | 0 | 0 | 0 |
| ocr_requests | 3 | 0 | -3 |
| omitted_pages | 0 | 0 | 0 |
| pages | 3 | 3 | 0 |
| pages_with_text | 3 | 3 | 0 |
| placeholder_pages | 0 | 0 | 0 |
| sim_ms_per_page | 5 | 0 | -5 |
| text_recall | 1 | 1 | 0 |

### Changed samples

| Sample | Attribute | Before | After |
| --- | --- | --- | --- |
| mixed-permanent-failure | error | rendition provider failed temporarily | "" |
| mixed-permanent-failure | warnings | "" | machine_ocr,partial_ocr_failure,degraded_provenance |
| mode | mode | base: whole-document OCR (one failed page fails the document) | per-page embedded-text-else-OCR |
| scan-only-one-bad-page | error | rendition provider failed temporarily | "" |
| scan-only-one-bad-page | warnings | "" | machine_ocr,partial_ocr_failure,degraded_provenance |
| text-only | warnings | machine_ocr | - |
