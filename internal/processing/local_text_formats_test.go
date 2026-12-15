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
	text := "synthetic office basalt report"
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
		{"book.epub", "application/epub+zip", "marble", syntheticEPUB(t), nil},
		{"report.pdf", "application/pdf", "cobalt", mediatest.PDFTextPages([]string{"synthetic pdf cobalt page"}, false), nil},
		{"report.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "basalt", officeFixture(t, "synthetic.docx"), []string{"converted_format", "degraded_provenance"}},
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
			// A selected-media result cites its exact build.
			byBuild, err := setup.Service.resultRenditionWarnings(t.Context(), retrieval.Result{
				Document: retrieval.DocumentIdentity{ContentVersionID: node.CurrentVersionID},
				Evidence: []retrieval.EvidenceReference{{BuildID: view.Build.ID}}})
			require.NoError(t, err)
			require.ElementsMatch(t, tc.warnings, byBuild)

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
		for _, id := range []string{"pdf", "eml", "mhtml", "epub"} {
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
	require.Greater(t, int64(len(large)), int64(plaintext.MaxDocumentBytes))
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

// TestLocalTextNameMatchCarriesNoRenditionWarnings checks that a result found
// only by its file name cites no build, so it carries no rendition warnings even
// when the document has a rendered, warned build.
func TestLocalTextNameMatchCarriesNoRenditionWarnings(t *testing.T) {
	t.Parallel()
	fixture, setup := localTextFormatsFixture(t)
	written, err := fixture.blobs.WriteDetailedContext(t.Context(), bytes.NewReader([]byte("# Note\n\nsynthetic plainterm text")))
	require.NoError(t, err)
	node, err := fixture.catalog.CreateFile(t.Context(), fixture.catalog.RootID(), "zephyrname.md", written.Hash, written.Size, "text/markdown", processingBlobPhysical(t, written))
	require.NoError(t, err)
	targets, err := setup.targets(t.Context(), "", 100)
	require.NoError(t, err)
	for _, item := range targets {
		require.NoError(t, setup.process(t.Context(), item))
	}
	profile := setup.Service.profiles[config.LocalTextProfile]
	view, err := fixture.catalog.ActiveRendition(t.Context(), node.CurrentVersionID, profile.record.Fingerprint)
	require.NoError(t, err)
	require.Equal(t, []string{"degraded_provenance"}, view.Build.Warnings, "the document has a warned rendition")

	byName, err := setup.Service.Search(t.Context(), SearchRequest{Profile: config.LocalTextProfile, Query: "zephyrname", Mode: "lexical", Limit: 10, AllLive: &store.SearchOptions{}})
	require.NoError(t, err)
	require.Len(t, byName.Results, 1)
	require.Equal(t, node.ID, byName.Results[0].Document.NodeID)
	require.Empty(t, byName.Results[0].Warnings, "a name match cites no build")

	byText, err := setup.Service.Search(t.Context(), SearchRequest{Profile: config.LocalTextProfile, Query: "plainterm", Mode: "lexical", Limit: 10, AllLive: &store.SearchOptions{}})
	require.NoError(t, err)
	require.Len(t, byText.Results, 1)
	require.Equal(t, []string{"degraded_provenance"}, byText.Results[0].Warnings)
}

func TestResultRenditionWarningsUseOnlyCitedBuilds(t *testing.T) {
	t.Parallel()
	fixture, setup := localTextFormatsFixture(t)
	written, err := fixture.blobs.WriteDetailedContext(t.Context(), bytes.NewReader([]byte("# Note\n\nsynthetic plainterm text")))
	require.NoError(t, err)
	node, err := fixture.catalog.CreateFile(t.Context(), fixture.catalog.RootID(), "note.md", written.Hash, written.Size, "text/markdown", processingBlobPhysical(t, written))
	require.NoError(t, err)
	targets, err := setup.targets(t.Context(), "", 100)
	require.NoError(t, err)
	for _, item := range targets {
		require.NoError(t, setup.process(t.Context(), item))
	}
	profile := setup.Service.profiles[config.LocalTextProfile]
	view, err := fixture.catalog.ActiveRendition(t.Context(), node.CurrentVersionID, profile.record.Fingerprint)
	require.NoError(t, err)
	document := retrieval.DocumentIdentity{ContentVersionID: node.CurrentVersionID}
	warnings := func(evidence ...retrieval.EvidenceReference) []string {
		got, err := setup.Service.resultRenditionWarnings(t.Context(), retrieval.Result{Document: document, Evidence: evidence})
		require.NoError(t, err)
		return got
	}
	require.Empty(t, warnings(), "no evidence cites no build")
	require.Empty(t, warnings(retrieval.EvidenceReference{}), "evidence without a build cites none")
	require.Empty(t, warnings(retrieval.EvidenceReference{BuildID: "purged-build"}), "a purged build yields none")
	require.Equal(t, []string{"degraded_provenance"}, warnings(retrieval.EvidenceReference{BuildID: view.Build.ID}))
	require.Equal(t, []string{"degraded_provenance"}, warnings(retrieval.EvidenceReference{BuildID: "purged-build"}, retrieval.EvidenceReference{BuildID: view.Build.ID}, retrieval.EvidenceReference{BuildID: view.Build.ID}),
		"warnings are the deduplicated union across cited builds")
}
