# Fork ledger

This file belongs to `biggestbinary/docbank` only. It is never part of a patch
for `kenn-io/docbank`, and neither are `scripts/fork-evals/`, the `eval` target
in `Makefile`, the `docbank_eval` entries in `.golangci.yml`, or the "Fork
evals" section of `docs/internal/development.md`.

It answers three questions:

1. What public surface do clients of this fork rely on? ([Client contract](#client-contract))
2. What changed in every fork PR, and why? ([Strict changelog](#strict-changelog))
3. How are the upstream-bound changes grouped, and what does each patch do?
   ([Curated series](#curated-series) and [Patch notes](#patch-notes))

**Strict changelog rule:** Every fork PR or upstream sync on `biggestbinary/docbank`
must add or update its row in [Strict changelog](#strict-changelog) in the same PR.
Name the PR by number, never "this PR". Its squash commit does not exist yet, so
write `#N` alone; the next PR adds the commit.
Record a concise list of concrete items changed, and always include **Why** unless
the change is purely a performance gain or stability/security hardening.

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
| Daemon protocol revision (`internal/daemonconn/runtime.go`) | `150` | `143` |
| Storage schema version (`internal/store/store.go`) | `51` | `51` |
| Auth | `X-Api-Key: <key>` or `Authorization: Bearer <key>`; the daemon always enforces a key | same |
| Liveness | `/health`; `/api/ping` for `version` during an upgrade (see "API stability for consumers" in `docs/internal/development.md`) | same |

Raise the protocol revision whenever an older running daemon could misread a new
request. #26 landed `148`, #27 `149` and #28 `150` on fork `main`. A PR that
merges out of order renumbers. Revisions in the upstream-candidate series are independent of the
fork's numbers (see [Curated series](#curated-series)).

### Endpoints and headers

| Area | Route | Notes |
| --- | --- | --- |
| Upload with origin | `POST /api/v1/uploads` | Query `parent_path` or `parent_id`, `name`. Headers `X-Docbank-Blob-Hash`, `X-Docbank-Blob-Size`, `X-Docbank-Provenance` (JSON origin: `source_kind`, `source_description`, `original_path`, optional `supersedes`), `X-Docbank-URL-Fetch` (refused when `[intake] api_only`). Guide: `docs/usage/upload-provenance.md`. |
| New revision | `PUT /api/v1/nodes/{id}/content` | Revision-conditional; the same origin header may name an earlier receipt in `supersedes` to retire it. Without `supersedes`, nothing is retired. |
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

Fork PR checks run the fork's own `.github/workflows/ci.yml`, called from
`.github/workflows/ci-pr.yml`. Until #65 they called upstream's
`ci.yml@main`, so a PR could fail when upstream's workflow moved ahead of the
fork's tree. Keep the local path when an upstream sync touches `ci-pr.yml`.
Triage a red PR against fork `main` before changing code: check out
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
| macOS tests | Job conclusion `cancelled` with no step run and no runner assigned (`runner_name` empty; 21:47 to 22:18); no test failure was reported. On 2026-12-24 eight of nine finished `ci.yml` runs on `main` were cancelled 5 to 20 minutes after creation with no runner; one run (51629052997) got a runner and passed. The job asks for the hosted `macos-26` label and the fork has no self-hosted runners, so the wait is GitHub's macOS runner capacity for the fork, not a repository setting. Left as known; rerun the job. | infrastructure |

The upstream-candidate series carry fixes for their own lint findings. The
r2 series 2a (`7caa3fcf`) and 2b (`638dad17`) carry the Office pin
(`t.TempDir()`) and `testSource` lint fixes (kata `8970`); series 3 carries the
golden-file `eol=lf` fix. Windows and lint runs on those tips are recorded in
kata `8970`.

## Strict changelog

Authoritative chronological ledger of every change on `biggestbinary/docbank` relative to `kenn-io/docbank`.

- **Items changed**: concise list of packages, endpoints, config keys, or migrations touched.
- **Why**: required for every feature, API/config/schema change, refactor, docs/eval change, or sync; omitted (`—`) only when the change is purely a performance gain or stability/security hardening.

| PR (commit) | Kind | Items changed | Why | Series / status |
| --- | --- | --- | --- | --- |
| #1 (`7df2d8e0`) | stability | `internal/daemonconn`: write daemon runtime record `0600` in `0700` vault dir (the `0600` write was replaced in #53). | — (stability / security hardening) | upstream (1) |
| #2 (`95beeb53`) | feature | `internal/config`, `internal/api`, `internal/mcp`, `cmd/docbank`: add `substrate` mode disabling built-in intake and limiting MCP tools (`GET /api/v1/substrate`). | Run docbank as an API-only content substrate with a minimal MCP surface for qualifying callers (superseded by #26). | redesign first, done by #26 (4) |
| #3 (`9ed649b2`) | feature | `internal/retrieval`, `internal/api`, `internal/mcp`: expose `lexical_score`, `semantic_score`, `min_similarity`, `requested_mode`, `actual_mode`, `degradations`. | Let callers distinguish strong matches from nearest-neighbor noise and detect degraded search modes. | upstream (3) |
| #4 (`ba54e070`) | test | `scripts/fork-evals` (`search-floor`): synthetic before/after search-floor evaluation harness. | Quantify absent-topic precision vs. recall tradeoff for #3 without polluting upstream tests. | fork-only |
| #5 (`bc27594e`) | stability | `document/pdftext`: per-page embedded-text-else-OCR fallback, per-page OCR retry, and failed-page placeholders. | — (stability hardening) | upstream (1) |
| #6 (`3f3748a1`) | feature | `document/renderpdf`, `internal/config`, `cmd/docbank`: opt-in `[office_pdf]` hash-pinned sandboxed LibreOffice renditions for legacy Office, OpenDocument, RTF, and Visio. | Index legacy Office/ODF/RTF/Visio formats locally without hosted providers. | upstream (2a) |
| #7 (`ee45b43b`) | feature | `document/mhtml`, `document/internal/mhtmlparse`, `document/media`: byte-detect `.mhtml`/`.mht` and Confluence `.doc` MIME archives; extract local Markdown and drop active content. | Index saved web pages and Confluence Word exports locally without external network fetches. | upstream (2a, with #9, #11, #20) |
| #8 (`28ad4999`) | stability | `document/renderpdf`, `document/pdftext`: share PDF page reader; classify page-read RSS/deadline hits as retryable `capacity` instead of permanent `policy_rejected`. | — (stability hardening) | upstream (2b; depends on #6) |
| #9 (`c897eced`) | stability | `document/internal/cssrefs`, `document/mhtml`: lexer-based CSS reference scan ignoring `url()` inside CSS comments. | — (stability hardening) | upstream (2a) |
| #10 (`780f4e63`) | perf | `cmd/docbank`, `internal/mcp`: reuse one connection for `daemon status`; deduplicate MCP allowlist validation. | — (performance) | redesign first, folded into series 4 |
| #11 (`856de854`) | refactor | `document`, `document/mhtml`, `document/epub`: add catalog `local_only` flag; share EPUB/MHTML archive budget type; a 224-case EPUB/MHTML rendition-budget equivalence eval stays fork-only in `scripts/fork-evals/mhtml`. | Eliminate duplicated archive budget structs and keep format admission metadata in the catalog. | upstream (2a) |
| #12 (`2b0b5811`) | refactor | `internal/retrieval`, `internal/api`: unify `min_similarity` validation and search degradation derivation; always project name score. | Remove 4 duplicate validators and fix `semantic_index_building` reporting on media-source hybrid searches. | upstream (3, with #3) |
| #13 (`ee89eaea`) | test | `scripts/fork-evals/`, `Makefile` (`eval`), `.golangci.yml`, `docs/internal/development.md`: isolate all fork evals behind `docbank_eval` build tag. | Keep `make test` fast and keep fork-only evaluation harnesses cleanly separable from upstream patches. | fork-only |
| #14 (`9d8dbd80`) | feature | `internal/processing`, `document/localtext`, `internal/retrieval`: route built-in `local-text` profile across PDF, email, web archive, EPUB, and Office; surface rendition `warnings`. | Index all local document formats under one zero-consent local profile while flagging OCR/converted text to callers. | upstream (2b) |
| #15 (`b8397769`) | stability | `internal/processing`, `document/localtext`: preserve vault consent across `local-text` profile identity upgrade; scope search warnings to cited rendition builds. | — (stability hardening) | upstream (2b) |
| #16 (`f16b6ec1`) | feature | `internal/store`, `internal/api`, `db/postgres/migrations`: write `X-Docbank-Provenance` origin atomically with version creation; add `GET /api/v1/provenance/versions` receipt lookup and index. | Prevent crash/retry gaps between upload and provenance recording, and resolve active/superseded versions by receipt. | upstream (3; guide made neutral by #25) |
| #17 (`f0b1fb82`) | feature | `internal/processing`, `internal/retrieval`, `internal/api`: allow source fences (`source-fences/resolve`) and rendition reads to target retained non-current versions of live nodes. | Let callers read, cite, and search exact historical versions even after a file is updated. | upstream (3) |
| #18 (`e0b2972e`) | stability | `scripts/fork-evals` (`local-text-upgrade`), `internal/processing`: replay interrupted `local-text` jobs and regression-test consent carry-over + warning scoping. | — (stability hardening) | fork-only (eval) / upstream (2b fixes) |
| #19 (`170c54ed`) | refactor | `document/pdftext`: narrow local OCR interface to two methods and add single-attempt option. | Shrink internal OCR test/provider surface ahead of upstreaming #5 while keeping identical retry counts. | upstream (1, folded into #5) |
| #20 (`e79fdf03`) | stability | `document/internal/mhtmlparse`, `document/mhtml`: decode HTML part charset in one shared path across preflight inspection and rendering. | — (stability hardening) | upstream (2a) |
| #21 (`93eeaa2e`) | refactor | `document/renderpdf`, `cmd/docbank`: construct Office runtime once at daemon startup; delete package-global runtime map and unused status API. | Remove mutable global state and dead API surface before upstreaming #6/#14. | upstream (2b) |
| #22 (`c24d02e9`) | feature | `internal/processing`, `document`, `internal/api`, `internal/mcp`: add `docbank-section-anchor/v1` heading-path anchors, line spans, content SHA-256, and `/api/v1/text-citations/{outline,resolve,section}`. | Give agents stable section-level citations and outlines over retained document text. | upstream (3) |
| #23 (`05ecb992`) | stability | `document`, `internal/processing`: add `page-<n>` anchors, Setext-safe heading trim, section unit cap, and frontmatter envelope exclusion. | — (stability hardening) | upstream (3, folded into #22) |
| #24 (`59513c08`) | stability | `internal/processing`, `internal/api`, `internal/mcp`: enforce `expected_content_sha256` on `/text-citations/section`, failing closed with `section_stale` (409) or `section_missing` (404). | — (stability hardening) | upstream (3) |
| #25 (`827cb938`) | docs/test | `docs/usage/upload-provenance.md`, `internal/api`: replace product-specific examples with neutral `example.receipt/v1` and add superseding-revision lookup test. | Keep provenance docs and tests consumer-neutral so Series 3 can be upstreamed cleanly. | upstream (3, folded in) |
| #26 (`7087382c`) | refactor | `internal/config`, `internal/api`, `internal/mcp`, `cmd/docbank`: replace `[substrate]` + `/api/v1/substrate` with independent `[intake] api_only`, `[mcp] tools`, and `GET /api/v1/restrictions` (protocol `148`). | Decouple API-only intake from MCP tool filtering so operators can enable either control independently. | upstream (4, with #2 and #10 squashed) |
| #27 (`d035b72a`) | feature | `internal/retrieval`, `internal/processing`, `internal/api`: return section locators on search hits and add `granularity: "section"` ranking (protocol `149`). | Rank and cite matching document sections directly from search without a second outline pass. | hold (open; unreviewed) |
| #28 (`57b2f3cb`) | feature | `internal/api`, `internal/retrieval`, `internal/processing`: raise exact-version search fence limit from `4,096` to `65,536` versions (protocol `150`). | Support single-query search across large qualified corpora (e.g., 27k+ pinned versions) without sharding requests. | hold (open; unreviewed) |
| #29 (`32136461`) | docs/test | `FORK.md`, `scripts/fork-evals/`: add fork ledger, record `upstream-candidate/*` series, gate `local-text` eval behind `docbank_eval`, and fix 3 stale tests. | Track fork client contract, patch boundaries, and upstream readiness in one fork-only ledger. | fork-only |
| #30 (`47fc3f8a`) | upstream-sync | Merge `kenn-io/docbank:main` (`b114747e`, `v0.21.0`, SQLite schema `v51`); renumber fork PG migration `000008` → `000009_ingest_source_lookup` with v51 schema contract. | Stay current with upstream `v0.21.0` / Kit stores and resolve PostgreSQL migration `000008` collision (`vector_store_index`). | sync |
| #31 (`76660db6`) | refactor | `document/{mhtml,pdftext,renderpdf,localtext,media}`, `document/internal/{mhtmlparse,cssrefs}`, `internal/processing`, `internal/store`, `cmd/docbank`: extract `RenditionSourceLimiter`, `mhtmlparse` MIME helpers, `htmlMarkdownCursor`, `earlierLocalTextBuilder`, and single-purpose helpers across 21 fork-touched files. | Eliminate duplicate MIME/limit/config code, long methods, and mutable closure state in fork-owned code prior to cherry-picking upstream series. | upstream (folds into 1, 2a, 2b, 3) |
| #32 (`9d8b2d4b`) | stability | `.gitattributes`, `.github/workflows/render-pdf*.yml`, `scripts/render-pdf-owner-proof.sh`, `frontend/src/uploadMediaType.*`, fork Go/eval lint & Windows path fixes: clear all 66 `golangci-lint` findings, fix MHTML media-type test, pin LF on golden files, and build `render-pdf` image in CI without touching upstream registry. | — (stability / CI hardening) | upstream (lint/test fixes) + fork-only (CI/eval) |
| #33 (`d7c29ff0`) | docs | `FORK.md`: replace prose patch table with strict changelog (`#1`–`#33`), update schema version to `51`, and require `Why` on all non-perf/non-stability entries. | Maintain a strict, low-noise audit trail of fork changes and rationale for future `kenn-io/docbank` cherry-picks. | fork-only |
| #34 (`51f62782`) | docs | `FORK.md`: describe landed changes (#30 to #33) separately from the candidate series; point at `upstream-candidate-r2/*` rebuilt on `b114747e`; record series validation, protocol `144`/`145` split and owner-review checklist (kata `8vam`). | Keep the cherry-pick plan current after the upstream sync and resolve the series 3/4 protocol collision. | fork-only |
| #35 (`10259053`) | stability | `document/renderpdf` tests: drop the constant `mediaType` parameter from `testSource` (`unparam` on the Windows and macOS lint passes); office-format cases use `testSourceWithMediaType`. | — (stability / CI hardening) | upstream (lint/test fix) |
| #36 (`f35b924f`) | refactor | `document` (`IndexMarkdownSections`, `MarkdownSections.Innermost`), `document/rendition_locators.go`, `internal/processing/text_sections.go`: one heading-stack closure, anchor, trimmed line span and content hash shared by search-hit section locators and the retained-text outline. Byte, rune and envelope-offset counting stay with each caller; no wire or API shape changes. | Two copies of the same section rules could drift, so a search locator might stop reading back through the outline. | fork-only (hold) |
| #42 (`9baedefd`) | upstream-sync | Merge `kenn-io/docbank:main` (`0d45351e`): llama.cpp image OCR client sharing a `glmocr` transport, amd64 GLM-OCR, photo search by meaning. Resolutions: fork bounds, `SingleAttempt` and loopback `LocalOnly` move into the shared `glmocr` transport; upstream's photo-text consent gate runs before fork earlier-identity consent inheritance; `daemon status` reads photo setup through the fork's single proven connection. | Stay current with upstream and clear the series 1 conflict in `document/glmocr/client.go` before the r3 candidate rebuild (kata `j8dj`). | fork-only (sync) |
| #43 (`b2e8f76c`) | feature | `document/layout` (engine interface and `layout.local-v1` provider at `local_process`), `document/docling` (`LayoutEngine` for a Docling Serve on loopback), `document/providerhttp.NewLoopbackClient` (shared with `glmocr`), `[local_layout]` config, built-in `local-layout` profile with local consent, text qualification for pdf, png and jpeg; guide `docs/usage/local-layout.md`. | Scanned PDFs, tables and images need layout, table structure and OCR without leaving the host; the daemon reuses an already-running Docling Serve and never starts one (kata `act4`). | hold |
| #44 (`4860366a`) | refactor | Maintainability audit (kata `pxgy`) fixes for series 1, 2a and 3. `internal/daemonconn`, `document/renderpdf`: file I/O takes the caller context (`WriteRecord`, `DiscoverRuntime`); unexport `supportedFormats`, `detectedFormat`, `validateRuntime` and drop the `WarningConvertedFormat` re-export. `document/pdftext`: OCR receipt `Requests` reports what the processor measured and `OutputBytes` includes failed-page placeholders. `internal/store`: `ReplaceContentWithOrigin` and `ReplaceContentWithReceipt` share one admission and transaction path. Tests: drop the GLM-OCR endpoint loop from `pdftext`, the CSS matrix repeat from `mhtml` and error-prose asserts from `retrieval`. `FORK.md`: series 1 and 2a patch notes and the client contract table (protocol `150`, optional `supersedes`). | Keep the code upstream would own consistent with the context-first I/O rule, shrink exported surface with no caller, keep each validation tested in its owning package, and make the ledger match the code. | upstream (1, 2a, 3) |
| #47 (`ad9f7bcb`) | refactor | Audit round 2 (kata `pxgy`, owner usage rule). `internal/daemonconn`, docs: drop the Windows DACL claims (Linux only) and name the kit gap and kata `bmab` on `WriteRecord`. `document/pdftext`: `pageSource` uses a random per-call version label instead of a UUID built from the digest. Tests removed or trimmed to outcomes (the supersession and API-only route checks that guard distinct behavior stay) in `pdftext`, `mhtmlparse`, `mhtml`, `renderpdf`, `cmd/docbank`, `internal/api`, `internal/retrieval`, `internal/processing` and `internal/store`. | The runtime record is Linux-only in our deployment; a made-up UUID looked like a stored version identity; tests that pin text, counts or duplicate another package's checks hide real regressions. | upstream (1, 2a, 3, 4) |
| #49 (`9d11d45b`) | stability | `document/internal/mhtmlparse`: CSS that does not lex counts as an external reference, so the warning is kept (fail closed); one comment on why undecodable bytes are not charged. `document` (`section_anchors.go`, `golden-v1/link-and-emphasis`): heading titles keep a link label when the URL holds parentheses and drop `_` emphasis. Landed on `main` only; the r3 rebuild carries it (kata `j8dj`). | Malformed CSS could hide a real external reference; a `(` in a link URL cut the anchor text. Both are edge cases (none in a Falcon corpus scan), kept small. | upstream (2a, 2b2, 3) |
| #50 (`40b07c69`) | feature | `document/ooxml` (new): bounded standard-library readers for DOCX (Markdown, degraded provenance), XLSX (one sheet unit per sheet, cached values only) and PPTX (one slide unit per slide). `document/localtext`: routes those three formats to it ahead of the LibreOffice reader (policy `localtext/v2`; `Profile.BeforeNativeOffice` rebuilds the earlier identity). `internal/config`: `EarlierLocalTextConfigs` adds the two earlier composites so consent carries over. `internal/canonical`: text qualifications for docx, xlsx, pptx and the changed fingerprints. `scripts/fork-evals/office-text`, `docs/usage/office-text.md`. `Makefile`: `custom-gcl` target, fastgcl pin and `LINT_GOOS`, copied from upstream because CI runs upstream `ci.yml@main`, whose lint job calls them. No schema, protocol or retrieval change. | A default install refused DOCX, XLSX and PPTX because the only reader needed a pinned, sandboxed LibreOffice, and with it sheet names and slide numbers were lost (kata `ws9s`, `mkbj`). A dependency-free reader serves every user and costs no maintained runtime. | upstream candidate (2b); not submitted |
| #51 (`590b2e4b`) | perf | `internal/store` (`search.go`): SQLite keyword search over renditions streams matches in rank order and stops at the page, reading only the group of equal-rank matches that holds the page boundary and ordering it by name as before. Before, `ORDER BY rank,name,id,...` sorted every match of the query. `search_common_term_benchmark_test.go`: synthetic common-term benchmark and a tie-order test. No schema, protocol or result change. | A search for a word found in most documents spent its time sorting every match, so latency tracked the match count rather than the page (kata `asc6`, `mkbj`). | upstream candidate; not submitted |
| #52 (`bc2fa1f5`) | feature | `document/media` (`InspectionPolicy.NativeOffice`), `document/ooxml`, `document/localtext`, `document` (`HyperlinkTargetsDroppedWarning`): a DOCX, XLSX or PPTX whose only external relationships are exact hyperlink relationships is admitted. The reader drops the target, keeps the anchor text, never fetches, and records `hyperlink_targets_dropped.N`; any other external relationship still refuses the file. Policies `ooxml/v2`, `localtext/v3`; `BeforeHyperlinkDrop` rebuilds the #50 identity and `internal/config` carries its consent forward. | Real Office files nearly always carry hyperlinks, and #50 refused all of them as `external_reference` (kata `ws9s`, owner decision 2026-12-24). | upstream candidate (2b); not submitted |
| #53 (`a883cebd`) | refactor | `internal/daemonconn`, `cmd/docbank`, `docs/configuration.md`, `docs/internal/daemon-api-design.md`, `scripts/fork-evals`: delete `daemonconn.WriteRecord` and its tests. The daemon makes the vault root a private `0700` directory (`safefileio.EnsurePrivateDirShallow`) and calls Kit's `RuntimeStore.Write` again; `TestDaemonRuntimeRecordLivesInPrivateVaultFolder` proves the folder is private and the record keeps its path and schema. The `runtime-perms` eval and its `NoAPIKey` option are removed. The record file is `0644` inside the private folder until Kit ships a private write. | Upstream closed its copy of the wrapper; the private folder already keeps other users out, and the fork carried about 90 lines of Kit's store logic for defense in depth (kata `bmab`, owner decision 2026-12-24). | fork-only until Kit offers a private write |
| #54 (`7f5a857a`) | feature | `document` (`unheaded_parts.go`, `IndexMarkdownSections`, `BuildRenditionV1`), `internal/processing` (`text_sections.go`), `internal/daemonconn`: a retained document with no headings and more than 16,000 bytes is cut into `part-N` sections (at a unit separator, else a blank line, a line break, or a character boundary), in the text outline, in the rendition units and lexical segments, and in search locators; `read_text_section` reads a part by anchor. `scripts/fork-evals/unheaded-sections` measures it. Semantic chunks of such a document stay unplaced. No policy or contract version change: existing renditions keep one section until processed again. | A long text, JSON or PDF file with no headings was one section: a hit could not say where it matched and a citation named the whole file (kata `nv1a`, hfnp finding: 1,017 text, 124 JSON and 83 PDF documents on the owner vault). | upstream candidate (3); not submitted |
| #55 (`24486559`) | upstream-sync | Merge `kenn-io/docbank:main` (`943f9f1e`, 144 commits). Resolutions: PostgreSQL migration `000009_ingest_source_lookup` → `000012` (upstream took `000009`–`000011`) with a schema-53 contract, and the fork upgrade test covers fork schemas 50 and 51; `document/internal/pdfpage` reads pages through upstream's leased `ReadPDFTextPages`; daemon protocol `151`; `kit` pinned to upstream's version; package-size ceilings for `cmd/docbank`, `internal/processing` and `internal/store` set just above their merged size. Removed as redundant: fork per-page PDF OCR in `document/pdftext` (`ocr.go`, `OCRProfile`, `localtext.Profile.PDFOCR`), `pagerender.RenderPages`, `ocr.LocalProcessor`, `glmocr.SingleAttempt`/`LocalOnly`/`PolicyFingerprint`, the `pdf-ocr` eval and its docs section. Kept: `providerhttp.NewLoopbackClient` (used by `docling` and `[local_layout]`). `localtext.Profile.Earlier` (`BeforeNativeOffice`, `BeforeHyperlinkDrop`, `BeforeEPUBv4`) replaces the `BeforeNativeOffice` and `BeforeHyperlinkDrop` flags, so consent given under the fork's epub/v3 composite carries over to the epub/v4 one. Retained-version fence test: plain-text extraction no longer makes retained versions searchable upstream. | Stay current with upstream. Upstream #1958 serves scanned PDFs through the image reader, which the daemon wires up; the fork OCR path had no caller. Without the new earlier identity, upgraded vaults would lose `local-text` consent because upstream's EPUB change altered the composite fingerprint. | fork-only (sync) |
| #56 (`551d57ac`) | refactor | `internal/store`, `internal/processing`, `internal/daemonconn`, `cmd/docbank`: revert the shared source-fence ID helper of #39 (`internal/canonical` `CheckUUIDv4Set`, `SortedUUIDv4Set`, `IsDuplicateID`). `internal/mcp`, `internal/store`, `docs/usage/retained-version-fences.md`: `get_document` again reads the current version, document summaries again resolve current versions, and the MCP and `as_of` retained-version paths of #17 are gone; the fence, search, coverage, rendition-select, text-read and processing paths and the one-version-per-node rule stay. `scripts/fork-evals/large-fence`, `scripts/fork-evals/retained-version`, `BenchmarkLargeFenceLanes` and `BenchmarkProcessingServiceSourceFence` deleted with their `RESULTS.md`; the measured numbers are in the series 3 notes below. `docs/internal/development.md`: new rule for when an eval exists. | #39 changed no behavior and added 30 net production lines; the Librarian adapter never calls the MCP, `as_of` or document-summary paths; the evals answered decisions that are made (owner decision 2026-12-24, kata `hc93`). | #17 and #28 stay upstream candidates; #39 never goes (series 3) |
| #57 (`fb944486`) | stability | `frontend/src/uploadMediaType.test.ts`: drop the `notes.txt` Latin-1 expectation of `application/octet-stream` from the MHTML 8-bit case; the `.mhtml`/`.MHT` and binary-signature expectations stay. | Upstream's `detectMediaType` (#55) types non-UTF-8 text in a `.txt` file as `text/plain`; the fork's `.mhtml` rule is unchanged and still tested, and the dropped line asserted behavior the fork does not own. CI also needs the `v0.21.0` and `v0.22.0` tags that the fork lacked (pushed to `origin`, no file change). | fork-only |
| #58 (`9dd6527d`) | docs | `FORK.md`: record that series 2a was split into two local branches on `upstream/main` `0021aa88`: `feat/2a-web` (web archives; pushed to `origin`, the `kenn-io/docbank` PR could not be opened from this account, so the branch and PR text are in kata `j8dj`) and `feat/2a-office` (stacked on web, held until the_librarian has a Docbank daemon test that claims and extracts Office formats). Series 3 waits on kata `hc93`. Office hyperlinks are left to upstream `kenn-io/docbank#2341`. | Keep the ledger true about what has gone upstream and what is held. | fork-only |
| #59 (`88e8ded5`) | feature | `document/media` (`inspect.go`): with `InspectionPolicy.NativeOffice`, a DOCX, XLSX or PPTX is no longer refused as `external_reference` for attributes that only name a vocabulary: `a:graphicData@uri`, `ds:schemaRef@uri`, the namespace and schema-location attributes of an XSD `schema`/`import` in a `customXml/` part, and an internal `ppaction://hlinksldjump` or `hlinkshowjump?jump=` click action. Each is matched on element namespace and name. Real resources stay refused. No reader, policy version or fingerprint change, so no consent carry-forward. | A live-vault sample refused 8/40 DOCX, 10/40 XLSX and 26/40 PPTX as `external_reference`, mostly for chart and picture frames (kata `grer`, `xvg3`). Hyperlinks stay with upstream #2341 and fork #52. | upstream candidate (2b); not submitted |
| #60 (`07ae4f1c`) | perf | `internal/store` (`search.go`, `search_validity.go`, `store.go`): a search with a large explicit fence no longer pays for it on every request. The check that a fence names each file once is remembered per store (keyed by a digest of the sorted IDs; at most 8 fences), and `SearchResultValidity` stops indexing the whole fence before it looks at the handful of result nodes (`+cv.version_id`, SQLite only). `internal/processing/search_fence_benchmark_test.go`: synthetic 27,466-version fenced search and coverage benchmark (`go test -tags fts5 ./internal/processing -run '^$' -bench FencedLexicalSearch`); `internal/store/search_fence_check_test.go`: a fence naming two versions of one file stays refused. No schema, protocol or result change. | A fenced keyword search took about 200 ms p50 / 330 ms p95 on a 27k fence in the benchmark; about 130 ms of that was the fence being re-checked and re-indexed (kata `810n`, `xvg3`). It now takes about 32 ms / 43 ms. | upstream (3c), only together with #17; not a standalone candidate |
| #62 (`6a618dfb`) | docs | `FORK.md`: #60 goes upstream only with the retained-version fences of #17 (series 3c), not on its own; the measurements are in the series 3 notes. | Upstream does not have the slowdown that #60 fixes; #17 introduces it (kata `810n`, `tk8k`). | fork-only |
| #63 (`550e164e`) | docs | `FORK.md`: `feat/3c-retained-version-fences` is now `79f6123e` and contains both halves of #60; 3c is ready again. Rows and notes that said "this PR" now name the commit or PR. | Keep the ledger true about what each branch holds (kata `tk8k`). | fork-only |
| #64 (`75800d87`) | perf | `internal/store` (`vector_index.go`): the vector index coverage check and expected row counts look up each stamp by its full key (`+d.set_key`). Kit declares `doc_key` without a type, so SQLite could not use that part of the index and read every stamp for every document. A refresh of a synthetic 15,000-document index falls from 10.7 s to 0.32 s; the check ran twice per refresh while holding the only SQLite writer. No schema, protocol or result change. | — (performance) | upstream candidate, not in a series yet |
| #65 | ci | `.github/workflows/ci-pr.yml`: PR checks call the fork's own `ci.yml` instead of `kenn-io/docbank`'s `ci.yml@main`. `FORK.md`: the CI section says so. | Upstream's workflow began to test `./internal/processingstore`, which the fork does not have yet, so the `FORK.md`-only #63 failed "PostgreSQL 18 without pgvector" (kata `nrh0`). | fork-only |
| #66 | perf | `internal/processing` (`service.go`, `local_text.go`, `rendition_worker.go`, `vector_worker.go`): the local-text lane gives up on a document whose rendition job waits to retry (`ErrRenditionRetryPending`) instead of polling it, so the next document runs; the job stays queued and the document stays a target. A retry is logged with its stage, attempt and cause (provider text only for the in-process readers). Overlapping requests to refresh one vector space share builds (one build per batch), and a build lost to another worker no longer fails a document whose embeddings are saved. `internal/store` (`vector_index.go`): the membership listing of a space is kept (up to 4 spaces) until its `vector_membership_epochs` revision changes, and `CaptureVectorIndexSource` reads in a read transaction, off the writer. `cmd/docbank`: the processing service gets the daemon logger. `.golangci.yml`: `internal/processing` ceiling `84000` to `84500`. | Before, one document whose reader kept failing with `transient` held the lane, and every requested document rebuilt the vector index (kata `525q`). Items 4 and 5 of that task (priority order, stuck-lane status) are separate PRs. | hold |
| #67 | fix | `document/media` (`inspect.go`), `document` (`rendition_markdown.go`): a text or XML file made only of tags, comments or white space is ineligible with reason `no_readable_text`. The check uses the same sanitizer as the rendition build. No policy version, fingerprint, schema or protocol change, so no re-index. | Before, each such file started a job that always failed with "evidence produced no readable text" (kata `dcyp`). | upstream candidate, not in a series yet |
| #68 | perf | `internal/store` (`search.go`): publishing a file's text no longer walks every current rendition head inside the write transaction. A lexical generation that extends the current head shares every build that head covers, so only builds after the new cutoff are checked, by index. Any other generation still gets the full check. No schema, protocol or result change. Also `internal/api`: the failed-processing test uses a provider that fails, because after #67 a blank file no longer starts a job. | Before, each published file cost one pass over all heads, so indexing slowed as the vault grew: about 14 files a minute with 136,000 heads, about 95 with this change (kata `525q`). | upstream candidate, not in a series yet |
| #69 | fix | `internal/processing` (`service.go`): when inspection retypes an eligible `.doc` file to a web archive, planning inspects again under that type, so the plan matches what the worker runs. Other formats are unchanged. No schema, policy or protocol change. | Before, such a file failed on every pass with "planned rendition execution differs from executable runtime". It never left the target list, so hybrid search stayed off for the whole vault. | upstream candidate, not in a series yet |
| #70 | fix | `document/media` (`inspect.go`): extends #59 to more Office attributes that no reader opens: the workbook save folder (`absPath@url`), alt text, shown link text, filter values, comment links, extension and diagram version URIs, and XSD schemas inside SharePoint's `contentTypeSchema` wrapper. Each is matched on element namespace and name. External templates, workbooks, pictures and data connections stay refused. No reader, policy version or fingerprint change. | A live vault refused 298 Office files as `external_reference`; 267 of them are now read (kata `grer`). | upstream candidate (2b, with #59); not submitted |

Fork-only paths, excluded from every series: `FORK.md`, `scripts/fork-evals/`,
the `eval` target in `Makefile`, the `docbank_eval` lines in `.golangci.yml`
and the "Fork evals" section (plus its two cross-references) in
`docs/internal/development.md`.

## Curated series

Two things are easy to confuse, so keep them apart:

- **Landed on fork `main`.** Every merged entry in the [Strict changelog](#strict-changelog),
  including #30 (merge of `upstream/main` `b114747e`, v0.21.0, storage schema 51;
  fork `main` `47fc3f8a`) and #31 to #33. #27 and #28 have landed too. #31 and #32 are fork cleanups whose code fixes are upstream-bound; #33
  is fork-only. Nothing here has gone to `kenn-io/docbank`.
- **Upstream candidates.** Curated, squashed series on `upstream/main`
  (`b114747e`), the only thing a later cherry-pick would use. They contain no
  fork-only path, consumer product name or real data.

The first generation, `upstream-candidate/*` (built on `33151ac2`, 2026-12-16),
is kept unchanged for history. The current generation is
`upstream-candidate-r2/*`, rebuilt on `b114747e` (2026-12-17) for 8vam. Neither
generation has been sent upstream.

| Branch (`upstream-candidate-r2/`) | Fork PRs | Commits | Size (all files / non-test Go) | Protocol | Needs |
| --- | --- | --- | --- | --- | --- |
| `1-security-resilience` | #1, #5, #19 | 2 | 17 files +1218/-50 / 8 files +505/-48 | 143 | none |
| `2a-office-and-web-archives` | #6, #7, #9, #11, #20 | 4 | 80 files +4303/-385 / 32 files +2236/-264 | 143 | none |
| `3-search-provenance` | #3, #12, #16, #17, #22, #23, #24, #25 | 11 | 137 files +5479/-483 / 54 files +2118/-392 | 144 | none |
| `2b1-office-pdf-stability` | #8, #21 (plus 2a) | 8 (2 new) | 97 files +4514/-491 / 35 files +2297/-298 | 143 | 2a |
| `2b2-local-text-routing` | #14, #15, #18 (plus 2a and 2b1) | 10 (2 new) | 127 files +6445/-604 / 52 files +3429/-403 | 143 | 2a, 2b1 |
| `4-deployment-controls` | #2, #10, #26 | 2 | 25 files +948/-22 / 12 files +343/-18 | 145 | none |

Kata `50gn` split the old `2b-local-text-routing` branch (`638dad17`, 23
commits, needed 1, 2a and 3) into 2b1 and 2b2. Neither needs series 1 or 3.
The old branch is superseded; do not send it.

Protocol revisions: upstream is `143`. Series 2b1 and 2b2 stay on `143`.
Series 3 takes `144` and series 4 takes `145`, so the two no longer collide and merging both gives
`145`. Send them in the order below and re-check the number against
`upstream/main` first; whichever series goes second must renumber if upstream has
moved. The fork's own `148` to `150` are history and never carry over.

Validation on `upstream/main` `b114747e` (2026-12-17, `CGO_ENABLED=0`, because
this host has no SQLite headers for the cgo build):

| Check | Result |
| --- | --- |
| `make lint-ci` | 0 issues on every series, on the merge of 2b and 4, and on `upstream/main` itself. |
| `make test` | Every series, the 2b + 4 merge and unmodified `upstream/main` fail the same 19 tests, all of which need Unix sockets or a sandbox this host's temp path cannot provide (`bind: invalid argument`; `document/internal/providerutil/sandbox`, `document/trafilatura`, `cmd/docbank` daemon lifecycle). That is the baseline, not a series defect. |
| `python3 docs/scripts/check_markdown_sources.py` | Passes on every series. |
| `npm test -- src/uploadMediaType.test.ts` | Passes in series 2a and 2b. |
| 2b1 and 2b2 (Kata `50gn`, 2026-12-21) | `make lint-ci` 0 issues, docs check and `prek` pass on both; `make test` shows only the host baseline failures. The rows above describe the pre-split 2b. |

Reproducible series defects found by this run and fixed in the r2 branches:
series 3 and 2b failed lint on current `main` (`goconst` x6, `recvcheck`) and the
docs check (missing `llms.txt` entry); series 2a and 2b had an unused `nolint`;
series 2a and 2b typed `.mhtml`/`.mht` uploads wrongly in the web app; series 3
had anchor golden files that Windows checkouts rewrite (CRLF); series 2b had a
POSIX-only Office test path; series 3 and 4 both used protocol `144`. Windows
runs themselves have not been done here.

Land them in this order (owner to confirm): 1, 2a, 2b1, 2b2, 3, then 4. Series 3 adds one SQLite index
and one PostgreSQL migration (`000012_ingest_source_lookup`) with its schema
contract file, which also lifts the schema contract test.

How this differs from the starting classification: #8 moved from series 1 to
2b because it needs #6's Office renderer; #19 was folded into #5; #9, #11 and
#20 ship with #7; #12 ships with #3; #22 to #25 ship with the provenance
series because #22 to #24 depend on #1, #3, #14 and #16; and the
"deployment controls" series is the redesigned #26 state, not the original #2.

Dependencies found while building (for reordering): #19 needs #5; #11 needs #6,
#7 and #9; #14 needs #3, #5, #6, #7, #11 and #12; #15 needs #14; #17 sits on
#3 and #12; #22 needs #1, #3, #14 and #16; #23 needs #22; #24 needs #1, #14,
#22 and #23; #10 needs #2; #8 needs #6.

To rebuild a series after upstream moves, rebase the branch onto the new
`upstream/main` (2b1 onto 2a, 2b2 onto 2b1), re-run lint, and update the sizes
above. Kata `pw9w` (fork CI) stays separate from this ledger.

## Owner review

Owner decisions of 2026-12-20, made on the `upstream-candidate-r2/*` branches
at FORK.md `51f62782`. A sub-agent council read each series diff; the owner
approved its findings. Approval of a decision is not approval to submit or
write upstream.

The only consumer product name to keep out of upstream is "Falcon". No series
diff or commit message contains it.

| Series | Kata | Decision | Required before proposal |
| --- | --- | --- | --- |
| 1 | `b5zy` | Useful if it follows docbank's interfaces. Accept with edits. | Point the runtime record at a kit fix instead of the `daemonconn.WriteRecord` copy of kit's `RuntimeStore.Write` (done in #53 by deleting the copy). Replace the made-up version UUID in `pdftext/ocr.go` `pageSource`. Notes corrected below. |
| 2a | `b5zy` | Useful if it follows docbank's interfaces. Accept with edits. | Replace the process-wide `sync.Map` Office runtime registry and test seam in `cmd/docbank/daemon_office.go` with fork `main`'s explicit `officeRuntimeFor`. Notes corrected below. |
| 3 | `b5zy` | Useful. Accept with edits. | Add a small synthetic eval to the PR for each precision claim (lane scores and floor, origin binding, retained-version fences, section citations) that prints the numbers in the notes, or drop the numbers. |
| 2b | `50gn` | Helps every docbank user: upstream `local-text` reads plain text only and has no local email or web-archive path. Split. | Order: 2a; then #21 + #8 (Office and PDF stability); then #14 + #15 + the #18 replay fix together. OCR commit `7f4d6e10e` and the `local-text-upgrade` eval stay fork-only unless a usage audit shows we use them. |
| 4 | `6gjs` | Eligible after small edits. | Upstream sees no key rename: it only gains `[intake] api_only` and `[mcp] tools`. The `[substrate]` rename is fork history. Squash fixup `c532fd406` and fix the `ed51f42b4` message to say protocol 145. |

Owner decisions of 2026-12-21 on the `pxgy` round-1 questions:

- **MHTML budgets (S2a-1):** keep the current behavior. A part that cannot be
  decoded is thrown away unread (`io.Discard`) and is not charged to the part
  or expanded byte budgets, because the 50 MB source limit already bounds the
  work. A scan of 40 Falcon MHTML files (437 parts) found no undecodable part.
- **CSS recovery (S2a-4):** MHTML treats CSS that fails to lex as a possible
  external reference, so `external_references_blocked` is still emitted (fail
  closed). It does not recover partial references. EPUB stays strict. The same
  scan found no CSS lex error in 1,793 blocks.
- **Section anchors (S3-1):** a link destination may hold balanced
  parentheses, and `_` emphasis is removed like `*` (an underscore between two
  letters or numbers stays, as in `snake_case`). The grammar stays
  `docbank-section-anchor/v1` because nothing in production uses it yet.

### PR readiness

An item is ready for the upstream PR only when every column is ✅.
"Used" means our consumers or the live instance call it (cite the evidence).
"Real run" means the collector -> docbank -> librarian end-to-end test
(the_librarian#qkr4) exercised it. Update a row when its state changes.

Status: ✅ done, ⏳ in progress, ❌ not done, — not needed.
Decision: PR (send upstream), Fork (keep on fork only), Remove.

| Series | Item (fork PRs) | Decision | Used (evidence) | Review edits | Tests trimmed | Precision demo | Real run | Ready |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | Private vault folder for the runtime record (#1, #53) | Fork | ✅ live `daemon status` reads it | ✅ `WriteRecord` deleted (#53) | ⏳ pxgy | — | ❌ | ❌ |
| 1 | Windows protected DACL (#1) | Remove | ❌ Linux only | — | — | — | — | — |
| 1 | Per-page PDF text-or-OCR (#5, #19) | Remove | ❌ daemon never set `PDFOCR`; upstream #1958 reads scanned PDF pages with the image reader | ✅ removed in the `943f9f1e` sync | — | — | — | — |
| 2a | Web archives: MHTML, MHT, Confluence Word `.doc` (#7, #9, #11, #20) | PR | ✅ 93 of 100 sampled Confluence `.doc` files are MHTML | ✅ fuzz claim removed; malformed CSS fails closed; undecodable bytes stay uncharged by decision (#49) | ✅ CSS matrix repeat dropped (#44) | — | ❌ | ❌ |
| 2a | Sandboxed Office renditions (#6) | Fork | ❌ `[office_pdf]` not configured; ODF and Visio needed after the_librarian#8v3h | ⏳ explicit `officeRuntimeFor` (pxgy) | ⏳ pxgy | — | — | — |
| 3 | Lane scores, floor, actual mode (#3, #12) | PR | ✅ `docbank_retriever.py` | ✅ | ✅ error-prose asserts dropped (#44) | ❌ eval (pxgy) | ❌ | ❌ |
| 3 | Origin bound to version (#16, #25) | PR | ✅ `docbank_document_store.py`, collector `docbank_publish.py` | ✅ one replacement path (#44) | ⏳ pxgy | ❌ eval (pxgy) | ❌ | ❌ |
| 3 | Retained-version fences (#17) | PR | ✅ `docbank_retriever.py`, `docbank_reads.py` | ✅ MCP and `as_of` paths trimmed (#56) | ⏳ pxgy | — (eval deleted, numbers in the notes) | ❌ | ❌ |
| 3 | Section anchors, fail-closed citations (#22, #23, #24) | PR | ✅ `docbank_reads.py` | ✅ link `(` and `_` emphasis fixed in `v1` (#49) | ⏳ pxgy | ❌ eval (pxgy) | ❌ | ❌ |
| 2b1 | Office runtime once, shared PDF page reader (#21, #8) | PR | ✅ the_librarian `docbank_extractor.py`, owner-scripts `vault-sync.py` | ✅ split (50gn) | ✅ duplicate tests dropped (50gn) | — | ❌ | ❌ |
| 2b2 | Local-text routing, consent carry-over, replay (#14, #15, #18) | PR | ✅ the_librarian `docbank_extractor.py`, `docbank_retriever.py`; collector `email.py` | ✅ split and simplified (50gn) | ✅ duplicate tests dropped (50gn) | ⏳ re-run the eval on 2b2 | ❌ | ❌ |
| 2b2 | Warnings on rendition text windows; `localtext.Profile.PDFOCR` | Remove | ❌ no consumer reads them (`docbank_reads.py`, live config) | ✅ removed from 2b2 (50gn) | — | — | — | — |
| 2b | OCR for pages without text (`7f4d6e10e`), `local-text-upgrade` eval | Remove (OCR); Fork (eval) | ❌ scans go to local Docling (`docbank_extractor.py`); upstream #1958 covers scanned pages | ✅ OCR removed in the `943f9f1e` sync | — | — | — | — |
| 4 | `[intake] api_only`, `GET /api/v1/restrictions` (#2, #10, #26) | PR | ✅ live vault config, `docbank_document_store.py` | ⏳ squash fixup, protocol 145 (pxgy) | ⏳ pxgy | — | ❌ | ❌ |
| 4 | `[mcp] tools` (#26) | PR | ✅ live vault sets `tools = []`: no docbank MCP tools reach agent context | ⏳ with the row above | ⏳ pxgy | — | ❌ | ❌ |
| 4 | Unknown MCP tool name fails startup (#26) | Fork | ❌ never runs with an empty list | — | — | — | — | — |

Still open:

1. Apply the readiness rows above. Fork PR #44 landed the first `pxgy` pass
   for series 1, 2a and 3. Kata `pxgy` continues in a new fork PR with the
   remaining rows and series 4. Kata `50gn` split series 2b into 2b1 and 2b2.
2. Windows and PostgreSQL runs were not done for any series.
3. Landing order 1, 2a, 2b1, 2b2, 3, 4 is confirmed by the owner (2026-12-21).
   Series 3 now lands after 2b2, so it carries no `SearchResult` rebase for
   2b2.
4. The r3 rebuild (Kata `j8dj`) must carry the #49 fixes, which landed on
   fork `main` only: the fail-closed CSS check in `mhtmlparse` (2a and 2b2,
   where the MHTML reader lives) and the heading-title fix in
   `document/section_anchors.go` with its golden file (series 3). The r2
   branches stay unchanged.
5. Series 2a of the r3 rebuild is split (2026-12-24, kata `j8dj`): `feat/2a-web`
   (`origin`, on `upstream/main` `0021aa88`) is first and goes alone; `feat/2a-office`
   is held until an end-to-end Docbank test claims and extracts Office formats.
   `[office_pdf]` is not configured in the live setup, so Office has no use proof yet.
6. Apply #44's `renderpdf` unexports and context threading when 2a is
   refreshed, and derive earlier-consent fingerprints from
   `ProcessingProfileV1` without building a candidate `Service` (50gn proposals).

## Patch notes

One paragraph per patch: the problem, the change, who benefits, the risk. The
numbers are from the PR's eval; the code and the eval are not repeated here.

### Series 1: security and resilience

**Private vault folder for the runtime record (#1, #53).** The daemon's
runtime record holds the API key and shutdown token, and the library that writes
it publishes the file `0644`. The daemon first makes the vault root a `0700`
directory owned by the current user, then calls the library's own write, so
other local users cannot reach the record on a shared host. #1 also forced the
file to `0600` with a copy of the library's write; #53 deleted that copy
(kata `bmab`). Until the library can write a private file the record is `0644`
inside the private folder, so a copy taken out of the vault is readable. Once
the library releases a private write, bump it and the file becomes `0600`. The
`runtime-perms` eval is removed with the code it measured.

**Per-page text-or-OCR for PDFs (#5, #19). Removed from the fork in the
`943f9f1e` sync:** upstream #1958 reads scanned PDF pages with the image
reader, and no fork caller set `PDFOCR`. The note is kept for history.
A PDF with a text layer on some
pages and scans on others either lost the scanned pages or failed the whole
document when one OCR call failed. Each page now uses its embedded text when
readable and falls back to local OCR otherwise, retries a failing page, and
marks a page it cannot read with a placeholder. The OCR interface gains `ocr.LocalProcessor`, with the same retry counts.
Go callers importing mixed PDFs benefit; the daemon adapter does not use OCR. The risk is moderate: more OCR calls on mixed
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
active content, and warns when a page names an external resource a browser
would fetch, without following one. Follow-ups decode each HTML part's character set in one place so
inspection and rendering agree, read CSS with the lexer EPUB inspection
already uses so `url()` in a comment is not a false warning, and share one
budget type with EPUB. Anyone with saved web pages benefits. Risk: a new
parser, bounded by part, depth and byte limits.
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
floor is opt-in. On a synthetic vault, a floor of 0.15 against no floor made every
absent-topic query return nothing, for a recall cost of 0.04.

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
a live file: search, coverage, rendition select, window and text reads, and
processing plans and starts. A fence names at most one version of a file, so
retrieval keeps one result per file. Anyone who cites an exact version benefits.
Risk: fence semantics. Semantic search still reads current versions only. The
MCP `get_document`, `search_documents` and `answer_question` (which resolve
document summaries) read current versions only after #56, as does the `as_of` path
for retained versions, because the Librarian never calls them. Measured on a
synthetic set (12 documents, each replaced by an unreviewed version 2; eval since
deleted): failed reads and starts of version 1 dropped from 156 to 0 across 13
operations, unfenced search never named version 1, and fenced search p50/p95
moved from 0.95/3.1 ms to 1.2/3.3 ms. Unit tests keep retained version 1 served
after version 2 arrives, and two versions of one file refused.

#60 belongs with this change. Upstream joins only the current version of a file,
so SQLite looks that version up directly and a large fence costs little: adding
`+cv.version_id` to unmodified `upstream/main` (`72cfe2a6`) changed neither the
query plan nor the time. #17 adds the once-per-file check and lets the fence
drive the join, which brings the slowdown in. Measured on
`feat/3c-retained-version-fences` (`7f9546d7`) with SQLite, 27,466 synthetic
documents and a fence at the 4,096 cap, alternating the variants in one process:

| Variant | p50 | p95 |
| --- | --- | --- |
| 3c as built | 20 ms | 97 ms |
| Probe the fence per row only | 17 ms | 67 ms |
| Remember accepted fences only | 9 ms | 88 ms |
| Both halves of #60 | 6 ms | 54 ms |

`79f6123e` replaces `7f9546d7` and contains both halves of #60.

**One search fence of up to 65,536 versions (#28).** Search refused a fence
above 4,096 versions, so a caller with about 27,000 qualified versions had to
shard it, and shard-local fused scores cannot be merged. The search fence limit
is now 65,536; coverage, similarity, resolved fences and media selectors keep
4,096. Anyone who searches a large exact corpus benefits. Risk: request size.
Measured on a synthetic vault (9,000 qualified documents, 27,000 in a later run;
eval since deleted): before, one request failed with HTTP 422; after, one request
returned the true top 20 in rank order with no leaked hit. Sharding merged by
`lexical_score` was rank-exact on both binaries; merged by fused score it was not
(recall 13 and 15 of 20, 13 adjacent ties). A populated 65,536-version benchmark
on SQLite took 0.7 s lexical, 4.1 s hybrid and 11.4 s semantic (5.9 s semantic
on PostgreSQL with pgvector); the semantic cost is upstream's vector store, not the
cap. Unit tests keep a fence above 4,096 accepted, one above 65,536 refused, and
the smaller bounds on coverage and similarity.

**Shared source-fence ID validation (#39).** Five callers each sorted and checked
fence IDs; #39 moved the loop into `internal/canonical`. It changed no behavior
and added 30 net production lines, so #56 reverted it. It never goes upstream.

**Section anchors and fail-closed citations (#22, #23, #24).** Retained text
could be quoted but not cited by section. Docbank now names each heading
section with a stable anchor, heading path, line span and content hash
(`docbank-section-anchor/v1`), reads a section back by anchor, and refuses a
saved citation whose text changed (`section_stale`) or is gone
(`section_missing`). It also stops treating the retained frontmatter as a
heading. Anyone who cites or re-reads documents benefits. Risk: a new, versioned
grammar. Changed or missing sections failing closed went from 35.9% to 100%,
and 25 wrong-section reads to 0.

### Series 3 split: r3 branches on `upstream/main` `436782dc` (kata `tk8k`)

Status: ready, waiting for upstream to reopen PRs. Nothing has been sent to
`kenn-io/docbank`. Each branch is one squashed commit on `upstream/main`
`436782dc` (protocol `147`, last PostgreSQL migration `000011`, schema contract
`000053`), pushed to `origin` only. Series 3d (receipt lookup route and its
PostgreSQL migration) is held by the owner and not built.

| Branch | Fork PRs | Commit | Protocol |
| --- | --- | --- | --- |
| `feat/3a-lane-scores` | #3, #12 | `41d7ef93` | 148 |
| `feat/3b-section-anchors` | #22, #23, #24, #49 anchor fixes | `a5240cee` | 148 |
| `feat/3c-retained-version-fences` | #17 after the #56 trim (4,096 fence cap kept; not #28), #60 | `79f6123e` | 148 |

The branches are independent, so each claims the next protocol `148`; no branch
changes the schema or adds a migration. Whichever goes upstream first keeps
`148` and the others renumber (`daemonProtocolVersion` in
`internal/daemonconn/runtime.go`, the protocol sentence in its docs page and the
`ensure_test.go` expectation) and resolve small conflicts in `.golangci.yml`,
`internal/mcp/tools_test.go` and `internal/retrieval/search*.go`. Each branch
raises the `internal/processing` package-size ceiling (3a also `cmd/docbank`)
because the code belongs there; this needs a decision at review. Windows was
not run. Known failures also present on unmodified `upstream/main`: the
Unix-socket sandbox tests (`providerutil/sandbox`, `renderpdf`, `trafilatura`),
`TestConfiguredAutomaticPackingPacksAndKeepsDaemonAlive`,
`TestConfiguredWatchIngestsFilesAndRemainsObservable`, `TestReportFamilyRecovery`
and (3b, 3c, base) `TestDocumentInspectionLimitsAndStaleSelection`.

### Series 2b1: Office runtime and PDF page limits (needs 2a)

**Office runtime and PDF page-limit retries (#21, #8).** A daemon built Office
runtimes through a package-global map, and a converted PDF that hit a memory or
time limit failed for good as `policy_rejected`. The daemon now builds one
Office runtime at startup, and one shared PDF page reader reports those limits
as retryable `capacity`. Anyone running `[office_pdf]` benefits. Risk: low.

### Series 2b2: local-text routing (needs 2a and 2b1)

**One local profile for every local format (#14, #15, #18).** The built-in
`local-text` profile indexed plain text only. It now routes PDF, email, web
archive, EPUB and (with `[office_pdf]`) Office files to the readers above, with
no hosted provider and no consent grant. Rendition streams and cited search
hits list build `warnings`, so a client can weigh converted text. Follow-ups
keep an approved vault's consent across the profile change and replay an
interrupted job. Anyone with mixed local files benefits. Risk: consent handling
and a larger surface. The pre-split eval (21 synthetic files: admitted 6 to 21,
searchable 6 to 15, correct warnings 3 to 15) has not been re-run on 2b2.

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
