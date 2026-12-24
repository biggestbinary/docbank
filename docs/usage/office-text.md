---
last_edited: 2026-12-24
title: Word, Excel and PowerPoint text
description: Search DOCX, XLSX and PPTX files with no converter, sandbox or extra setup.
---

# Word, Excel and PowerPoint text

The built-in `local-text` profile reads `.docx`, `.xlsx` and `.pptx` files
itself. There is nothing to install or pin: no LibreOffice, no `[office_pdf]`
section and no hosted provider, so it needs no consent beyond the vault's own.
The same reader runs on Linux, macOS and Windows.

| Format | What is indexed | Provenance |
| --- | --- | --- |
| `.docx` | Body text, headings, list items and tables as Markdown. | One unit without page boundaries; results list the `degraded_provenance` warning. |
| `.xlsx` | One unit per sheet, as a table of its non-empty columns. The unit keeps the sheet name. | Complete. |
| `.pptx` | One unit per slide in presentation order, with the title as a heading. | Complete, numbered from 1. |

## What is not read

Headers and footers, footnotes, comments, deleted tracked changes, speaker
notes, charts, pictures and macros are not indexed. Spreadsheets show the value
the file last cached; formulas are never evaluated. Dates and numbers keep the
form the file stores.

## Hyperlinks

A file whose only external relationships are hyperlinks is read. Docbank keeps
the link's visible text and drops the target address, so a person or an agent
reading the rendition is not sent anywhere by the document. The rendition
carries a `hyperlink_targets_dropped.N` warning, where `N` is how many targets
were left out. Docbank never opens or fetches any target. An address typed as
ordinary body text stays, as it does in other formats, and so does a cell or
shape whose visible text is itself the address.

## Refusals

A file either reads completely within its limits or is refused; nothing is
truncated. Docbank refuses a package that is malformed, empty of text, declared
as one format and built as another, or that holds an XML document type
declaration, or any external relationship other than a hyperlink: a remote
image, a linked object, an attached template, an external data connection or a
frame. It also refuses a file
whose text exceeds the output budget. Sources up to 50 MiB are accepted, each
XML part is limited to 64 MiB and all parts together to 256 MiB.

A refused file stays retained and searchable by name. Fix or re-export it, then
upload a new version.

## Legacy formats

`.doc`, `.xls`, `.ppt`, OpenDocument, RTF and Visio files still need the
sandboxed converter described in
[Local Office rendition](configuration.md#local-office-rendition). When
`[office_pdf]` is set, `.docx`, `.xlsx` and `.pptx` still use this reader.

## Upgrade

Reading hyperlink-only files, like the first release of this reader, changes
the `local-text` profile fingerprint. Docbank carries your
earlier approval forward and rebuilds the index once in the background. Names
and text already indexed stay searchable meanwhile.
