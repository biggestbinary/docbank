# Section anchors eval results

Seven synthetic Markdown documents (made-up pseudo-words only): nested headings with repeated sibling titles, a preamble, Setext headings, headings inside code and lists, a 40-entry register, Unicode and punctuation titles, and text with no heading. Each is imported into a scratch vault with local text indexing on and a stand-in hash-vector embedding server, then read through `/api/v1/text-citations/outline` and `/section`. Before is `e0b2972e` (the PR base); after is this branch. Regenerate with the commands in the eval's package comment. Import-to-outline time varies per machine, and `builds`, `units` and `lexical_segments` can differ by one between runs when a re-import of identical bytes shares a build.

Before, every retained rendition starts with the Docbank frontmatter envelope. Its closing `---` underlines the last frontmatter line, so each document gets one bogus Setext heading section made of the envelope (`envelope_sections`: 7, one per document), and the `sections` count includes them. After, `sections` counts real heading sections only and the root entry is left out of both sides' stability measures. The before binary has no anchor, heading path, hash, or line fields, so those measures are 0 there.

- Anchor stability is 100% after a re-render (the same bytes imported again), after a move and rename, and after one sibling section is edited.
- `content_sha256` is unchanged for 100% of sections after a re-render or move. After a sibling edit it changes for the edited section and its parents (11 of 66) and stays for the other 55.
- Every line span reproduces its section's text, and every anchor reads back its own section.
- Units and lexical segments rise from one per document page to one per section, and 132 of 150 now carry a heading path (the rest are text before the first heading).

Before = before, After = after.

### ids

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| pct_with_anchor | 0 | 100 | +100 |
| sections | 73 | 66 | -7 |
| sections_with_anchor | 0 | 66 | +66 |

### indexing

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| builds | 27 | 28 | +1 |
| import_to_outline_seconds | 7.128 | 7.091 | -0.037 |
| lexical_segments | 27 | 150 | +123 |
| lexical_segments_with_heading_path | 0 | 132 | +132 |
| units | 27 | 150 | +123 |
| units_with_heading_path | 0 | 132 | +132 |

### line_spans

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| exact | 0 | 66 | +66 |
| pct_exact | 0 | 100 | +100 |
| sections | 73 | 66 | -7 |
| with_line_span | 0 | 66 | +66 |

### read_by_anchor

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| attempted | 0 | 66 | +66 |
| matched | 0 | 66 | +66 |

### shape

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| documents | 7 | 7 | 0 |
| documents_with_heading_path | 0 | 6 | +6 |
| envelope_sections | 7 | 0 | -7 |
| pct_documents_with_heading_path | 0 | 85.714 | +85.71 |
| sections | 73 | 66 | -7 |
| sections_with_heading_path | 0 | 66 | +66 |

### stability/move_rename

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| anchor_unchanged | 0 | 66 | +66 |
| anchored_sections | 0 | 66 | +66 |
| content_unchanged | 0 | 66 | +66 |
| pct_anchor_unchanged | 0 | 100 | +100 |
| pct_content_hash_unchanged | 0 | 100 | +100 |
| sections | 73 | 66 | -7 |

### stability/re_render

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| anchor_unchanged | 0 | 66 | +66 |
| anchored_sections | 0 | 66 | +66 |
| content_unchanged | 0 | 66 | +66 |
| pct_anchor_unchanged | 0 | 100 | +100 |
| pct_content_hash_unchanged | 0 | 100 | +100 |
| sections | 73 | 66 | -7 |

### stability/sibling_edit

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| anchor_unchanged | 0 | 66 | +66 |
| anchored_sections | 0 | 66 | +66 |
| content_unchanged | 0 | 55 | +55 |
| pct_anchor_unchanged | 0 | 100 | +100 |
| pct_content_hash_unchanged | 0 | 83.333 | +83.33 |
| sections | 73 | 66 | -7 |
| sections_with_changed_hash | 73 | 11 | -62 |
