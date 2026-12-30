package processing

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json/v2"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/localtext"
	"go.kenn.io/docbank/document/media"
	"go.kenn.io/docbank/document/media/mediatest"
	"go.kenn.io/docbank/document/plaintext"
	"go.kenn.io/docbank/document/renderpdf"
	"go.kenn.io/docbank/internal/config"
	"go.kenn.io/docbank/internal/retrieval"
	"go.kenn.io/docbank/internal/store"
)

// officeStub stands in for the sandboxed converter, which needs LibreOffice and
// bubblewrap. It reports the same warning the real converter does.
type officeStub struct{ descriptor document.RenditionDescriptor }

func (s officeStub) Descriptor() document.RenditionDescriptor { return s.descriptor }

func (s officeStub) Render(_ context.Context, upload document.AuthorizedUpload, authorization document.RenditionAuthorization) (document.RenditionResult, error) {
	metadata := upload.Metadata()
	fingerprint, err := authorization.Fingerprint()
	if err != nil {
		return document.RenditionResult{}, err
	}
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z")
	text := "synthetic office cedar report"
	return document.RenditionResult{
		Evidence: document.SourceEvidenceV1{ContractVersion: document.SourceEvidenceContractV1,
			Family: metadata.MediaFamily, UnitKind: document.EvidenceUnitGeneric, Completeness: document.EvidenceDegradedProvenance,
			Omissions: []document.SourceEvidenceOmissionV1{{Kind: document.EvidenceOmissionField, Field: "natural_provenance", Reason: "converted pages"}},
			Units: []document.SourceEvidenceUnitV1{{Order: 0, Text: text, Locator: document.SourceEvidenceLocatorV1{
				Kind: document.EvidenceLocatorGeneric, IndexOrigin: document.EvidenceIndexOriginNone}}}},
		Receipt: document.RenditionReceipt{ProviderID: s.descriptor.ID, DescriptorFingerprint: s.descriptor.Fingerprint,
			PolicyFingerprint: authorization.PolicyFingerprint, RenditionRequestFingerprint: authorization.RenditionRequestFingerprint,
			AuthorizationFingerprint: fingerprint, SourceSHA256: metadata.SHA256, OperationID: "stub-office", StartedAt: now, CompletedAt: now,
			Warnings: []string{document.RenditionWarningConvertedFormat},
			Usage:    document.RenditionUsage{Requests: 1, InputBytes: metadata.ByteLength, OutputBytes: int64(len(text)), Units: 1}},
	}, nil
}

// localTextFormatsFixture builds the built-in local-text recipe over a vault,
// with a synthetic embedder, so a document needs no consent beyond the recipe's.
func localTextFormatsFixture(t *testing.T) (publicationFixture, *LocalTextSetup) {
	t.Helper()
	office := officeStub{}
	var err error
	office.descriptor, err = renderpdf.ProviderDescriptor(localtext.DefaultOfficeProfile())
	require.NoError(t, err)
	provider, err := localtext.New(localtext.Profile{Office: office})
	require.NoError(t, err)
	cfg := config.Default()
	cfg.OfficePDF = &config.OfficePDFConfig{LibreOffice: "/usr/lib/libreoffice/program/soffice.bin", LibreOfficeSHA256: processingHash("office")}
	cfg, err = cfg.WithLocalText("")
	require.NoError(t, err)
	resolved, err := cfg.ProcessingProfile(config.LocalTextProfile)
	require.NoError(t, err)
	portable := resolved.Document
	require.Equal(t, provider.Descriptor().Fingerprint, portable.Rendition.Descriptor.Fingerprint)
	embedder := localTextEmbeddingProvider{descriptor: embeddingWorkerDescriptor(t)}
	var donor document.ProcessingProfileV1
	require.NoError(t, json.Unmarshal(embeddingWorkerProfile(t, embedder.descriptor).CanonicalProfile, &donor))
	portable.Embeddings = donor.Embeddings[:1]
	fixture := newPublicationFixture(t)
	service, err := NewService(t.Context(), ServiceConfig{Catalog: fixture.catalog, Blobs: fixture.blobs, Gate: newWorkerTestGate(), SpoolDirectory: t.TempDir(),
		Profiles: map[string]ProfileConfig{config.LocalTextProfile: {Profile: portable, RenditionProvider: provider,
			EmbeddingProviders: map[string]document.EmbeddingProvider{"chunk": embedder},
			Tokenizers:         map[string]document.Tokenizer{"chunk": embeddingIntegrationTokenizer{}}}}})
	require.NoError(t, err)
	t.Cleanup(service.Stop)
	require.NoError(t, service.grantProfileConsent(t.Context(), service.profiles[config.LocalTextProfile], nil))
	return fixture, &LocalTextSetup{Service: service, Selected: config.LocalTextProfile}
}

