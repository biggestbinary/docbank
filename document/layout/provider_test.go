package layout_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"image/color"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/layout"
	"go.kenn.io/docbank/document/media/mediatest"
)

type fakeEngine struct {
	local    bool
	analysis layout.Analysis
	err      error
	seen     layout.Source
}

func (engine *fakeEngine) Identity() string { return "fake-engine/v1" }
func (engine *fakeEngine) LocalOnly() bool  { return engine.local }
func (engine *fakeEngine) Analyze(_ context.Context, source layout.Source) (layout.Analysis, error) {
	engine.seen = source
	return engine.analysis, engine.err
}

func render(t *testing.T, provider *layout.Provider, data []byte, family, mediaType string) (document.RenditionResult, error) {
	t.Helper()
	upload := mediatest.NewUpload(data, document.AuthorizedUploadMetadata{Filename: "private-name.pdf", MediaFamily: family, MediaType: mediaType})
	authorization := mediatest.Authorization(provider.Descriptor(), upload.Metadata())
	authorization.AllowedArtifactRoles = []document.EvidenceArtifactRole{document.EvidenceArtifactStructured}
	authorization.MaxArtifacts, authorization.MaxArtifactBytes = 1, 1<<16
	return document.RenderRendition(t.Context(), provider, upload, authorization)
}

func TestProviderRefusesEnginesThatCanLeaveTheHost(t *testing.T) {
	_, err := layout.New(layout.Profile{Engine: &fakeEngine{local: false}})
	require.Error(t, err)
}

func TestProviderIsALocalProcessThatReadsPDFsAndImages(t *testing.T) {
	provider, err := layout.New(layout.Profile{Engine: &fakeEngine{local: true}})
	require.NoError(t, err)
	descriptor := provider.Descriptor()
	assert.Equal(t, document.RenditionTrustLocalProcess, descriptor.TrustBoundary)
	for _, format := range []document.RenditionFormatCapability{
		{MediaFamily: "pdf", MediaType: "application/pdf", InputKind: document.RenditionInputOriginalFile},
		{MediaFamily: "image", MediaType: "image/png", InputKind: document.RenditionInputOriginalFile},
		{MediaFamily: "image", MediaType: "image/jpeg", InputKind: document.RenditionInputOriginalFile},
	} {
		assert.True(t, descriptor.Supports(format), format.MediaType)
	}
	other, err := layout.New(layout.Profile{Engine: &fakeEngine{local: true}})
	require.NoError(t, err)
	assert.Equal(t, descriptor.Fingerprint, other.Descriptor().Fingerprint, "the identity is stable across deployments")
}

func TestProviderKeepsPageLocatorsAndFlagsMachineOCR(t *testing.T) {
	engine := &fakeEngine{local: true, analysis: layout.Analysis{Pages: []layout.Page{
		{Number: 1, Text: "native heading"},
		{Number: 2, Text: "| Part | Count |\n| --- | --- |\n| Widget | 12 |", OCR: true},
	}}}
	provider, err := layout.New(layout.Profile{Engine: engine})
	require.NoError(t, err)

	result, err := render(t, provider, mediatest.PDFTextPages([]string{"a", "b"}, false), "pdf", "application/pdf")
	require.NoError(t, err)
	require.Len(t, result.Evidence.Units, 2)
	assert.Equal(t, document.EvidenceUnitPage, result.Evidence.UnitKind)
	assert.Equal(t, document.EvidenceComplete, result.Evidence.Completeness)
	assert.Equal(t, int64(2), result.Evidence.Units[1].Locator.Start)
	assert.Contains(t, result.Evidence.Units[1].Text, "Widget")
	assert.Equal(t, []string{document.RenditionWarningMachineOCR}, result.Receipt.Warnings)
	assert.Empty(t, engine.seen.Filename, "the filename stays private unless disclosure is authorized")

	require.Len(t, result.Artifacts, 1)
	var provenance layout.EvidenceV1
	require.NoError(t, json.Unmarshal(result.Artifacts[0].Payload, &provenance))
	assert.Equal(t, []layout.PageProvenanceV1{{Page: 1, Provenance: "native_text"}, {Page: 2, Provenance: "ocr"}}, provenance.Pages)
}

func TestProviderMarksFailedAndUnreadablePages(t *testing.T) {
	engine := &fakeEngine{local: true, analysis: layout.Analysis{Pages: []layout.Page{
		{Number: 1, Text: "read", OCR: true},
		{Number: 2, Failed: true},
		{Number: 3, OCR: true},
	}, Unmapped: []string{"form_items"}}}
	provider, err := layout.New(layout.Profile{Engine: engine})
	require.NoError(t, err)

	result, err := render(t, provider, mediatest.PDFTextPages([]string{"a", "b", "c"}, false), "pdf", "application/pdf")
	require.NoError(t, err)
	assert.Equal(t, document.EvidencePartial, result.Evidence.Completeness)
	assert.ElementsMatch(t, []string{
		document.RenditionWarningMachineOCR, document.RenditionWarningPartialOCRFailure, document.RenditionWarningDegradedProvenance,
	}, result.Receipt.Warnings)
	require.Len(t, result.Evidence.Units, 2)
	assert.Equal(t, "[OCR failed for page 2]", result.Evidence.Units[1].Text)
	var omitted []string
	for _, omission := range result.Evidence.Omissions {
		omitted = append(omitted, omission.Field+omission.Reason)
	}
	assert.Contains(t, strings.Join(omitted, ","), "no_readable_text")
	assert.Contains(t, strings.Join(omitted, ","), "form_items")
}

