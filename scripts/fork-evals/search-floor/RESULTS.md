# Search floor eval results

Synthetic 24-document vault, 16 present-topic and 12 absent-topic queries, stand-in hash-vector embedder. Before is the binary built at `ee89eaea` (main before the search refactor, PR #12); after is the PR branch. The stand-in vectors set the similarity scale, so the chosen floor shows the mechanism, not a value for a real model. Both runs support the floor, so every quality, score and mode row is identical. The refactor changes one degradation label and the CLI text for an invalid floor. HTTP and MCP text are unchanged. Regenerate with the commands in the eval's package comment.

Before = before, After = after.

### modes

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| actual_differs | 4 | 4 | 0 |
| actual_differs_with_reason | 3 | 3 | 0 |
| refused | 2 | 2 | 0 |
| requests | 9 | 9 | 0 |

### quality/hybrid/floor=0.05

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 0 | 0 | 0 |
| absent_hits | 48 | 48 | 0 |
| mrr | 1 | 1 | 0 |
| recall_at_10 | 0.979 | 0.979 | 0 |
| supported | 1 | 1 | 0 |

### quality/hybrid/floor=0.1

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 0.75 | 0.75 | 0 |
| absent_hits | 4 | 4 | 0 |
| mrr | 1 | 1 | 0 |
| recall_at_10 | 0.937 | 0.937 | 0 |
| supported | 1 | 1 | 0 |

### quality/hybrid/floor=0.15

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 1 | 1 | 0 |
| absent_hits | 0 | 0 | 0 |
| mrr | 1 | 1 | 0 |
| recall_at_10 | 0.937 | 0.937 | 0 |
| supported | 1 | 1 | 0 |

### quality/hybrid/floor=0.2

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 1 | 1 | 0 |
| absent_hits | 0 | 0 | 0 |
| mrr | 1 | 1 | 0 |
| recall_at_10 | 0.937 | 0.937 | 0 |
| supported | 1 | 1 | 0 |

### quality/hybrid/floor=0.3

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 1 | 1 | 0 |
| absent_hits | 0 | 0 | 0 |
| mrr | 1 | 1 | 0 |
| recall_at_10 | 0.937 | 0.937 | 0 |
| supported | 1 | 1 | 0 |

### quality/hybrid/floor=0.4

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 1 | 1 | 0 |
| absent_hits | 0 | 0 | 0 |
| mrr | 0.813 | 0.813 | 0 |
| recall_at_10 | 0.771 | 0.771 | 0 |
| supported | 1 | 1 | 0 |

### quality/hybrid/floor=0.5

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 1 | 1 | 0 |
| absent_hits | 0 | 0 | 0 |
| mrr | 0.625 | 0.625 | 0 |
| recall_at_10 | 0.542 | 0.542 | 0 |
| supported | 1 | 1 | 0 |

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
| absent_hits | 48 | 48 | 0 |
| mrr | 1 | 1 | 0 |
| recall_at_10 | 0.979 | 0.979 | 0 |
| supported | 1 | 1 | 0 |

### quality/semantic/floor=0.1

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 0.75 | 0.75 | 0 |
| absent_hits | 4 | 4 | 0 |
| mrr | 1 | 1 | 0 |
| recall_at_10 | 0.937 | 0.937 | 0 |
| supported | 1 | 1 | 0 |

### quality/semantic/floor=0.15

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 1 | 1 | 0 |
| absent_hits | 0 | 0 | 0 |
| mrr | 1 | 1 | 0 |
| recall_at_10 | 0.937 | 0.937 | 0 |
| supported | 1 | 1 | 0 |

### quality/semantic/floor=0.2

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 1 | 1 | 0 |
| absent_hits | 0 | 0 | 0 |
| mrr | 1 | 1 | 0 |
| recall_at_10 | 0.937 | 0.937 | 0 |
| supported | 1 | 1 | 0 |

### quality/semantic/floor=0.3

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 1 | 1 | 0 |
| absent_hits | 0 | 0 | 0 |
| mrr | 1 | 1 | 0 |
| recall_at_10 | 0.937 | 0.937 | 0 |
| supported | 1 | 1 | 0 |

### quality/semantic/floor=0.4

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 1 | 1 | 0 |
| absent_hits | 0 | 0 | 0 |
| mrr | 0.813 | 0.813 | 0 |
| recall_at_10 | 0.708 | 0.708 | 0 |
| supported | 1 | 1 | 0 |

### quality/semantic/floor=0.5

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| absent_accuracy | 1 | 1 | 0 |
| absent_hits | 0 | 0 | 0 |
| mrr | 0.313 | 0.313 | 0 |
| recall_at_10 | 0.104 | 0.104 | 0 |
| supported | 1 | 1 | 0 |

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
| lexical_with_score | 24 | 24 | 0 |
| semantic_returned | 280 | 280 | 0 |
| semantic_with_score | 280 | 280 | 0 |

### scores/lexical

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| lexical_returned | 24 | 24 | 0 |
| lexical_with_score | 24 | 24 | 0 |
| semantic_returned | 0 | 0 | 0 |
| semantic_with_score | 0 | 0 | 0 |

### scores/semantic

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| lexical_returned | 0 | 0 | 0 |
| lexical_with_score | 0 | 0 | 0 |
| semantic_returned | 280 | 280 | 0 |
| semantic_with_score | 280 | 280 | 0 |

### setup

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| documents | 24 | 24 | 0 |
| supported | 1 | 1 | 0 |

### Changed samples

| Sample | Attribute | Before | After |
| --- | --- | --- | --- |
| floor_errors/auto with a floor/cli | text | error: --min-similarity requires --mode semantic or hybrid | error: invalid search request: min_similarity requires semantic or hybrid mode |
| floor_errors/hybrid with a NaN floor/cli | text | error: --min-similarity must be a finite number | error: invalid search request: min_similarity must be a finite number |
| floor_errors/lexical with a floor/cli | text | error: --min-similarity requires --mode semantic or hybrid | error: invalid search request: min_similarity requires semantic or hybrid mode |
| modes/index rebuilding/hybrid (media) | degradations | semantic_unavailable | semantic_index_building |
