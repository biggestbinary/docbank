# Section citation eval results

Three synthetic Markdown documents (made-up pseudo-words only): nested headings with repeated sibling titles, a flat register, and a document with a preamble and Unicode titles. Each is imported, and its 49 saved citations (every section's `anchor_id`, and its `heading_slug` alias where one exists, with `content_sha256`) are read back against seven re-renders: the same bytes, CRLF line endings, a preface that shifts every line, one edited sibling section, a renamed heading, a removed section, and a new section that makes a saved alias ambiguous. 343 reads in all. Before is the PR base (`f0b1fb82`), where a consumer can only read by anchor; after is this branch, where the read also carries `expected_content_sha256`. Regenerate with the commands in the eval's package comment.

"Wrong section" is a read that returns text different from what was cited, under the old citation. The truth comes from each re-render's own outline, not from the code under test. A section counts as changed when its words differ, so an edited section's parents change too.

- Unchanged sections resolve 100% before and after, across CRLF, shifted lines, and edits elsewhere. Anchors do the work; the hash does not make resolution stricter for them.
- Changed sections (25 reads) were returned with their new text before. They now fail closed as `section_stale` (409).
- Missing or ambiguous anchors (14 reads) already failed before, as the generic `invalid_text_navigation`; they are now `section_missing` (404).
- Every refusal is typed, and the whole document is never returned for a specific anchor.

### all

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| changed_citations | 25 | 25 | 0 |
| changed_typed_stale | 0 | 25 | +25 |
| failed_closed | 14 | 39 | +25 |
| failed_closed_typed | 0 | 39 | +39 |
| missing_citations | 14 | 14 | 0 |
| missing_typed_missing | 0 | 14 | +14 |
| pct_failed_closed_typed | 0 | 100 | +100 |
| pct_unchanged_resolved | 100 | 100 | 0 |
| pct_unresolvable_failed_closed | 35.897 | 100 | +64.1 |
| pct_wrong_section | 7.289 | 0 | -7.289 |
| resolved | 304 | 304 | 0 |
| resolved_by_ | 304 | 0 | -304 |
| resolved_by_alias | 0 | 107 | +107 |
| resolved_by_anchor | 0 | 197 | +197 |
| saved_citations | 343 | 343 | 0 |
| unchanged_citations | 304 | 304 | 0 |
| unchanged_resolved | 304 | 304 | 0 |
| unresolvable_failed_closed | 14 | 39 | +25 |
| wrong_section | 25 | 0 | -25 |
