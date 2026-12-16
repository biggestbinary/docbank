package renderpdf

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/media/mediatest"
	"go.kenn.io/docbank/internal/pdfproduction"
)

func providerFixture(t *testing.T, name string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", "office", name))
	require.NoError(t, err)
	return content
}

// qualifiedRuntime returns a runtime whose conversion runs the given runner.
func qualifiedRuntime(t *testing.T, runner Runner) *Runtime {
	t.Helper()
	runtime := &Runtime{}
	policy := testPolicy(t, runner)
	runtime.policy.Store(&policy)
	return runtime
}

func renderOffice(
	t *testing.T, provider *Provider, content []byte, name, family, mediaType string,
) (document.RenditionResult, error) {
	t.Helper()
	upload := mediatest.NewUpload(content, document.AuthorizedUploadMetadata{
		Filename: name, MediaFamily: family, MediaType: mediaType})
	return document.RenderRendition(t.Context(), provider, upload,
		mediatest.Authorization(provider.Descriptor(), upload.Metadata()))
}

func newTestProvider(t *testing.T, runner Runner) *Provider {
	t.Helper()
	provider, err := NewProvider(qualifiedRuntime(t, runner), ProviderProfile{MaxDocumentBytes: 1 << 20, MaxPages: 50})
	require.NoError(t, err)
	return provider
}

func TestProviderWordKeepsPageUnits(t *testing.T) {
	t.Parallel()
	runner := &recordingRunner{identity: testRunnerIdentity, output: flatODF(FlatTextKind, "<p/>"), pdf: testPDFBytesPages(3)}
	provider := newTestProvider(t, runner)
	result, err := renderOffice(t, provider, providerFixture(t, "synthetic.doc"), "a.doc", "word", "application/msword")
	require.NoError(t, err)
	assert.Equal(t, "word", result.Evidence.Family)
	assert.Equal(t, document.EvidenceUnitPage, result.Evidence.UnitKind)
	assert.Equal(t, document.EvidenceComplete, result.Evidence.Completeness)
	require.Len(t, result.Evidence.Units, 3)
	for index, unit := range result.Evidence.Units {
		assert.Equal(t, int64(index+1), unit.Locator.Start)
		assert.Contains(t, unit.Text, "synthetic")
	}
	assert.Contains(t, result.Receipt.Warnings, WarningConvertedFormat)
	// The receipt names the exact conversion, so retained text traces to it.
	conversion := result.Receipt.Conversion
	require.NotNil(t, conversion)
	assert.Equal(t, "doc", conversion.SourceFormat)
	assert.Equal(t, ConverterVersion, conversion.ConverterVersion)
	assert.Equal(t, int64(3), conversion.Pages)
	assert.Equal(t, testRunnerIdentity, conversion.RunnerIdentity)
	assert.Equal(t, provider.runtime.policy.Load().Fingerprint(), conversion.PolicyFingerprint)
	assert.Equal(t, digest(runner.pdf), conversion.PDFSHA256)
	assert.Equal(t, digest(flatODF(FlatTextKind, "<p/>")), conversion.NormalizedSHA256)
}

// PDF pages do not name slides, sheets or drawing pages, so those families
// claim no page units.
func TestProviderNonWordFamiliesDegradeProvenance(t *testing.T) {
	t.Parallel()
	cases := []struct{ file, family, mediaType, flat string }{
		{"synthetic.ppt", "presentation", "application/vnd.ms-powerpoint", FlatPresKind},
		{"synthetic.xls", "spreadsheet", "application/vnd.ms-excel", FlatCalcKind},
		{"synthetic.vsd", "drawing", "application/vnd.visio", FlatDrawKind},
	}
	for _, test := range cases {
		t.Run(test.file, func(t *testing.T) {
			t.Parallel()
			runner := &recordingRunner{identity: testRunnerIdentity, output: flatODF(test.flat, "<p/>"), pdf: testPDFBytesPages(2)}
			provider := newTestProvider(t, runner)
			result, err := renderOffice(t, provider, providerFixture(t, test.file), test.file, test.family, test.mediaType)
			require.NoError(t, err)
			assert.Equal(t, test.family, result.Evidence.Family)
			assert.Equal(t, document.EvidenceUnitGeneric, result.Evidence.UnitKind)
			assert.Equal(t, document.EvidenceDegradedProvenance, result.Evidence.Completeness)
			require.Len(t, result.Evidence.Units, 1)
			assert.Contains(t, result.Evidence.Units[0].Text, "synthetic")
		})
	}
}

