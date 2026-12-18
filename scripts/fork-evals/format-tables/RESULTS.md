# Format tables eval results

`run.sh` snapshots, from synthetic catalog data, the extension chosen for every
catalog media type (plus a few off-catalog ones) and the Office provider
capability rows with the provider fingerprint (76 lines). Before is `d035b72a`
(the PR base); after is the PR branch.

| Measure | Before | After | Same |
| --- | --- | --- | --- |
| Office provider fingerprint | identical | identical | yes |
| Office capability rows (12) | identical | identical | yes |
| Extension, types with a literal in `extensionForMediaType` | identical | identical | yes |
| Extension, types that fell through to the host MIME database | `.bin`, `.oga`, `.ehtml`, `.xht`, `.gem`, `.bin` | `.msg`, `.ogg`, `.html`, `.xhtml`, `.tar`, `.dwf` | no, by design |

The six differing types (`application/vnd.ms-outlook`, `audio/ogg`, `text/html`,
`application/xhtml+xml`, `application/x-tar`, `model/vnd.dwf`) had no literal, so
the base answer came from the host's MIME database (the odd `.ehtml` and `.gem`
spellings, or `.bin`). Looking the catalog up first makes them follow the
catalog's first extension on every host.
