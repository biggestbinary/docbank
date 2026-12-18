//go:build linux

package renderpdf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// officeCases maps each synthetic fixture to its declared media type. The
// fixtures are built by scripts/office-render-eval/make_fixtures.py and carry
// only the phrase "docbank synthetic <ext> cedar 7319".
var officeCases = []struct{ id, mediaType string }{
	{"doc", "application/msword"},
	{"docm", "application/vnd.ms-word.document.macroenabled.12"},
	{"odt", "application/vnd.oasis.opendocument.text"},
	{"rtf", "application/rtf"},
	{"xls", "application/vnd.ms-excel"},
	{"ods", "application/vnd.oasis.opendocument.spreadsheet"},
	{"ppt", "application/vnd.ms-powerpoint"},
	{"odp", "application/vnd.oasis.opendocument.presentation"},
	{"vsdx", "application/vnd.ms-visio.drawing.main+xml"},
}

func officeFixture(t *testing.T, name string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", "office", name))
	require.NoError(t, err)
	return content
}

// Every admitted format converts to a PDF inside the sandbox and the receipt
// binds source, normalized document and PDF.
func TestLibreOfficeConvertsEveryOfficeFormat(t *testing.T) {
	policy := realLibreOfficePolicy(t, nil)
	for _, test := range officeCases {
		t.Run(test.id, func(t *testing.T) {
			content := officeFixture(t, "synthetic."+test.id)
			result, err := Convert(t.Context(), testSourceWithMediaType(t, content, test.mediaType), test.id, policy)
			require.NoError(t, err)
			receipt := result.Receipt()
			assert.Equal(t, test.id, receipt.SourceFormat)
			assert.Equal(t, digest(content), receipt.SourceSHA256)
			assert.Positive(t, receipt.Pages)
			assert.NotEmpty(t, receipt.NormalizedSHA256)
		})
	}
}

// A macro payload inside a macro-enabled document is not executed and does not
// reach the normalized flat ODF that the PDF stage reads.
func TestLibreOfficeStripsDOCMMacroPayload(t *testing.T) {
	policy := realLibreOfficePolicy(t, nil)
	runner := &countingRunner{inner: policy.runner}
	policy.runner = runner
	content := officeFixture(t, "synthetic.docm")
	require.Contains(t, string(content), "word/vbaProject.bin", "fixture must carry the macro part")
	result, err := Convert(t.Context(), testSourceWithMediaType(t, content, "application/vnd.ms-word.document.macroenabled.12"), "docm", policy)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, 2, runner.count())
	normalized := string(runner.call(1).Input)
	assert.NotContains(t, normalized, "SYNTHETIC-MACRO-PAYLOAD")
	assert.NotContains(t, normalized, "vbaProject")
	assert.NotContains(t, strings.ToLower(normalized), "<script")
	assert.Contains(t, normalized, "docbank synthetic writer cedar 7319")
}

// The sandbox has no network, so a legacy document that names an outside
// location cannot resolve it; the PDF stage never sees the reference either.
func TestLibreOfficeBlocksExternalReferenceFromLegacyFormats(t *testing.T) {
	policy := realLibreOfficePolicy(t, nil)
	runner := &countingRunner{inner: policy.runner}
	policy.runner = runner
	rtf := []byte(`{\rtf1\ansi{\field{\*\fldinst HYPERLINK "http://127.0.0.1:9/never"}{\fldrslt docbank synthetic link cedar 7319}}}`)
	result, err := Convert(t.Context(), testSourceWithMediaType(t, rtf, "application/rtf"), "rtf", policy)
	if err != nil {
		assert.Nil(t, result)
		return
	}
	for index := range runner.count() {
		for _, result := range []StageResult{runner.results[index]} {
			assert.True(t, result.Attestation.NetworkDisabled, "stage %d ran with network access", index)
		}
	}
	assert.NotContains(t, string(runner.call(1).Input), "127.0.0.1:9")
}

func TestLibreOfficeRuntimeQualifiesRealSandbox(t *testing.T) {
	executable := os.Getenv("DOCBANK_TEST_LIBREOFFICE_EXECUTABLE")
	if executable == "" {
		t.Skip("DOCBANK_TEST_LIBREOFFICE_EXECUTABLE is unset")
	}
	runtime, err := NewRuntime(RuntimeConfig{Executable: executable})
	require.NoError(t, err)
	assert.Equal(t, StatusUnconfigured, runtime.Status())
	require.NoError(t, runtime.Qualify(t.Context()))
	assert.Equal(t, StatusQualified, runtime.Status())
}
