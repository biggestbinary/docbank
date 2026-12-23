# Office text eval results

Synthetic corpus: 3 DOCX, 3 XLSX and 3 PPTX that must read, plus 6 inputs that must be refused. A default install, with no `[office_pdf]`. Before is the base commit `9d11d45b` (`office_text_eval_before` builds its composite); after is this branch. Regenerate with the commands in the eval's package comment. Timings vary by host.

### Readable documents on a default install (no LibreOffice)

| Format | Files | Admitted before | Admitted after | Searchable before | Searchable after | Sheet names or slide numbers kept |
| --- | --- | --- | --- | --- | --- | --- |
| .docx | 3 | 0/3 | 3/3 | 0/3 | 3/3 | n/a |
| .xlsx | 3 | 0/3 | 3/3 | 0/3 | 3/3 | 3/3 |
| .pptx | 3 | 0/3 | 3/3 | 0/3 | 3/3 | 3/3 |

Searchable by one query term: 0 of 9 before, 9 of 9 after.

### Inputs that must be refused

| Case | Before | After |
| --- | --- | --- |
| truncated.docx | no reader | refused |
| entity.docx (document type declaration) | no reader | refused |
| empty.docx | no reader | refused |
| huge.docx (over the 64 KiB output budget) | no reader | refused |
| escaping.xlsx (sheet target outside the package) | no reader | refused |
| disguised.xlsx (a Word package named as a spreadsheet) | no reader | refused |

Render time after, 9 documents: median 0.7 ms, p95 1.8 ms. The LibreOffice route took about 4 s per document in the [Office render eval](../office-render/RESULTS.md).