func TestProviderFailsRetryablyBeforeQualification(t *testing.T) {
	t.Parallel()
	provider, err := NewProvider(&Runtime{}, ProviderProfile{MaxDocumentBytes: 1 << 20, MaxPages: 50})
	require.NoError(t, err)
	_, err = renderOffice(t, provider, providerFixture(t, "synthetic.doc"), "a.doc", "word", "application/msword")
	var providerError *document.RenditionProviderError
	require.ErrorAs(t, err, &providerError)
	assert.Equal(t, document.RenditionErrorTransient, providerError.Code())
}

func TestProviderRejectsOversizeAndPageOverflow(t *testing.T) {
	t.Parallel()
	content := providerFixture(t, "synthetic.doc")
	small, err := NewProvider(qualifiedRuntime(t, &recordingRunner{identity: testRunnerIdentity}),
		ProviderProfile{MaxDocumentBytes: int64(len(content)) - 1, MaxPages: 5})
	require.NoError(t, err)
	_, err = renderOffice(t, small, content, "a.doc", "word", "application/msword")
	var providerError *document.RenditionProviderError
	require.ErrorAs(t, err, &providerError)
	assert.Equal(t, document.RenditionErrorPolicyRejected, providerError.Code())

	runner := &recordingRunner{identity: testRunnerIdentity, output: flatODF(FlatTextKind, "<p/>"), pdf: testPDFBytesPages(3)}
	few, err := NewProvider(qualifiedRuntime(t, runner), ProviderProfile{MaxDocumentBytes: 1 << 20, MaxPages: 2})
	require.NoError(t, err)
	_, err = renderOffice(t, few, content, "a.doc", "word", "application/msword")
	require.ErrorAs(t, err, &providerError)
	assert.Equal(t, document.RenditionErrorPolicyRejected, providerError.Code())
}

func TestProviderClassifiesConversionFailure(t *testing.T) {
	t.Parallel()
	runner := &recordingRunner{identity: testRunnerIdentity, err: errors.New("sandbox failed")}
	provider := newTestProvider(t, runner)
	_, err := renderOffice(t, provider, providerFixture(t, "synthetic.doc"), "a.doc", "word", "application/msword")
	var providerError *document.RenditionProviderError
	require.ErrorAs(t, err, &providerError)
	assert.Equal(t, document.RenditionErrorTransient, providerError.Code())
}

func TestProviderRejectsUnknownFormat(t *testing.T) {
	t.Parallel()
	provider := newTestProvider(t, &recordingRunner{identity: testRunnerIdentity})
	_, err := renderOffice(t, provider, []byte("plain text, not an office file"), "a.doc", "word", "application/msword")
	var providerError *document.RenditionProviderError
	require.ErrorAs(t, err, &providerError)
	assert.Equal(t, document.RenditionErrorUnsupportedInput, providerError.Code())
}