func TestProviderRejectsAnalysisThatDisagreesWithTheSource(t *testing.T) {
	for name, pages := range map[string][]layout.Page{
		"missing page":      {{Number: 1, Text: "only one"}},
		"page out of range": {{Number: 1, Text: "a"}, {Number: 3, Text: "b"}},
	} {
		t.Run(name, func(t *testing.T) {
			provider, err := layout.New(layout.Profile{Engine: &fakeEngine{local: true, analysis: layout.Analysis{Pages: pages}}})
			require.NoError(t, err)
			_, err = render(t, provider, mediatest.PDFTextPages([]string{"a", "b"}, false), "pdf", "application/pdf")
			require.Error(t, err)
		})
	}
}

func TestProviderTreatsImagesAsOneOCRPage(t *testing.T) {
	engine := &fakeEngine{local: true, analysis: layout.Analysis{Pages: []layout.Page{{Number: 1, Text: "scanned memo"}}}}
	provider, err := layout.New(layout.Profile{Engine: engine})
	require.NoError(t, err)
	result, err := render(t, provider, mediatest.PNG(4, 4, color.White), "image", "image/png")
	require.NoError(t, err)
	require.Len(t, result.Evidence.Units, 1)
	assert.Equal(t, document.EvidenceLocatorPage, result.Evidence.Units[0].Locator.Kind)
	assert.Equal(t, []string{document.RenditionWarningMachineOCR}, result.Receipt.Warnings)
}

func TestProviderPassesEngineFailuresThrough(t *testing.T) {
	cause := errors.New("engine unavailable")
	provider, err := layout.New(layout.Profile{Engine: &fakeEngine{local: true, err: cause}})
	require.NoError(t, err)
	_, err = render(t, provider, mediatest.PDFTextPages([]string{"a"}, false), "pdf", "application/pdf")
	require.Error(t, err)
	assert.True(t, document.IsRenditionProviderErrorRetryable(err), "an unreachable local engine can be retried")
}

func TestProviderKeepsAnUnreadableImageAsPartialEvidence(t *testing.T) {
	engine := &fakeEngine{local: true, analysis: layout.Analysis{Pages: []layout.Page{{Number: 1, Text: "  "}}}}
	provider, err := layout.New(layout.Profile{Engine: engine})
	require.NoError(t, err)
	result, err := render(t, provider, mediatest.PNG(4, 4, color.White), "image", "image/png")
	require.NoError(t, err)
	assert.Equal(t, document.EvidencePartial, result.Evidence.Completeness)
	require.Len(t, result.Evidence.Units, 1)
	assert.Equal(t, int64(1), result.Evidence.Units[0].Locator.Start)
	require.Len(t, result.Evidence.Units[0].Omissions, 1)
	assert.Equal(t, "no_readable_text", result.Evidence.Units[0].Omissions[0].Reason)
}

func TestProviderKeepsReadableTextOnAPageTheEngineReportedAnError(t *testing.T) {
	engine := &fakeEngine{local: true, analysis: layout.Analysis{Pages: []layout.Page{{Number: 1, Text: "kept text", Failed: true}}}}
	provider, err := layout.New(layout.Profile{Engine: engine})
	require.NoError(t, err)
	result, err := render(t, provider, mediatest.PDFTextPages([]string{"a"}, false), "pdf", "application/pdf")
	require.NoError(t, err)
	assert.Equal(t, document.EvidencePartial, result.Evidence.Completeness)
	require.Len(t, result.Evidence.Units, 1)
	assert.Equal(t, "kept text", result.Evidence.Units[0].Text)
	assert.Contains(t, result.Receipt.Warnings, document.RenditionWarningDegradedProvenance)
	assert.NotContains(t, result.Receipt.Warnings, document.RenditionWarningPartialOCRFailure)
}

func TestProviderDropsProvenanceThatWouldOverflowTheResult(t *testing.T) {
	engine := &fakeEngine{local: true, analysis: layout.Analysis{Pages: []layout.Page{{Number: 1, Text: "page", OCR: true}}}}
	provider, err := layout.New(layout.Profile{Engine: engine})
	require.NoError(t, err)
	data := mediatest.PDFTextPages([]string{"a"}, false)
	upload := mediatest.NewUpload(data, document.AuthorizedUploadMetadata{MediaFamily: "pdf", MediaType: "application/pdf"})
	authorization := mediatest.Authorization(provider.Descriptor(), upload.Metadata())
	authorization.AllowedArtifactRoles = []document.EvidenceArtifactRole{document.EvidenceArtifactStructured}
	authorization.MaxArtifacts, authorization.MaxArtifactBytes = 1, 1<<16
	plain, err := document.RenderRendition(t.Context(), provider, mediatest.NewUpload(data, upload.Metadata()), authorization)
	require.NoError(t, err)
	require.Len(t, plain.Artifacts, 1)
	plain.Artifacts, plain.Evidence.Artifacts = nil, nil
	encoded, err := json.Marshal(plain)
	require.NoError(t, err)
	authorization.MaxTotalResultBytes = len(encoded) + 64

	result, err := document.RenderRendition(t.Context(), provider, upload, authorization)
	require.NoError(t, err)
	assert.Empty(t, result.Artifacts, "the optional artifact gives way to the page evidence")
	require.Len(t, result.Evidence.Units, 1)
}
