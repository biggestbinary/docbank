---
last_edited: 2026-12-24
title: Parts of text without headings
description: How Docbank cuts a long document that has no headings into numbered parts, so a search hit and a citation can name the part of the file they sit in.
---

# Parts of text without headings

A plain text, JSON, or PDF file often has no headings. Without one, the whole
file is a single [section](section-anchors.md), so a search hit cannot say
where in a long file it matched and a citation cannot name less than the file.
Docbank cuts such a document into numbered **parts**: `part-1`, `part-2`, and
so on.

## When a document has parts

Parts exist only when the retained Markdown after the Docbank envelope has no
heading and is longer than 16,000 bytes, the most `read_text_section` returns in
one page. A shorter document stays one section. A document with a single heading
keeps its heading sections and has no parts. A paged rendition with no headings
keeps citing its pages as `page-<n>`.

## What a part is

Each part appears in the text outline after the document entry with `level` 0,
no title, an empty heading path, a line span, and a content hash, like a
heading section. Its `anchor_id` is `part-<n>`. Parts are contiguous and cover
the whole body, and each is small enough to read back in one `read_text_section`
call.

A part ends at the last unit separator (`---` between blank lines) that leaves at
least a quarter of the part. Failing that, it ends at the last blank line, then
the last line break, and only then inside a line, on a character boundary. Pages
or entries are therefore not split when a separator is near.

Part numbers follow the text. An edit near the start of a file renumbers the
later parts, so keep `content_sha256` with a saved citation; it says whether a
part changed.

## In search

The rendition cuts the text at the same places, so each part has its own lexical
segments, and a lexical hit carries the part's locator: `anchor_id` `part-<n>`,
line span, rune span, and content hash. `section` granularity ranks parts of one
document independently. The locator reads back through
`POST /api/v1/text-citations/section` by its anchor.

A semantic chunk of one evidence unit that was cut into parts, such as a text
or JSON file, is not placed in a part: the stored parts cannot be proven to be
the raw text cut at known offsets, as they can for headings, so a wrong part
would be possible. Such a chunk carries no locator, so a hybrid `section` search
of a long file without headings can return the lexical result with its part
beside the semantic result without one. A PDF is placed by page: each page is
its own evidence unit, so its chunks name the part holding the page.

A rendition built before parts keeps its single section until the document is
processed again.