func officeFixture(t *testing.T, name string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "..", "document", "renderpdf", "testdata", "office", name))
	require.NoError(t, err)
	return content
}

func syntheticEPUB(t *testing.T) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, entry := range [][2]string{
		{"mimetype", "application/epub+zip"},
		{"META-INF/container.xml", `<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OPS/book.opf"/></rootfiles></container>`},
		{"OPS/book.opf", `<package xmlns="http://www.idpf.org/2007/opf"><manifest><item id="a" href="a.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="a"/></spine></package>`},
		{"OPS/a.xhtml", `<html xmlns="http://www.w3.org/1999/xhtml"><body><p>synthetic epub marble chapter</p></body></html>`},
	} {
		file, err := writer.Create(entry[0])
		require.NoError(t, err)
		_, err = file.Write([]byte(entry[1]))
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	return buffer.Bytes()
}

// syntheticOfficeText builds the smallest DOCX, XLSX or PPTX package holding one text.
func syntheticOfficeText(t *testing.T, format, text string) []byte {
	t.Helper()
	const (
		rel   = `xmlns="http://schemas.openxmlformats.org/package/2006/relationships"`
		relNS = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	)
	var mainPart, mainType string
	var parts [][2]string
	switch format {
	case "docx":
		mainPart, mainType = "word/document.xml", "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"
		parts = [][2]string{{mainPart, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:body></w:document>`}}
	case "xlsx":
		mainPart, mainType = "xl/workbook.xml", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"
		parts = [][2]string{
			{mainPart, `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="` + relNS + `"><sheets><sheet name="Ledger" sheetId="1" r:id="rId1"/></sheets></workbook>`},
			{"xl/_rels/workbook.xml.rels", `<Relationships ` + rel + `><Relationship Id="rId1" Type="` + relNS + `/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`},
			{"xl/worksheets/sheet1.xml", `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row><c t="inlineStr"><is><t>` + text + `</t></is></c></row></sheetData></worksheet>`},
		}
	default:
		mainPart, mainType = "ppt/presentation.xml", "application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml"
		parts = [][2]string{
			{mainPart, `<p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:r="` + relNS + `"><p:sldIdLst><p:sldId id="256" r:id="rId1"/></p:sldIdLst></p:presentation>`},
			{"ppt/_rels/presentation.xml.rels", `<Relationships ` + rel + `><Relationship Id="rId1" Type="` + relNS + `/slide" Target="slides/slide1.xml"/></Relationships>`},
			{"ppt/slides/slide1.xml", `<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>` + text + `</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`},
		}
	}
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	all := append([][2]string{{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/` + mainPart + `" ContentType="` + mainType + `"/></Types>`}}, parts...)
	for _, entry := range all {
		file, err := writer.Create(entry[0])
		require.NoError(t, err)
		_, err = file.Write([]byte(entry[1]))
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	return buffer.Bytes()
}

// TestLocalTextIndexesEveryLocalFormat covers the Kata's acceptance case: each
// format reaches lexical search and rendition-chunk embeddings through the one
// local-text profile, with no hosted provider and no extra consent grant.
func TestLocalTextIndexesEveryLocalFormat(t *testing.T) {
	t.Parallel()
	fixture, setup := localTextFormatsFixture(t)
	cases := []struct {
		name, mime, term string
		data             []byte
		warnings         []string
	}{
		{"note.md", "text/markdown", "plainterm", []byte("# Note\n\nsynthetic plainterm text"), []string{"degraded_provenance"}},
		{"mail.eml", "message/rfc822", "quartz", []byte("From: Ada <ada@example.test>\r\nTo: Grace <grace@example.test>\r\nSubject: Synthetic notes\r\nDate: Tue, 2 Jan 2024 03:04:05 -0700\r\nContent-Type: text/plain\r\n\r\nsynthetic quartz reading\r\n"), nil},
		{"page.mhtml", document.MHTMLMediaType, "lantern", []byte("MIME-Version: 1.0\r\nContent-Type: multipart/related; boundary=B1\r\n\r\n--B1\r\nContent-Type: text/html\r\n\r\n<p>synthetic archive lantern</p>\r\n--B1--\r\n"), nil},
		{"wiki-export.doc", "application/msword", "juniper", []byte("MIME-Version: 1.0\r\nContent-Type: multipart/related; boundary=B1\r\n\r\n--B1\r\nContent-Type: text/html\r\n\r\n<p>synthetic wiki juniper</p>\r\n--B1--\r\n"), nil},
		{"book.epub", "application/epub+zip", "marble", syntheticEPUB(t), nil},
		{"report.pdf", "application/pdf", "cobalt", mediatest.PDFTextPages([]string{"synthetic pdf cobalt page"}, false), nil},
		{"report.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "basalt", syntheticOfficeText(t, "docx", "synthetic docx basalt"), []string{"degraded_provenance"}},
		{"ledger.xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "granite", syntheticOfficeText(t, "xlsx", "synthetic xlsx granite"), nil},
		{"deck.pptx", "application/vnd.openxmlformats-officedocument.presentationml.presentation", "obsidian", syntheticOfficeText(t, "pptx", "synthetic pptx obsidian"), nil},
		{"legacy.doc", "application/msword", "cedar", officeFixture(t, "synthetic.doc"), []string{"converted_format", "degraded_provenance"}},
	}
	nodes := make(map[string]store.Node)
	for _, tc := range cases {
		written, err := fixture.blobs.WriteDetailedContext(t.Context(), bytes.NewReader(tc.data))
		require.NoError(t, err)
		node, err := fixture.catalog.CreateFile(t.Context(), fixture.catalog.RootID(), tc.name, written.Hash, written.Size, tc.mime, processingBlobPhysical(t, written))
		require.NoError(t, err)
		nodes[tc.name] = node
	}
	targets, err := setup.targets(t.Context(), "", 100)
	require.NoError(t, err)
	for _, item := range targets {
		require.NoError(t, setup.process(t.Context(), item))
	}
	profile := setup.Service.profiles[config.LocalTextProfile]
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			node := nodes[tc.name]
			lexical, err := setup.Service.Search(t.Context(), SearchRequest{Profile: config.LocalTextProfile, Query: tc.term, Mode: "lexical", Limit: 10, AllLive: &store.SearchOptions{}})
			require.NoError(t, err)
			require.Len(t, lexical.Results, 1, "lexical search finds exactly the one document")
			require.Equal(t, node.ID, lexical.Results[0].Document.NodeID)

			jobs, err := fixture.catalog.EmbeddingJobsForVersionProfile(t.Context(), node.CurrentVersionID, profile.record.Fingerprint)
			require.NoError(t, err)
			require.Len(t, jobs, 1, "one chunk-embedding job")
			require.Equal(t, "completed", jobs[0].State)

			view, err := fixture.catalog.ActiveRendition(t.Context(), node.CurrentVersionID, profile.record.Fingerprint)
			require.NoError(t, err)
			require.ElementsMatch(t, tc.warnings, view.Build.Warnings)
			require.ElementsMatch(t, tc.warnings, lexical.Results[0].Warnings, "search carries the rendition's warnings")
			window, err := setup.Service.RenditionTextWindow(t.Context(), RenditionWindowRequest{VaultUID: fixture.catalog.VaultID(),
				NodeID: node.ID, ContentVersionID: node.CurrentVersionID, AttachmentID: view.Attachment.ID, MaxChars: 100})
			require.NoError(t, err)
			require.ElementsMatch(t, tc.warnings, window.Warnings, "rendition window carries the warnings")
		})
	}
	require.NoError(t, setup.Service.rebuildVectorSpaces(t.Context(), slices.Collect(maps.Values(profile.vectorSpaces))))
	semantic, err := setup.Service.Search(t.Context(), SearchRequest{Profile: config.LocalTextProfile, Query: "synthetic", Mode: "semantic", Limit: 10, AllLive: &store.SearchOptions{}})
	require.NoError(t, err)
	require.Len(t, semantic.Results, len(cases), "semantic search reaches every format")
}

// A file made only of tags has no words to index, so the lane passes over it
// without starting a job that can only fail.
func TestLocalTextPassesOverTagsOnlyFile(t *testing.T) {
	t.Parallel()
	fixture, setup := localTextFormatsFixture(t)
	node := storeFile(t, fixture.catalog, fixture.blobs, "module.xml", []byte(`<module name="cedar"><path name="oak.jar"/></module>`), "text/plain")
	item := store.DocumentSummary{NodeID: node.ID, ContentVersionID: node.CurrentVersionID, Name: node.Name}
	require.NoError(t, setup.process(t.Context(), item))
	require.NotContains(t, versionIDs(mustTargets(t, setup, 10)), node.CurrentVersionID)
	plan := mustPlan(t, setup.Service, Selector{Profile: config.LocalTextProfile, NodeID: node.ID, ContentVersionID: node.CurrentVersionID})
	require.Equal(t, string(media.CapabilityReasonNoReadableText), plan.RenditionIneligibleReason)
}

// TestLocalTextDescriptorQualifiesTextCoverage checks the format-coverage/v1
// states the local-text provider produces for the formats it executes. Office
// formats stay unreported until a sandbox-qualified fixture binds their text.
func TestLocalTextDescriptorQualifiesTextCoverage(t *testing.T) {
	t.Parallel()
	for _, office := range []bool{false, true} {
		descriptor, err := localtext.Descriptor(localtext.Profile{OfficeEnabled: office})
		require.NoError(t, err)
		record, err := ComputeFormatCoverage([]document.RenditionDescriptor{descriptor}, SourceMetadataImplementationID)
		require.NoError(t, err)
		states := make(map[string]document.CapabilityState)
		for _, format := range record.Formats {
			states[format.ID] = format.Capabilities[document.CapabilityText].State
		}
		for _, id := range []string{"pdf", "eml", "mhtml", "epub", "docx", "xlsx", "pptx"} {
			require.Equal(t, document.CapabilityQualified, states[id], "%s text with office=%t", id, office)
		}
	}
}

// TestLocalTextAdmissionUsesThePerFormatCeiling shows planning refuses a source
// the reader for its format would reject, while a PDF of that size stays admissible.
func TestLocalTextAdmissionUsesThePerFormatCeiling(t *testing.T) {
	t.Parallel()
	fixture, setup := localTextFormatsFixture(t)
	profile := setup.Service.profiles[config.LocalTextProfile]
	large := bytes.Repeat([]byte("synthetic filler line\n"), (17<<20)/22+1)
	require.Greater(t, int64(len(large)), plaintext.MaxDocumentBytes)
	admit := func(name, mime string, data []byte) media.CapabilityRecord {
		written, err := fixture.blobs.WriteDetailedContext(t.Context(), bytes.NewReader(data))
		require.NoError(t, err)
		node, err := fixture.catalog.CreateFile(t.Context(), fixture.catalog.RootID(), name, written.Hash, written.Size, mime, processingBlobPhysical(t, written))
		require.NoError(t, err)
		version := store.ContentVersion{ID: node.CurrentVersionID, NodeID: node.ID, BlobHash: written.Hash, Size: written.Size, MimeType: mime}
		record, err := inspectRenditionSource(t.Context(), fixture.blobs, node, version, profile, false)
		require.NoError(t, err)
		return record
	}
	oversized := admit("big.txt", "text/plain", large)
	require.False(t, oversized.Eligible)
	require.Equal(t, media.CapabilityReasonSourceBytes, oversized.Reason)
	small := admit("small.txt", "text/plain", []byte("synthetic small text"))
	require.True(t, small.Eligible, small.Reason)
}

// TestSearchWarningsComeOnlyFromCitedBuilds shows a name match on a rendered
// document carries no warnings, and a cited build that is gone yields none.
func TestSearchWarningsComeOnlyFromCitedBuilds(t *testing.T) {
	t.Parallel()
	fixture, setup := localTextFormatsFixture(t)
	written, err := fixture.blobs.WriteDetailedContext(t.Context(), bytes.NewReader(officeFixture(t, "synthetic.doc")))
	require.NoError(t, err)
	node, err := fixture.catalog.CreateFile(t.Context(), fixture.catalog.RootID(), "zirconia.doc", written.Hash, written.Size,
		"application/msword", processingBlobPhysical(t, written))
	require.NoError(t, err)
	targets, err := setup.targets(t.Context(), "", 100)
	require.NoError(t, err)
	for _, item := range targets {
		require.NoError(t, setup.process(t.Context(), item))
	}
	search := func(query string) retrieval.Result {
		report, err := setup.Service.Search(t.Context(), SearchRequest{Profile: config.LocalTextProfile, Query: query, Mode: "lexical", Limit: 10, AllLive: &store.SearchOptions{}})
		require.NoError(t, err)
		require.Len(t, report.Results, 1)
		return report.Results[0]
	}
	content := search("cedar")
	require.Equal(t, "rendition_segment", content.Evidence[0].Kind)
	require.ElementsMatch(t, []string{"converted_format", "degraded_provenance"}, content.Warnings)

	byName := search("zirconia")
	require.Equal(t, "node_name", byName.Evidence[0].Kind)
	require.Equal(t, node.ID, byName.Document.NodeID)
	require.Empty(t, byName.Warnings, "a name match cites no build")

	report := retrieval.Report{Results: []retrieval.Result{{Evidence: []retrieval.EvidenceReference{{BuildID: processingHash("purged-build")}}}}}
	require.NoError(t, setup.Service.annotateRenditionWarnings(t.Context(), &report))
	require.Empty(t, report.Results[0].Warnings, "a purged cited build yields none")
}

// officeWithExternal adds one external relationship to a synthetic DOCX.
func officeWithExternal(t *testing.T, base []byte, kind, target string) []byte {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(base), int64(len(base)))
	require.NoError(t, err)
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, file := range reader.File {
		entry, err := writer.Create(file.Name)
		require.NoError(t, err)
		raw, err := file.Open()
		require.NoError(t, err)
		var content bytes.Buffer
		_, err = content.ReadFrom(raw)
		require.NoError(t, err)
		require.NoError(t, raw.Close())
		_, err = entry.Write(content.Bytes())
		require.NoError(t, err)
	}
	extra, err := writer.Create("word/_rels/document.xml.rels")
	require.NoError(t, err)
	_, err = extra.Write([]byte(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId9" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/` +
		kind + `" Target="` + target + `" TargetMode="External"/></Relationships>`))
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	return buffer.Bytes()
}

// TestLocalTextAdmitsHyperlinkOnlyOfficeFilesWithoutTheirTargets covers the
// owner's decision: a file whose only external relationships are hyperlinks is
// searchable by its anchor text, the target never reaches the rendition, and any
// other external relationship still refuses the file at admission.
func TestLocalTextAdmitsHyperlinkOnlyOfficeFilesWithoutTheirTargets(t *testing.T) {
	t.Parallel()
	fixture, setup := localTextFormatsFixture(t)
	const docxType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	const target = "https://links.example.invalid/private?token=abc123"
	linked, err := fixture.blobs.WriteDetailedContext(t.Context(), bytes.NewReader(officeWithExternal(t, syntheticOfficeText(t, "docx", "synthetic anchor basalt"), "hyperlink", target)))
	require.NoError(t, err)
	node, err := fixture.catalog.CreateFile(t.Context(), fixture.catalog.RootID(), "linked.docx", linked.Hash, linked.Size, docxType, processingBlobPhysical(t, linked))
	require.NoError(t, err)
	remote, err := fixture.blobs.WriteDetailedContext(t.Context(), bytes.NewReader(officeWithExternal(t, syntheticOfficeText(t, "docx", "synthetic remote granite"), "image", target)))
	require.NoError(t, err)
	refusedNode, err := fixture.catalog.CreateFile(t.Context(), fixture.catalog.RootID(), "remote.docx", remote.Hash, remote.Size, docxType, processingBlobPhysical(t, remote))
	require.NoError(t, err)

	profile := setup.Service.profiles[config.LocalTextProfile]
	inspect := func(node store.Node, hash string, size int64) media.CapabilityRecord {
		version := store.ContentVersion{ID: node.CurrentVersionID, NodeID: node.ID, BlobHash: hash, Size: size, MimeType: docxType}
		record, err := inspectRenditionSource(t.Context(), fixture.blobs, node, version, profile, false)
		require.NoError(t, err)
		return record
	}
	require.True(t, inspect(node, linked.Hash, linked.Size).Eligible, "hyperlink-only is admitted")
	refused := inspect(refusedNode, remote.Hash, remote.Size)
	require.False(t, refused.Eligible)
	require.Equal(t, media.CapabilityReasonExternalReference, refused.Reason, "a remote image still refuses the file")

	targets, err := setup.targets(t.Context(), "", 100)
	require.NoError(t, err)
	for _, item := range targets {
		if item.NodeID == node.ID {
			require.NoError(t, setup.process(t.Context(), item))
		}
	}
	report, err := setup.Service.Search(t.Context(), SearchRequest{Profile: config.LocalTextProfile, Query: "basalt", Mode: "lexical", Limit: 10, AllLive: &store.SearchOptions{}})
	require.NoError(t, err)
	require.Len(t, report.Results, 1)
	require.Equal(t, node.ID, report.Results[0].Document.NodeID)
	require.Contains(t, report.Results[0].Warnings, "hyperlink_targets_dropped.1")
	view, err := fixture.catalog.ActiveRendition(t.Context(), node.CurrentVersionID, profile.record.Fingerprint)
	require.NoError(t, err)
	window, err := setup.Service.RenditionTextWindow(t.Context(), RenditionWindowRequest{VaultUID: fixture.catalog.VaultID(),
		NodeID: node.ID, ContentVersionID: node.CurrentVersionID, AttachmentID: view.Attachment.ID, MaxChars: 10_000})
	require.NoError(t, err)
	require.Contains(t, window.Warnings, "hyperlink_targets_dropped.1")
	require.NotContains(t, window.Text, "links.example.invalid")
	require.NotContains(t, window.Text, "abc123")
}