// The descriptor must cover every limit and the converter contract, so a
// changed limit never reuses an old provider identity.
func TestProviderDescriptorFingerprintTracksLimits(t *testing.T) {
	t.Parallel()
	base, err := ProviderDescriptor(ProviderProfile{MaxDocumentBytes: 1 << 20, MaxPages: 50})
	require.NoError(t, err)
	again, err := ProviderDescriptor(ProviderProfile{MaxDocumentBytes: 1 << 20, MaxPages: 50})
	require.NoError(t, err)
	assert.Equal(t, base.Fingerprint, again.Fingerprint)
	for _, other := range []ProviderProfile{{MaxDocumentBytes: 1 << 19, MaxPages: 50}, {MaxDocumentBytes: 1 << 20, MaxPages: 49}} {
		changed, err := ProviderDescriptor(other)
		require.NoError(t, err)
		assert.NotEqual(t, base.Fingerprint, changed.Fingerprint)
	}
	assert.Equal(t, document.RenditionTrustLocalProcess, base.TrustBoundary)
	_, err = ProviderDescriptor(ProviderProfile{MaxDocumentBytes: 0, MaxPages: 1})
	require.Error(t, err)
}

// Every format the converter admits has a provider capability row with the
// catalog's media type and family, and no row lacks a converter profile.
func TestProviderCapabilitiesMatchRenderProfiles(t *testing.T) {
	t.Parallel()
	descriptor, err := ProviderDescriptor(ProviderProfile{MaxDocumentBytes: 1 << 20, MaxPages: 50})
	require.NoError(t, err)
	type key struct{ family, mediaType string }
	covered := map[key]bool{}
	for _, format := range descriptor.SupportedFormats {
		covered[key{format.MediaFamily, format.MediaType}] = true
	}
	want := map[key]bool{}
	for _, profile := range renderProfiles {
		var found bool
		for _, format := range document.FormatMetadataCatalog() {
			if format.ID != profile.ID {
				continue
			}
			found = true
			family := format.Family
			want[key{family, format.MediaType}] = true
			assert.True(t, covered[key{family, format.MediaType}], "no capability for %s", profile.ID)
		}
		assert.True(t, found, "%s is not in the format catalog", profile.ID)
	}
	assert.Len(t, covered, len(want))
}

// Memory and time limits are transient; the caller may retry them. Any other
// read failure stays a permanent rejection.
func TestProviderPageReadFailureClasses(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name string
		err  error
		code document.RenditionErrorCode
	}{
		{"memory", fmt.Errorf("read: %w", &pdfproduction.RSSLimitError{}), document.RenditionErrorCapacity},
		{"deadline", fmt.Errorf("read: %w", context.DeadlineExceeded), document.RenditionErrorCapacity},
		{"invalid", errors.New("invalid page"), document.RenditionErrorPolicyRejected},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			runner := &recordingRunner{identity: testRunnerIdentity, output: flatODF(FlatTextKind, "<p/>"), pdf: testPDFBytesPages(2)}
			provider := newTestProvider(t, runner)
			provider.readPage = func(context.Context, []byte, int, int64, int) (pdfproduction.PDFTextPage, error) {
				return pdfproduction.PDFTextPage{}, test.err
			}
			_, err := renderOffice(t, provider, providerFixture(t, "synthetic.doc"), "a.doc", "word", "application/msword")
			var providerError *document.RenditionProviderError
			require.ErrorAs(t, err, &providerError)
			assert.Equal(t, test.code, providerError.Code())
			require.ErrorIs(t, err, test.err)
		})
	}
}

func TestProviderRejectsPageCountDisagreement(t *testing.T) {
	t.Parallel()
	runner := &recordingRunner{identity: testRunnerIdentity, output: flatODF(FlatTextKind, "<p/>"), pdf: testPDFBytesPages(2)}
	provider := newTestProvider(t, runner)
	provider.readPage = func(context.Context, []byte, int, int64, int) (pdfproduction.PDFTextPage, error) {
		return pdfproduction.PDFTextPage{Pages: 3, Characters: 6, Text: "sample"}, nil
	}
	_, err := renderOffice(t, provider, providerFixture(t, "synthetic.doc"), "a.doc", "word", "application/msword")
	var providerError *document.RenditionProviderError
	require.ErrorAs(t, err, &providerError)
	assert.Equal(t, document.RenditionErrorPolicyRejected, providerError.Code())
	require.ErrorContains(t, errors.Unwrap(err), "converted PDF page counts disagree")
}
