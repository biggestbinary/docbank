# Fork ledger

This file belongs to `biggestbinary/docbank` only. It is never part of a patch
for `kenn-io/docbank`, and neither are `scripts/fork-evals/`, the `eval` target
in `Makefile`, the `docbank_eval` entries in `.golangci.yml`, or the "Fork
evals" section of `docs/internal/development.md`.

It answers three questions:

1. What public surface do clients of this fork rely on? ([Client contract](#client-contract))
2. What did each fork PR change, and what should happen to it? ([Patch table](#patch-table))
3. How are the upstream-bound changes grouped, and what does each patch do?
   ([Curated series](#curated-series) and [Patch notes](#patch-notes))

Keep it current: every new fork PR adds or updates its row in the same PR.

## Classification test

Anything handed to `kenn-io/docbank` becomes their code to maintain. A change
is an **upstream candidate** only when it is likely to be accepted: a general
gain (usefulness, performance or simplicity) for any docbank user, not support
for one integration. Integration-only behavior stays small and fork-only, or
lives in the consumer's own repository. Upstream-bound code, docs, tests and
commit messages name no consumer product.

| Status | Meaning |
| --- | --- |
| upstream | In a curated series below; send when the owner decides. |
| redesign first | Fork behavior is not yet in a shape upstream should take. |
| fork-only | Stays here: evals, fork tooling, or integration-only behavior. |
| hold | Open or unreviewed; not built into a series yet. |

Fork PR limits (`AGENTS.md`): at most one unreviewed PR per stack and 10 open
PRs in total.

## Client contract

The public surface that applications using the fork depend on. Values are those
of fork `main` at the time of writing; the fork's own tests and OpenAPI file
(`internal/api/openapi.yaml`) are authoritative. The consumer side of this
contract and its integration test are owned by `the_collector`
(Kata `the_collector#mpm0`, contract section in its
`docs/design/architecture.md`); this file does not duplicate them.

### Daemon, auth and versions

| Item | Fork value | Upstream `main` |
| --- | --- | --- |
| Daemon protocol revision (`internal/daemonconn/runtime.go`) | `148` | `143` |
| Storage schema version (`internal/store/store.go`) | `50` | `51` |
| Auth | `X-Api-Key: <key>` or `Authorization: Bearer <key>`; the daemon always enforces a key | same |
| Liveness | `/health`; `/api/ping` for `version` during an upgrade (see "API stability for consumers" in `docs/internal/development.md`) | same |

Raise the protocol revision whenever an older running daemon could misread a new
request. #26 landed `148` on fork `main`; the open PRs are numbered in merge
order: #27 takes `149` and #28 takes `150`. A PR that merges out of that order
renumbers. Revisions in the upstream-candidate series are independent of the
fork's numbers (see [Curated series](#curated-series)).

### Endpoints and headers

| Area | Route | Notes |
| --- | --- | --- |
| Upload with origin | `POST /api/v1/uploads` | Query `parent_path` or `parent_id`, `name`. Headers `X-Docbank-Blob-Hash`, `X-Docbank-Blob-Size`, `X-Docbank-Provenance` (JSON origin: `source_kind`, `source_description`, `original_path`, optional `supersedes`), `X-Docbank-URL-Fetch` (refused when `[intake] api_only`). Guide: `docs/usage/upload-provenance.md`. |
| New revision | `PUT /api/v1/nodes/{id}/content` | Revision-conditional; the same origin header supersedes an earlier receipt. |
| Origin of a node | `GET`/`POST /api/v1/nodes/{id}/provenance` | |
| Find versions by receipt | `GET /api/v1/provenance/versions` | `source_kind`, `source_description`, `limit`, `offset`; returns `active` per version. |
| Search | `GET`/`POST /api/v1/search` | Request: `mode`, `min_similarity`, `fence`, `scope`, `profile`. Response per hit: `lexical_score`, `semantic_score`; response: `requested_mode`, `actual_mode`, `degradations`, `warnings`. |
| Exact-version fences | `POST /api/v1/processing/source-fences/resolve` | Fence reaches retained versions of a live file (`docs/usage/retained-version-fences.md`). |
| Coverage and processing | `GET /api/v1/coverage`, `POST /api/v1/processing/plans`, `/jobs`, `/consent/grants`, `GET /api/v1/processing/profiles` | Built-in profile `local-text` needs no consent. |
| Renditions | `POST /api/v1/renditions/select`, `/text`, `/windows` | Warnings: `degraded_provenance`, `converted_format`, `machine_ocr`, `partial_ocr_failure`, `external_references_blocked`. |
| Section citations | `POST /api/v1/text-citations/outline`, `/resolve`, `/section` | `/section` takes `expected_content_sha256`; stale text fails closed (`section_stale`, 409; `section_missing`, 404). Docs: `docs/architecture/section-anchors.md`, `docs/architecture/section-citations.md`. |
| Documents | `GET /api/v1/documents`, `POST /api/v1/documents/resolve` | |
| Effective limits | `GET /api/v1/restrictions` | `{intake_api_only, mcp_tools_limited, ...}` (replaced `GET /api/v1/substrate`). |

### Error and degradation codes

`intake_disabled` (403), `validation` (422), `stale_version` (409),
`section_stale` (409), `section_missing` (404), `invalid_text_navigation`,
`semantic_unavailable`, `semantic_index_building`. Branch on `code`, never on
`detail`.

### Configuration keys

| Key | Meaning |
| --- | --- |
| `api_key` | Daemon key; empty means an ephemeral per-run key on loopback. |
| `[intake] api_only` | Refuse every built-in intake path; the HTTP upload API keeps working. |
| `[mcp] tools` | MCP tool allowlist; unset keeps all, `[]` offers none. A stale `[substrate]` table makes the config fail to load. |
| `[office_pdf] libreoffice`, `libreoffice_sha256` | Opt in to the pinned, sandboxed LibreOffice that lets `local-text` read legacy Office, OpenDocument, RTF and Visio. |

MCP tools used: `search_documents`, `get_document`, `read_rendition_text`,
`get_text_outline`, `read_text_section`, `resolve_text_citation`. Adapter
identities: `docbank-local-text-rendition/v1`, `docbank-mhtml-rendition/v1`,
`docbank-section-anchor/v1`.

## CI on fork PRs

Fork PR checks run `kenn-io/docbank/.github/workflows/ci.yml@main`
(`.github/workflows/ci-pr.yml`), that is upstream's current workflow, against
the fork's tree. A fork PR can therefore fail for reasons its diff did not
cause. Triage a red PR against fork `main` before changing code: check out
`origin/main` in a scratch worktree and reproduce the failure there. Known
baseline failures as of PR #29 (all reproduce on `origin/main` `827cb938`, none
touch files in that PR):

| Check | Cause | Where it starts |
| --- | --- | --- |
| Public documentation | `docs/llms.txt` lacks the "Read retained versions" entry that `docs/zensical.toml` lists; `python3 docs/scripts/check_markdown_sources.py` fails on `main` too. Fixed by #30 (kata `gsdc`). | #17 |
| Web application | `frontend/src/uploadMediaType.test.ts` expects `multipart/related` for the MHTML extensions that `document/format_metadata.json` now lists; `npm test -- src/uploadMediaType.test.ts` fails on `main`. Fixed in the pw9w CI PR (kata `vtbm`). | #7 |
| golangci-lint | 66 findings, the same set with the same messages on `main` (`custom-gcl run ./...`); none is in a file #29 changes. Cleared to 0 in the pw9w CI PR (kata `hvk6`). | #1 to #28 (the series branches fix their own copies) |
| Windows shards 1, 3, 4 (amd64, arm64) | `document` golden tests read `testdata/anchors/golden-v1/*.md` through Windows CRLF checkout (reproduced on `main` by converting to CRLF); `TestOfficeRuntimeSharedOnlyForSamePin` and `TestOfficeRenditionProfileBindsDescriptorAndLimits` pass the POSIX path `/opt/synthetic/...`, which is not absolute on Windows. Fixed in the pw9w CI PR with `-text` on the golden files and a `t.TempDir()` pin (kata `sqyt`, `7rad`); the Windows runs themselves are not yet confirmed. | #22, #23, #21 |
| Browser reports and original exports | The upstream workflow runs `make email-search-browser-test`; the fork's `Makefile` has no such target because the fork is behind `upstream/main`. Fixed by #30, which brought the target in (kata `aqrf`). | infrastructure |
| Resolve Render PDF image | The workflow looks for `ghcr.io/kenn-io/docbank-render-pdf` at the hash of the fork's changed `.github/docker/render-pdf/Dockerfile` (#6); no such image exists, and the fork must not publish to that namespace. The PR now builds the image on the runner from the checked-out Dockerfile and `scripts/render-pdf-owner-proof.sh` refuses a mismatched recipe digest (kata `d9ws`). | infrastructure (#6) |
| macOS tests | Job conclusion `cancelled` with no step run and no runner assigned (`runner_name` empty; 21:47 to 22:18); no test failure was reported. | infrastructure |

The upstream-candidate series carry fixes for their own lint findings. The
Windows items above are also open in series 2b and 3 (golden CRLF, POSIX test
path); fix them there before sending those series, with a `.gitattributes`
`eol=lf` entry for the golden files and `filepath.Join`/`t.TempDir()` for the
Office pin.

## Patch table

Sizes are non-test, non-generated, non-doc Go lines (`+added/-removed`, files).
"Eval" cites the fork-only eval under `scripts/fork-evals/` and the headline
result, which is also in the PR description. Risk is the likelihood and cost of
a regression for an existing user, as judged when the PR was written.

| PR | What changed | Why any docbank user benefits | Size | Risk | Eval evidence | Status (series) |
| --- | --- | --- | --- | --- | --- | --- |
| #1 | Daemon runtime record written owner-only (`0600`, vault dir `0700`). | On a shared host, another local user can no longer read the daemon's API key. | 2 files +42/-2 | Low | `runtime-perms`: file readable by a second user yes → no when the vault dir was widened. | upstream (1) |
| #2 | "Substrate mode": one switch that disables built-in intake and limits MCP tools. | Operators can run docbank as an API-only store with a smaller agent tool surface. | 10 files +289/-8 | Medium (one switch joined two unrelated limits) | `substrate`: default parity identical; limited mode lists 3 tools and refuses 16 of 17 intake probes. | redesign first, done by #26 (4) |
| #3 | Per-lane raw scores, similarity floor (`min_similarity`), requested vs actual mode. | Callers can judge a hit, and stop the vector lane returning neighbors for topics the vault lacks. | 19 files +268/-74 | Medium (response fields, protocol) | `search-floor`: absent-topic queries with no hit 0.00 → 1.00 (semantic and hybrid, floor 0.15) at a recall cost of 0.04. | upstream (3) |
| #4 | Eval for #3. | None; test tooling. | no code | None | The eval itself. | fork-only |
| #5 | Per-page embedded-text-else-OCR fallback with retry and failed-page placeholders. | Scanned and mixed PDFs keep the text they have instead of failing whole or losing pages. | 5 files +483/-24 | Medium | `pdf-ocr`: mean per-page recall 0.389 (text layer) / 0.667 (whole-document OCR) → 0.922; aborted documents 2 → 0; omitted pages 13 → 0. | upstream (1) |
| #6 | Sandboxed LibreOffice renditions for legacy Office, OpenDocument, RTF and Visio. | Those files become searchable on the user's machine, opt-in and pinned by hash. | 21 files +853/-42 | Medium (new sandboxed subprocess; opt-in) | `office-render`: 10 of 11 formats refused → admitted; conversion 0/5 → 5/5 for `.docm`, `.odp`. | upstream (2a) |
| #7 | Detect MHTML and Confluence `.doc` archives and extract their text locally. | Web archives become searchable without a hosted provider; active content is dropped. | 20 files +1197/-27 | Medium (new parser; bounded) | `mhtml`: `.doc`, `.mht`, `.mhtml` admitted 0 → 8 each on a synthetic corpus. | upstream (2a, with #9, #11, #20) |
| #8 | Office and PDF share one page reader; memory or time limits become retryable. | A big converted document no longer fails permanently on a transient limit. | 3 files +99/-49 | Low | `readpage`: same outcomes for all cases except page-read RSS and deadline, `policy_rejected` → `capacity`. | upstream (2b; depends on #6) |
| #9 | Lexer-based CSS reference check for MHTML. | `url()` inside a comment no longer raises a false external-reference warning. | 6 files +266/-301 | Low | `mhtml`: archives needing the warning that got it 26/28 → 28/28. | upstream (2a) |
| #10 | One status connection; one shared MCP allowlist check. | Fewer daemon connections for `daemon status`; one validator. | 6 files +44/-46 | Low | `substrate`: connections 2 → 1; output identical. | redesign first, folded into series 4 |
| #11 | MHTML uses the catalog `local_only` flag and shares the EPUB test matrix and budget. | One budget type, one table-driven test; no behavior change. | 6 files +70/-37 | Low | `mhtml`: 224 budget cases identical; catalog `local_only` gains `mhtml`. | upstream (2a) |
| #12 | One `min_similarity` validator and one degradation derivation. | One place decides the degradation label; a media-source hybrid search reports `semantic_index_building` correctly. | 7 files +83/-61 | Low | `search-floor`: only the media-source label changes. | upstream (3, with #3) |
| #13 | Move every fork eval under `scripts/fork-evals/` behind `docbank_eval`; add `make eval`. | None for upstream; keeps `make test` free of evals. | no code | None | Every eval kept. | fork-only |
| #14 | `local-text` profile routes PDF, email, web archive, EPUB and Office through local readers, with rendition warnings. | One built-in profile indexes every local format with no hosted provider and no consent grant; hits say when text came from conversion or OCR. | 22 files +802/-25 | Medium | `local-text`: 21 synthetic files admitted 6 → 21, searchable 6 → 15, warnings correct 3 → 15. | upstream (2b) |
| #15 | Carry consent across the local-text identity change; scope warnings to cited builds. | An upgrade keeps semantic search; a name-only hit no longer claims a warning. | 10 files +248/-75 | Medium (consent) | `local-text-upgrade`: consent kept after revoke and re-approve no → yes; name hits with warnings 8 → 0. | upstream (2b) |
| #16 | Bind an origin fact to the version an upload creates; receipt lookup. | Origin and version are written together, so a crash cannot leave a version without its origin. | 15 files +593/-103 | Medium (write path; pg index migration) | `provenance`: versions with receipt and origin bound 0% → 100%; writes left without the fact 8 → 0. | upstream (3; guide made neutral by #25) |
| #17 | Source fences and rendition reads reach retained versions of live files. | A caller can read, plan and cite the exact version it saw after the file changed. | 15 files +223/-75 | Medium (fence semantics) | `retained-version`: failed reads and starts of version 1 per operation 12 → 0. | upstream (3) |
| #18 | Eval for the #15 fixes. | None; test tooling. | no code | None | `local-text-upgrade`. | fork-only |
| #19 | Single-attempt OCR option; smaller local OCR interface. | A smaller seam, same behavior and retry counts. | 5 files +47/-89 | Low | `pdf-ocr`: identical across six scenarios. | upstream (1, folded into #5) |
| #20 | Decode an MHTML HTML part's charset once so inspect and render agree. | The same file gets the same verdict from preflight and renderer. | 5 files +121/-132 | Low | `mhtml`: inspect/render disagreements 5 → 0 of 15. | upstream (2a) |
| #21 | Build the Office runtime once; drop the global runtime map. | Removes a global and a test seam. | 5 files +59/-90 | Low | `office-render`: startup logs and conversions identical. | upstream (2b) |
| #22 | Heading-path section anchors, line spans and content hashes for retained text. | Agents can cite a section by name and detect that its text changed; fixes a bogus "envelope" heading. | 15 files +728/-132 | Medium (new grammar, versioned) | `section-anchors`: envelope read as a heading 7 of 7 → 0; anchors 0% → 100%. | upstream (3) |
| #23 | `page-<n>` anchors, Setext-safe trim, unit cap. | Fixes review findings in #22. | 7 files +134/-26 | Low | Golden fixtures and the `section-anchors` benchmark. | upstream (3, folded into #22) |
| #24 | Citations fail closed when the text changed or is gone. | A saved section citation never returns different text. | 8 files +100/-27 | Low | `section-citations`: changed or missing sections failing closed 35.9% → 100%; wrong-section reads 25 → 0. | upstream (3) |
| #25 | Source-neutral upload provenance guide; supersede lookup test. | Docs and tests only. | no code | None | None needed. | upstream (3, folded in) |
| #26 | Split substrate mode into `[intake] api_only` and `[mcp] tools`. | Either limit works alone; the MCP list no longer needs intake disabled. | 12 files +138/-143 | Medium (breaking config key) | `restrictions`: all four combinations. | upstream (4, with #2 and #10 squashed) |
| #27 | Section locators on search hits; `granularity: "section"`. | Citable hits and sections ranked apart; no schema change. | 23 files +717/-68 | Medium | `section-search` (open PR). | hold (open; unreviewed) |
| #28 | Search fence up to 65,536 versions (was 4,096). | One ranked result over a large exact-version set. | 12 files +58/-28 | Low | `large-fence`: HTTP 422 → 200 for a 27,000-version fence. | hold (open; unreviewed) |
| 8vam | This ledger; local-text eval moved behind `docbank_eval`; three stale tests fixed. | None for upstream; fork bookkeeping. | no code | None | `local-text`: see the PR. | fork-only |

Fork-only paths, excluded from every series: `FORK.md`, `scripts/fork-evals/`,
the `eval` target in `Makefile`, the `docbank_eval` lines in `.golangci.yml`
and the "Fork evals" section (plus its two cross-references) in
`docs/internal/development.md`.

## Curated series

Squashed patches on `upstream/main` (`33151ac2`, 2026-12-16), kept as branches
named `upstream-candidate/*` in this fork. Per-PR cherry-picks do not apply on
their own, so each series is built in dependency order and carries only the
commits it needs. None contains a fork-only path, a consumer product name or
real data. Each is lint-clean with `-new-from-rev=upstream/main`, and `go test
-tags fts5 ./...` fails only the environmental tests that also fail on
`upstream/main` here (daemon, sandbox and trafilatura tests that need a
sandbox and sockets).

| Branch | Fork PRs | Commits | Size (all files / non-test Go) | Protocol | Needs |
| --- | --- | --- | --- | --- | --- |
| `upstream-candidate/1-security-resilience` | #1, #5, #19 | 2 | 17 files +1218/-50 / 8 files +505/-48 | 143 | none |
| `upstream-candidate/2a-office-and-web-archives` | #6, #7, #9, #11, #20 | 2 | 78 files +4279/-384 / 32 files +2236/-264 | 143 | none |
| `upstream-candidate/3-search-provenance` | #3, #12, #16, #17, #22, #23, #24, #25 | 7 | 136 files +5351/-478 / 53 files +2004/-387 | 144 | none |
| `upstream-candidate/2b-local-text-routing` | #8, #14, #15, #21 (plus 1 and 2a) | 9 | 252 files +12842/-1034 / 101 files +5736/-761 | 144 | 1, 2a, 3 |
| `upstream-candidate/4-deployment-controls` | #2, #10, #26 | 1 | 25 files +948/-22 / 11 files +292/-18 | 144 | none |

How this differs from the starting classification: #8 moved from series 1 to
2b because it needs #6's Office renderer; #19 was folded into #5; #9, #11 and
#20 ship with #7; #12 ships with #3; #22 to #25 ship with the provenance
series because #22 to #24 depend on #1, #3, #14 and #16; and the
"deployment controls" series is the redesigned #26 state, not the original #2.

Land them in this order: 1, 2a, 3, 2b, then 4. Series 3 and series 4 both
move the protocol revision from 143 to 144 (the fork's `148` to `150` are
fork-history numbers and do not carry over) and series 2b stacks on 3, so the
later of 3 and 4 must renumber when both are sent; verify every revision
against `upstream/main` before sending. Series 3 adds one SQLite index and one
PostgreSQL migration (`000009_ingest_source_lookup`) with its schema contract
file, which also lifts the fork's schema version contract test.

Dependencies found while building (for reordering): #19 needs #5; #11 needs #6,
#7 and #9; #14 needs #3, #5, #6, #7, #11 and #12; #15 needs #14; #17 sits on
#3 and #12; #22 needs #1, #3, #14 and #16; #23 needs #22; #24 needs #1, #14,
#22 and #23; #10 needs #2; #8 needs #6.

To rebuild a series after upstream moves, rebase the branch onto the new
`upstream/main` (series 2b onto series 3), re-run lint with
`--new-from-rev=upstream/main`, and update the sizes above.

## Patch notes

One paragraph per patch: the problem, the change, who benefits, the risk. The
numbers are from the PR's eval; the code and the eval are not repeated here.

### Series 1: security and resilience

**Owner-only runtime record (#1).** The daemon's runtime record holds the API
key and shutdown token, and the library that writes it publishes it as
world-readable. On a shared machine any local user who could reach the vault
directory could read the key. The record is now created `0600` inside a `0700`
vault directory owned by the current user (a protected DACL on Windows). Every
user of a shared host benefits. Risk is low: only the file mode changes. With
the vault directory widened to `0755`, a second local user could read the
record before and cannot after.

**Per-page text-or-OCR for PDFs (#5, #19).** A PDF with a text layer on some
pages and scans on others either lost the scanned pages or failed the whole
document when one OCR call failed. Each page now uses its embedded text when
readable and falls back to local OCR otherwise, retries a failing page, and
marks a page it cannot read with a placeholder. The OCR interface shrank to
two methods and a single-attempt option, with the same retry counts. Anyone
importing mixed PDFs benefits. The risk is moderate: more OCR calls on mixed
files. On six synthetic documents mean per-page recall went from 0.389 (text
layer only) and 0.667 (whole-document OCR) to 0.922, with no document aborted
and no page silently dropped.

### Series 2a: Office and web archives

**Sandboxed Office renditions (#6).** Legacy Office, OpenDocument, RTF and
Visio files could not be indexed locally. When the operator pins a LibreOffice
by path and hash, docbank converts them inside a sandbox, reads the pages and
reports `converted_format` or `degraded_provenance` where the conversion cannot
name original pages. It is opt-in and absent without `[office_pdf]`. The risk is
a new sandboxed subprocess, bounded by size, page and time limits. Ten of
eleven synthetic formats go from refused to admitted.

**Web archives (#7, #9, #11, #20).** `.mhtml`, `.mht` and Confluence "Export to
Word" `.doc` files are really MIME archives. Docbank now detects them by bytes,
extracts visible text and image alt text as Markdown on this machine, drops
active content, and counts every reference a browser would fetch without
following one. Follow-ups decode each HTML part's character set in one place so
inspection and rendering agree, read CSS with the lexer EPUB inspection
already uses so `url()` in a comment is not a false warning, and share one
budget type with EPUB. Anyone with saved web pages benefits. Risk: a new
parser, bounded by part, depth and byte limits and fuzzed by 224 budget cases.
Admission on a synthetic corpus rose from 0 to 8 of 8 valid archives in each
of three extensions.

### Series 3: search and provenance precision

**Lane scores, floor and actual mode (#3, #12).** Search gave one fused score,
so a caller could not tell a strong hit from a nearest neighbor, and a request
for hybrid search could silently run keyword-only. Each hit now carries
`lexical_score` and `semantic_score`, the response states the requested and
actual mode with the reason for any degradation, and `min_similarity` drops
vector candidates below a floor. One validator and one degradation derivation
replace four and two copies. Risk: new response fields and a protocol bump; a
floor is opt-in. With a floor of 0.15 on a synthetic vault, absent-topic
queries returning nothing went from 0 to all, for a recall cost of 0.04.

**Origin bound to the version (#16, #25).** Recording where a file came from
took two calls, so a crash or a retry could leave a version without its origin.
An upload or replacement can now carry the origin, written in the same
transaction as the version it describes, and a receipt lookup returns the exact
versions with an `active` flag. The guide uses a neutral `example.receipt/v1`
and documents superseding revisions. Anyone tracking provenance benefits. Risk:
the write path and one new index (plus a PostgreSQL migration). Versions bound
to their origin went from none to all; rejected writes leaving a version
without the fact went from 8 to 0.

**Retained-version fences (#17).** A search fence or rendition read named a
version that had since been replaced and failed as stale, even though the
retained bytes were still there. Fences and reads now reach retained versions of
a live file. Anyone who cites an exact version benefits. Risk: fence semantics.
Semantic search still reads current versions only. Failed reads and starts
dropped from 12 to 0 per operation.

**Section anchors and fail-closed citations (#22, #23, #24).** Retained text
could be quoted but not cited by section. Docbank now names each heading
section with a stable anchor, heading path, line span and content hash
(`docbank-section-anchor/v1`), reads a section back by anchor, and refuses a
saved citation whose text changed (`section_stale`) or is gone
(`section_missing`). It also stops treating the retained frontmatter as a
heading. Anyone who cites or re-reads documents benefits. Risk: a new, versioned
grammar. Changed or missing sections failing closed went from 35.9% to 100%,
and 25 wrong-section reads to 0.

### Series 2b: local-text routing (needs 1, 2a and 3)

**One local profile for every local format (#14, #15, #8, #21).** Only plain
text was indexed by the built-in `local-text` profile. It now routes PDF,
email, web archive, EPUB and (with `[office_pdf]`) Office files to the readers
above, still with no hosted provider and no consent grant. Search results and
rendition windows list `warnings` so a client can weigh converted or OCR text.
Follow-ups keep an approved vault's consent across the profile change, replay
an interrupted job, scope warnings to the cited build, share one PDF page reader
(a memory or time limit is now retryable), and build the Office runtime once.
Anyone with mixed local files benefits. Risk: consent handling and a larger
surface. On 21 synthetic files, admitted rose from 6 to 21, searchable from 6 to
15 and correct warnings from 3 to 15; after an upgrade, semantic search stays
on.

### Series 4: deployment controls

**Intake and MCP limits (#2, #10, #26).** An application that qualifies
documents itself wants docbank to take content only through the HTTP API and to
show agents a short list of MCP tools. `[intake] api_only = true` refuses every
built-in intake path with `403 intake_disabled`; `[mcp] tools` lists the tools
offered (unset keeps all, empty offers none). The two settings are independent,
`GET /api/v1/restrictions` reports them, and `daemon status` reads them over one
connection. Any operator who wants a smaller surface benefits. Risk: a new
config table and a protocol bump; defaults change nothing. In the eval the
default mode is identical and a limited daemon lists three tools.
