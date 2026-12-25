---
last_edited: 2026-12-15
title: Section anchors
description: How Docbank names each section of retained Markdown with a stable anchor, heading path, content hash, and line span.
---

# Section anchors

Docbank names every heading section of a retained rendition so a reader, an
agent, or another program can cite it, return to it, and notice when its text
changed. The name comes from the headings, not from where the section sits in
the file, so it survives an edit to a sibling section, a move or rename of the
document, and a rebuild by another rendition engine that produces the same
headings.

The outline, section read, and citation resolve calls
([HTTP reference](http-api.md#retained-text-sections), MCP tools
`get_text_outline`, `read_text_section`, and `resolve_text_citation`) return
these fields:

| Field | Meaning |
| --- | --- |
| `anchor_id` | The section's identity: its heading slugs from the top heading down, joined by `/`, such as `guide/setup/notes`. The document root has the empty anchor. |
| `heading_slug` | The last slug alone, such as `notes-2`. It appears only when exactly one section ends in that slug and no section has it as its full anchor, so it never guesses. |
| `heading_path` | The plain heading titles from the top heading to this one. A heading with no text is left out; the root has an empty array. |
| `content_sha256` | Lowercase SHA-256 of the section's Markdown, with CRLF read as LF and without trailing whitespace or trailing `---` unit separators. It is verification metadata: it says whether the text under an anchor changed, and is not part of the anchor. |
| `line_start`, `line_end` | 1-based inclusive lines of the section in the retained Markdown after the Docbank frontmatter envelope. The span stops at the last line of text, not at trailing blank lines or separators. |

## The grammar (`docbank-section-anchor/v1`)

1. Reduce each heading to plain text: a link keeps its label; HTML tags,
   backslash escapes, and emphasis or code marks (`*`, `_`, `` ` ``, `~~`) go; an
   underscore between two letters or numbers stays, as in `snake_case`; a link
   destination may hold balanced parentheses; whitespace collapses; the result
   is NFC-normalized and stops at 160 code points.
2. Make the slug: lowercase, each space becomes `-`, and keep only letters,
   numbers, combining marks, `-`, and `_`. Text with none of those is `section`.
3. A slug already used by an earlier sibling under the same parent gets `-2`,
   `-3`, and so on. Siblings are the headings between one parent and the next
   heading at its level or above, so the same title under different parents is
   not a collision.
4. The anchor is the parent's anchor, `/`, and the slug. A heading that skips
   levels still hangs from the nearest shallower heading.

Text before the first heading belongs to the root. A quotation resolved there
gets the anchor `page-<n>` when the rendition is paged and the envelope's
navigation names the page that holds it (`n` is the 1-based page number), and
`line-<n>`, `n` being its first line, otherwise; one inside a section gets that
section's anchor. A paged document whose pages have no headings is therefore
cited by page, and any other document with no headings by line. A `page-<n>` or
`line-<n>` anchor only says where the quotation sits: it names no section, so
`read_text_section` answers it with `section_missing`, and the `content_sha256`
that comes with it covers the whole document. Read such text by range. A page that
follows a heading belongs to that heading's section, not to a page anchor.
Navigation entries of page units carry a `page` number for this; a page with no
text has no entry, so a page is never inferred from an entry's position.
The rendition's units and lexical segments follow the same headings, so a
search hit inside a section reports that section's heading path.

Headings are the top-level ATX and Setext headings of the stored Markdown. Text
inside lists, quotes, code blocks, and tables is content. The retained
rendition's own `docbank:` frontmatter and the `---` lines between units are not
headings and do not end a section's text. A `---` directly under a line of text
is a Setext underline, so it stays in its section even when the section has no
other body; only a `---` on a line of its own after a blank line is a separator.
A quotation that lies wholly inside the envelope is metadata and gets no
placement; one that starts in it is placed from the first character of the body.

## Read a section by anchor

`read_text_section` and `POST /api/v1/text-citations/section` accept
`anchor_id` in place of `section`: send either the range or the anchor, not
both. The value is a full `anchor_id` or an unambiguous `heading_slug` from the
outline. An unknown or ambiguous value fails as `section_missing` instead of
picking a section; [section citations](section-citations.md) adds a hash check
that keeps a saved anchor from reading changed text. The response carries the
section's bounds, so a page sequence can continue by range or by anchor.

## Limits

An anchor is stable only while the headings it is built from stay the same:
renaming a heading changes its anchor and those of its subsections, and
reordering same-titled siblings swaps their `-2` suffixes. Use `content_sha256`
to tell an unchanged section from an edited one. Finding a renamed section in a
new rendition is a separate problem this grammar does not solve.

The grammar is versioned by the name above. A change to it ships under a new
name, and the golden inputs and expected anchors in
`document/testdata/anchors/golden-v1/` pin the current one for any other
implementation that needs to produce the same anchors.
