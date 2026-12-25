---
last_edited: 2026-12-16
title: Section citations
description: How a saved section anchor and content hash reopen the same section, or fail closed, after a document is rendered again.
---

# Section citations

A [section anchor](section-anchors.md) names a section by its headings, so it
survives a re-render, a move, and an edit to another section. It does not say
whether the words under it are still the words someone cited. A consumer that
saves `anchor_id` with `content_sha256` can ask Docbank to check that.

`read_text_section` and `POST /api/v1/text-citations/section` accept
`expected_content_sha256`, the `content_sha256` saved with the citation. Docbank
finds the section first, then compares hashes, and returns text only when they
match:

| Outcome | Status | Code |
| --- | --- | --- |
| The anchor (or an unambiguous `heading_slug`) names one section and its hash matches | 200 | none; `resolved_by` is `anchor` or `alias` |
| The section exists but its text hashes differently | 409 | `section_stale` |
| No section has the anchor, or the alias is shared by several sections | 404 | `section_missing` |

The 404 and 409 responses carry no text, and Docbank never answers a specific
anchor with a neighbouring section or the whole document. Without
`expected_content_sha256` the read behaves as before and returns whatever the
section holds now; `content_sha256` in the response still lets the caller
compare. A read by `section` range accepts the hash too and answers `section_stale`
on a mismatch. A response's `resolved_by` is `range`, `anchor`, or `alias`, and
`anchor_id` is always the full anchor.

The citation in the request pins one exact rendition, so these checks compare a
saved section against the rendition of the version or the build the caller
chooses. To check a saved citation against a newer rendition, take the citation
of that rendition (for example from a current document summary) and send the
saved anchor and hash with it. Docbank does not look for a moved or renamed
section: a renamed heading is `section_missing` or `section_stale`, and finding
its successor is the caller's decision.
