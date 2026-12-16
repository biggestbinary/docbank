# Render documents to PDF

`document/renderpdf` converts byte-verified office sources to bounded PDFs
through an operator-pinned LibreOffice installation. It owns conversion
provenance and grants no upload authority.

See [renderer setup](../document-understanding.md#set-up-the-renderer) for
Linux and AppArmor requirements, installation, executable pinning, runtime
discovery, and a complete policy example. The
[conversion guide](../document-understanding.md#convert-a-source) describes
format restrictions and the XML token limit, including embedded image data.

## Conversion stages

The converter reads the source once, checks its declared size and SHA-256, and
detects its real format. Twelve profiles normalize Writer sources (DOCX, DOC,
DOCM, ODT, RTF) to FODT, presentations (PPT, ODP) to FODP, spreadsheets
(XLS, XLSX, ODS) to FODS, and Visio drawings (VSD, VSDX) to FODG. DOCX keeps its
OOXML warm-up; the other profiles use a trusted flat ODF warm-up for their
family. Macro code in a DOCM file never reaches the PDF stage: the flat ODF scan
rejects script content, and the Writer export carries no `vbaProject.bin`.

LibreOffice imports the original inside a Linux private-root sandbox and writes
a bounded FODT, FODP, FODS, or FODG file. The converter scans those exact bytes with
`encoding/xml`. The scan rejects external and relative links, DDE and
database sources, scripts, event handlers, linked sections, external formulas,
and opaque active objects such as OLE, plugins, applets, and nested documents.
It also rejects every `xml:base` attribute, so internal fragment links cannot
inherit an external base URI. Internal fragment links and embedded raster image
data remain accepted when no XML Base is present. The scanner admits two
LibreOffice metadata forms: an empty Basic script container whose library list
is empty or contains only the Standard embedded-library marker, and
presentation layout object attributes whose values are handout, title, or
subtitle. It still rejects script code,
event handlers, external or relative links, DDE, external formulas, database
ranges, charts, OLE, plugins, embedded documents, and other active objects.

Only admitted flat ODF reaches the second private-root LibreOffice process.
That process writes the PDF. The converter verifies each stage attestation, binds
source, normalized, and PDF identities in the receipt, bounds the bytes, counts
pages with `formatdetect.CountPDFPages`, and publishes no result after a
failure.

## Isolation

`document/internal/providerutil/sandbox` owns two separate Linux policies.
Trafilatura uses strict exec mode with its baseline narrow Landlock paths and
complete socket deny list. Render stages use private-root-v1.

Private-root-v1 discovers the declared runtime during operator setup. The
parent creates a unique temporary root and removes it after the launcher
exits. Inside its mount namespace, the launcher mounts tmpfs at that root,
copies each regular runtime file once to its declared guest path, and checks
the copied bytes against the manifest. Special files and runtime identity
mismatches fail before the renderer starts. The old root is detached with
`pivot_root` before the renderer can create an AF_UNIX socket. LibreOffice
mode permits AF_UNIX as a fixed launcher policy. All other socket families
are denied.

The root contains only generated configuration, declared runtime files, a
bounded `/work` tmpfs, private `/tmp`, and proc and device entries.
Runtime data mounts are noexec. ELF executables and shared objects, including
mode-0644 `libmergedlo.so`, keep executable mappings. The private
profile disables macros and active content and prevents link updates.

The launcher verifies the sealed executable and bounds runtime entries and
bytes. Before caller bytes enter `/work`, each stage converts a fixed,
digest-pinned trusted fixture with the exact stage arguments. A trusted
fixture conversion may retry exit 81 once in the same profile. The launcher
then removes every non-profile warm-up artifact, restores and verifies the
exact fixed security settings, writes the caller input, and runs that conversion
once. Caller failures publish no bytes. Non-Linux callers need an injected
audited runner.

## Receipt and source

`Receipt` binds detected format, source extension, original size and
SHA-256, normalized flat ODF size and SHA-256, PDF size and SHA-256, page count,
policy fingerprint, converter version, runtime identity, and runner identity.
`Result.PDF` and `Result.Receipt` return copies.
`Result.Source` returns a fresh `application/pdf` source over
the exact counted bytes.

The receipt records provenance. It grants no upload permission. A later caller
must perform its own capability, consent, and upload authorization checks.

The Mistral adapter is one such caller. When its `PolicyConfig.RenderPDF` is
configured, an authorization for any of the eight original profiles uses the manifest's
PDF request authority, then `renderpdf.Convert` produces one counted PDF before
provider egress. Mistral checks the generated PDF against its own byte and page
limits, keeps that PDF for retries, and returns the original family and source
hash alongside the generated PDF hash. The render policy fingerprint becomes
part of the Mistral policy identity. Native office capability-probe observations
remain separate and do not authorize this route. The processor keeps the
original page units. Rendered Word keeps complete page evidence. Presentations
and spreadsheets use generic degraded provenance because PDF pages do not
identify their original units.

## Daemon runtime and rendition provider

`renderpdf.Runtime` holds the operator-pinned executable and qualifies it in the
daemon. `Qualify` hashes the executable, discovers the runtime manifest, builds
the policy, and converts a trusted DOCX end to end inside the sandbox. Only then
does `Qualified` report true; until then `Convert` fails with
`ErrUnavailable`. The PDF text step needs no `pdftotext` or `pdfinfo`: the
embedded PDFium reads the converted PDF.

The daemon builds one `Runtime` at startup, shared by every rendition profile
and the probe, and starts one `probe:office-pdf` worker for `[office_pdf]`, like
the page and email PDF probes. A failure logs a warning and leaves the renderer
unconfigured. Retained originals stay readable, and Office rendition jobs retry
after the next qualification.

`renderpdf.Provider` is the `document.RenditionProvider` behind
`docbank-office-rendition/v1`. It declares the `local_process` trust boundary,
reads the verified upload once, detects the real format with the same detector
that admitted it, converts through the runtime, and reads each converted page
through the page reader it shares with `pdftext` (`document/internal/pdfpage`).
That reader classifies a memory-limit or deadline failure as `capacity`, so the
job retries; any other read failure, a page count that disagrees with the
converter's receipt, or a spent output budget is `policy_rejected`. Every
receipt carries the `converted_format` warning. Word formats keep one page unit per converted page.
Presentation, spreadsheet, and drawing sources report generic units with
degraded provenance, because PDF pages do not identify slides, sheets, or
drawing pages. The descriptor binds the byte and page limits, the converter
version, the warm-up contract, the PDF text policy, and the detector version. It
does not bind the host's LibreOffice; the per-conversion receipt records the
runtime identity.

Preflight inspection admits legacy compound Office files, RTF, and the OOXML,
OpenDocument, and Visio packages only when the selected profile sets
`LocalOffice`, which the daemon derives from `docbank-office-rendition/v1`.
Every other provider still sees `unbounded_media_family`. Compound files are
checked for the header and the source byte bound. RTF must have balanced groups
within a depth of 1000, no NUL bytes, and no linked or embedded objects.
Packages run through the existing ZIP, XML, and external-reference bounds.
