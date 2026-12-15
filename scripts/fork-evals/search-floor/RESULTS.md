# Search floor eval results

Synthetic 24-document vault, 16 present-topic and 12 absent-topic queries, stand-in hash-vector embedder. Before is the binary built at `1c172fbb` (before per-lane scores, the floor and the actual mode, PR #3); after is `ee45b43b`. The stand-in vectors set the similarity scale, so the chosen floor shows the mechanism, not a value for a real model. Regenerate with the commands in the eval's package comment.

A floor the before binary refuses (HTTP 422) has `supported = 0`; its quality measures read 0 because it measured nothing.

Before = before, After = after.

### modes

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| actual_differs | 1 | 1 | 0 |
| actual_differs_with_reason | 0 | 1 | +1 |
| refused | 2 | 2 | 0 |
| requests | 6 | 6 | 0 |

### quality/hybrid/floor=0.05

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 0 | 0 | 0 |
| absent_hits | 0 | 48 | +48 |
| http_status | 422 | 0 | -422 |
| mrr | 0 | 1 | +1 |
| recall_at_10 | 0 | 0.979 | +0.979 |
| supported | 0 | 1 | +1 |

### quality/hybrid/floor=0.1

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 0 | 0.75 | +0.75 |
| absent_hits | 0 | 4 | +4 |
| http_status | 422 | 0 | -422 |
| mrr | 0 | 1 | +1 |
| recall_at_10 | 0 | 0.937 | +0.937 |
| supported | 0 | 1 | +1 |

### quality/hybrid/floor=0.15

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 0 | 1 | +1 |
| absent_hits | 0 | 0 | 0 |
| http_status | 422 | 0 | -422 |
| mrr | 0 | 1 | +1 |
| recall_at_10 | 0 | 0.937 | +0.937 |
| supported | 0 | 1 | +1 |

### quality/hybrid/floor=0.2

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 0 | 1 | +1 |
| absent_hits | 0 | 0 | 0 |
| http_status | 422 | 0 | -422 |
| mrr | 0 | 1 | +1 |
| recall_at_10 | 0 | 0.937 | +0.937 |
| supported | 0 | 1 | +1 |

### quality/hybrid/floor=0.3

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 0 | 1 | +1 |
| absent_hits | 0 | 0 | 0 |
| http_status | 422 | 0 | -422 |
| mrr | 0 | 1 | +1 |
| recall_at_10 | 0 | 0.937 | +0.937 |
| supported | 0 | 1 | +1 |

### quality/hybrid/floor=0.4

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 0 | 1 | +1 |
| absent_hits | 0 | 0 | 0 |
| http_status | 422 | 0 | -422 |
| mrr | 0 | 0.813 | +0.813 |
| recall_at_10 | 0 | 0.771 | +0.771 |
| supported | 0 | 1 | +1 |

### quality/hybrid/floor=0.5

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 0 | 1 | +1 |
| absent_hits | 0 | 0 | 0 |
| http_status | 422 | 0 | -422 |
| mrr | 0 | 0.625 | +0.625 |
| recall_at_10 | 0 | 0.542 | +0.542 |
| supported | 0 | 1 | +1 |

### quality/hybrid/floor=none

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 0 | 0 | 0 |
| absent_hits | 120 | 120 | 0 |
| mrr | 1 | 1 | 0 |
| recall_at_10 | 0.979 | 0.979 | 0 |
| supported | 1 | 1 | 0 |

### quality/lexical/floor=none

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 1 | 1 | 0 |
| absent_hits | 0 | 0 | 0 |
| mrr | 0.5 | 0.5 | 0 |
| recall_at_10 | 0.5 | 0.5 | 0 |
| supported | 1 | 1 | 0 |

### quality/semantic/floor=0.05

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 0 | 0 | 0 |
| absent_hits | 0 | 48 | +48 |
| http_status | 422 | 0 | -422 |
| mrr | 0 | 1 | +1 |
| recall_at_10 | 0 | 0.979 | +0.979 |
| supported | 0 | 1 | +1 |

### quality/semantic/floor=0.1

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 0 | 0.75 | +0.75 |
| absent_hits | 0 | 4 | +4 |
| http_status | 422 | 0 | -422 |
| mrr | 0 | 1 | +1 |
| recall_at_10 | 0 | 0.937 | +0.937 |
| supported | 0 | 1 | +1 |

### quality/semantic/floor=0.15

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 0 | 1 | +1 |
| absent_hits | 0 | 0 | 0 |
| http_status | 422 | 0 | -422 |
| mrr | 0 | 1 | +1 |
| recall_at_10 | 0 | 0.937 | +0.937 |
| supported | 0 | 1 | +1 |

### quality/semantic/floor=0.2

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 0 | 1 | +1 |
| absent_hits | 0 | 0 | 0 |
| http_status | 422 | 0 | -422 |
| mrr | 0 | 1 | +1 |
| recall_at_10 | 0 | 0.937 | +0.937 |
| supported | 0 | 1 | +1 |

### quality/semantic/floor=0.3

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 0 | 1 | +1 |
| absent_hits | 0 | 0 | 0 |
| http_status | 422 | 0 | -422 |
| mrr | 0 | 1 | +1 |
| recall_at_10 | 0 | 0.937 | +0.937 |
| supported | 0 | 1 | +1 |

### quality/semantic/floor=0.4

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 0 | 1 | +1 |
| absent_hits | 0 | 0 | 0 |
| http_status | 422 | 0 | -422 |
| mrr | 0 | 0.813 | +0.813 |
| recall_at_10 | 0 | 0.708 | +0.708 |
| supported | 0 | 1 | +1 |

### quality/semantic/floor=0.5

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 0 | 1 | +1 |
| absent_hits | 0 | 0 | 0 |
| http_status | 422 | 0 | -422 |
| mrr | 0 | 0.313 | +0.313 |
| recall_at_10 | 0 | 0.104 | +0.104 |
| supported | 0 | 1 | +1 |

### quality/semantic/floor=none

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 0 | 0 | 0 |
| absent_hits | 120 | 120 | 0 |
| mrr | 1 | 1 | 0 |
| recall_at_10 | 0.979 | 0.979 | 0 |
| supported | 1 | 1 | 0 |

### scores/hybrid

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| lexical_returned | 24 | 24 | 0 |
| lexical_with_score | 0 | 24 | +24 |
| semantic_returned | 280 | 280 | 0 |
| semantic_with_score | 0 | 280 | +280 |

### scores/lexical

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| lexical_returned | 24 | 24 | 0 |
| lexical_with_score | 0 | 24 | +24 |
| semantic_returned | 0 | 0 | 0 |
| semantic_with_score | 0 | 0 | 0 |

### scores/semantic

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| lexical_returned | 0 | 0 | 0 |
| lexical_with_score | 0 | 0 | 0 |
| semantic_returned | 280 | 280 | 0 |
| semantic_with_score | 0 | 280 | +280 |

### setup

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| documents | 24 | 24 | 0 |
| supported | 1 | 1 | 0 |

### Changed samples

| Sample | Attribute | Before | After |
| --- | --- | --- | --- |
| chosen_floor | floor | none | 0.15 |
| modes/index rebuilding/hybrid | degradations | "" | semantic_index_building |
