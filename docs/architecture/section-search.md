---
last_edited: 2026-12-16
title: Section search
description: How search results name the heading section that matched, and how section granularity ranks sections of one document independently.
---

# Section search

A search hit that comes from retained text can name the [section](section-anchors.md)
it matched in. A reader or agent can then cite `node_id@content_version_id#anchor_id`
or open the section with `read_text_section`, instead of searching the whole
document again. The same `POST /api/v1/search` request, `docbank search`, and
the `search_documents` MCP tool all take one new option, `granularity`.

## Granularity

| Value | One result is | Locator |
| --- | --- | --- |
| `document` (default) | one document, ranked as before | the best-matching section, when the winning evidence has one |
| `section` | one heading section of one document | the section the result stands for |

`document` keeps the existing ranking and de-duplication: a request returns the
same documents in the same order with or without this feature. Only the
`locator` is new.

`section` lets two sections of one document rank apart. The lexical lane keeps
the best match per section. The semantic lane keeps the best chunk per section,
and the hybrid fusion joins the two lanes on the document **and** the section,
so a section found by both lanes gains from both, and a document is no longer
one fusion key. A match with no section, such as a filename hit, stays one
result per document with no locator.

The CLI flag is `--granularity document|section`. With `--agent` the line adds
`anchor=`, `lines=`, `runes=`, `content_sha256=`, and `heading_path=`; the table
adds a SECTION column.

`section` needs retained text, so a request that searches `media_sources`
(content not yet retained) with `section` granularity returns `422 validation`.

## The locator

| Field | Meaning |
| --- | --- |
| `anchor_id` | The section's anchor, for example `guide/setup/notes` |
| `heading_slug` | The last slug alone, when it names exactly one section |
| `heading_path` | The plain heading titles from the top heading to the section |
| `content_sha256` | SHA-256 of the section's Markdown, to check the text is unchanged |
| `line_start`, `line_end` | 1-based inclusive lines in the retained Markdown after the envelope |
| `rune_start`, `rune_end` | The section's rune span in the retained Markdown |

These are the fields of the text outline, with the same values, so
`anchor_id` and `content_sha256` can go straight to `read_text_section`
(`expected_content_sha256` fails closed if the text changed). The spans cover
the whole section, subsections included, not the matching passage. The search
`excerpt` is the matching passage.

## How it is stored

The fields live in the `locator_json` that every rendition unit already keeps
and in the retained evidence, so there is no schema change and both SQLite and
PostgreSQL read them the same way. A rendition built before this feature has no
section fields in its locators. Its hits carry no `locator` until the document
is processed again, and `granularity: "section"` returns one result per
document for it.

A semantic chunk can cross a heading. The result names the section that holds
more than half of the chunk, and no section when the stored pieces of that
chunk cannot be proven to be the ones its text was cut into (a heading the
sanitizer dropped, a piece a size limit cut, or a chunk split evenly between
two sections), because a wrong section is worse than none. Lexical segments are cut at
sections, so a lexical hit in text under a heading names that section.

Section granularity hides the plain-text build the legacy migration leaves
beside a real rendition, since it holds the same words with no sections. A
version with no real rendition keeps it as its one result.

Text outside every heading that fits one [part](section-parts.md) has no
section the outline can read back, so its hits carry no `locator` and `section`
granularity returns one result per document for it. A longer file with no
headings is cut into parts, and its hits name the part they matched in.
