package docling

import (
	_ "embed"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/layout"
	"go.kenn.io/docbank/document/media/mediatest"
	"go.kenn.io/docbank/internal/canonical"
)

// The layout-*.json fixtures are Docling Serve 1.32.0 results for the
// synthetic layout-*.pdf sources and a synthetic scanned PNG, recorded with
// layoutFields; only processing_time and unused Markdown and HTML were cleared.
var (
	//go:embed testdata/layout-scan.json
	layoutScanResult []byte
	//go:embed testdata/layout-table.json
	layoutTableResult []byte
	//go:embed testdata/layout-native.json
	layoutNativeResult []byte
	//go:embed testdata/layout-image.json
	layoutImageResult []byte
	//go:embed testdata/layout-scan.pdf
	layoutScanPDF []byte
	//go:embed testdata/layout-table.pdf
	layoutTablePDF []byte
	//go:embed testdata/layout-native.pdf
	layoutNativePDF []byte
	//go:embed testdata/layout-jpeg.json
	layoutJPEGResult []byte
	//go:embed testdata/layout-scan.png
	layoutScanPNG []byte
	//go:embed testdata/layout-scan.jpg
	layoutScanJPEG []byte
)

// recordedDoclingServe answers the async convert routes with one recorded
// result and records what was submitted.
func recordedDoclingServe(t *testing.T, result []byte, filename string) (string, *atomic.Value) {
	t.Helper()
	submitted := &atomic.Value{}
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch {
		case request.Method == http.MethodPost && request.URL.Path == "/v1/convert/file/async":
			reader, err := request.MultipartReader()
			if !assert.NoError(t, err) {
				return
			}
			fields := map[string][]string{}
			for part, err := reader.NextPart(); err == nil; part, err = reader.NextPart() {
				value, readErr := io.ReadAll(io.LimitReader(part, 1<<10))
				if !assert.NoError(t, readErr) {
					return
				}
				if part.FileName() == "" {
					fields[part.FormName()] = append(fields[part.FormName()], string(value))
				}
			}
			submitted.Store(fields)
			writeJSON(t, response, doclingTask("task-1", "success"))
		case request.Method == http.MethodGet && request.URL.Path == "/v1/result/task-1":
			writeRecordedJSON(t, response, []byte(strings.ReplaceAll(string(result), `"filename": "`+recordedFilename(result)+`"`, `"filename": "`+filename+`"`)))
		case request.URL.Path == "/ready":
			writeJSON(t, response, map[string]string{"status": "ok"})
		default:
			http.NotFound(response, request)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL, submitted
}

func recordedFilename(result []byte) string {
	for _, name := range []string{"scan.pdf", "table.pdf", "native.pdf", "scan.png", "scan.jpg"} {
		if strings.Contains(string(result), `"filename": "`+name+`"`) {
			return name
		}
	}
	return ""
}

func renderLayout(t *testing.T, endpoint string, data []byte, family, mediaType string) document.RenditionResult {
	t.Helper()
	engine, err := NewLayoutEngine(LayoutProfile{Endpoint: endpoint, PollInterval: time.Millisecond}, nil)
	require.NoError(t, err)
	provider, err := layout.New(layout.Profile{Engine: engine})
	require.NoError(t, err)
	upload := mediatest.NewUpload(data, document.AuthorizedUploadMetadata{MediaFamily: family, MediaType: mediaType})
	authorization := mediatest.Authorization(provider.Descriptor(), upload.Metadata())
	authorization.MaxArtifacts, authorization.MaxArtifactBytes = 0, 0
	result, err := document.RenderRendition(t.Context(), provider, upload, authorization)
	require.NoError(t, err)
	return result
}

func TestLayoutEngineReadsAScannedPDFWithMachineOCR(t *testing.T) {
	endpoint, submitted := recordedDoclingServe(t, layoutScanResult, "document.pdf")
	result := renderLayout(t, endpoint, layoutScanPDF, "pdf", "application/pdf")

	require.Len(t, result.Evidence.Units, 1)
	assert.Equal(t, document.EvidenceLocatorPage, result.Evidence.Units[0].Locator.Kind)
	assert.Equal(t, int64(1), result.Evidence.Units[0].Locator.Start)
	assert.Contains(t, result.Evidence.Units[0].Text, "quarterly lantern inventory")
	assert.Equal(t, []string{document.RenditionWarningMachineOCR}, result.Receipt.Warnings)
	fields, ok := submitted.Load().(map[string][]string)
	require.True(t, ok)
	assert.Equal(t, []string{"true"}, fields["do_ocr"])
	assert.Equal(t, []string{"true"}, fields["do_table_structure"])
}

func TestLayoutEngineKeepsTablesOnTheirPage(t *testing.T) {
	endpoint, _ := recordedDoclingServe(t, layoutTableResult, "document.pdf")
	result := renderLayout(t, endpoint, layoutTablePDF, "pdf", "application/pdf")

	require.Len(t, result.Evidence.Units, 1)
	text := result.Evidence.Units[0].Text
	for _, row := range []string{"| Part | Color | Count |", "| Widget | Blue | 12 |", "| Sprocket | Red | 31 |"} {
		assert.Contains(t, text, row)
	}
	assert.Equal(t, document.EvidenceComplete, result.Evidence.Completeness)
}

func TestLayoutEngineLeavesTextLayersUnflagged(t *testing.T) {
	endpoint, _ := recordedDoclingServe(t, layoutNativeResult, "document.pdf")
	result := renderLayout(t, endpoint, layoutNativePDF, "pdf", "application/pdf")

	require.Len(t, result.Evidence.Units, 1)
	assert.Contains(t, result.Evidence.Units[0].Text, "Synthetic native text layer")
	assert.Empty(t, result.Receipt.Warnings)
}

func TestLayoutEngineReadsImages(t *testing.T) {
	endpoint, _ := recordedDoclingServe(t, layoutImageResult, "document.png")
	result := renderLayout(t, endpoint, layoutScanPNG, "image", "image/png")

	require.Len(t, result.Evidence.Units, 1)
	assert.Contains(t, result.Evidence.Units[0].Text, "Synthetic scanned memo")
	assert.Equal(t, []string{document.RenditionWarningMachineOCR}, result.Receipt.Warnings)
}

func TestLayoutEngineReachesOnlyLoopback(t *testing.T) {
	_, err := NewLayoutEngine(LayoutProfile{Endpoint: "http://192.0.2.10:5001"}, nil)
	require.Error(t, err)

	engine, err := NewLayoutEngine(LayoutProfile{Endpoint: "http://127.0.0.1:5001"}, nil)
	require.NoError(t, err)
	assert.True(t, engine.LocalOnly())
	assert.NotContains(t, engine.Identity(), "127.0.0.1", "the deployment is not part of the identity")
}

func TestLayoutEngineReportsReadiness(t *testing.T) {
	endpoint, _ := recordedDoclingServe(t, layoutNativeResult, "document.pdf")
	engine, err := NewLayoutEngine(LayoutProfile{Endpoint: endpoint}, nil)
	require.NoError(t, err)
	require.NoError(t, engine.Ready(t.Context()))

	unready := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(response, "{}")
	}))
	defer unready.Close()
	engine, err = NewLayoutEngine(LayoutProfile{Endpoint: unready.URL}, nil)
	require.NoError(t, err)
	require.Error(t, engine.Ready(t.Context()))
}

// TestLayoutQualifiesDocumentAndImageText is the fixture evidence behind the
// layout provider's text qualification for PDF, PNG and JPEG.
func TestLayoutQualifiesDocumentAndImageText(t *testing.T) {
	descriptor, err := layout.Descriptor(LayoutEngineContract)
	require.NoError(t, err)
	for _, tc := range []struct {
		catalog, family, mediaType, filename, want string
		source, result                             []byte
	}{
		{"pdf", "pdf", "application/pdf", "document.pdf", "| Widget | Blue | 12 |", layoutTablePDF, layoutTableResult},
		{"pdf", "pdf", "application/pdf", "document.pdf", "quarterly lantern inventory", layoutScanPDF, layoutScanResult},
		{"png", "image", "image/png", "document.png", "quarterly lantern inventory", layoutScanPNG, layoutImageResult},
		{"jpeg", "image", "image/jpeg", "document.jpg", "quarterly lantern inventory", layoutScanJPEG, layoutJPEGResult},
	} {
		t.Run(tc.catalog+"/"+tc.want, func(t *testing.T) {
			endpoint, _ := recordedDoclingServe(t, tc.result, tc.filename)
			result := renderLayout(t, endpoint, tc.source, tc.family, tc.mediaType)
			require.NotEmpty(t, result.Evidence.Units)
			assert.Contains(t, result.Evidence.Units[0].Text, tc.want)
			assert.Equal(t, descriptor.Fingerprint, result.Receipt.DescriptorFingerprint)
			_, found := canonical.LookupFormatQualification(canonical.FormatQualificationQuery{
				CatalogID: tc.catalog, Capability: canonical.FormatCapabilityText,
				Evidence: "TestLayoutQualifiesDocumentAndImageText", DescriptorFingerprint: descriptor.Fingerprint,
				InputKind: canonical.FormatInputOriginalFile,
			})
			assert.True(t, found, "layout descriptor %s is absent from the qualification manifest", descriptor.Fingerprint)
		})
	}
}

func TestLayoutEngineKeepsTextOnPagesAPartialTaskReported(t *testing.T) {
	var recorded map[string]any
	require.NoError(t, json.Unmarshal(layoutNativeResult, &recorded))
	recorded["errors"] = []any{map[string]any{"page_no": 1}}
	result, err := json.Marshal(recorded)
	require.NoError(t, err)
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/v1/convert/file/async":
			writeJSON(t, response, doclingTask("task-1", "partial_success"))
		case "/v1/result/task-1":
			writeRecordedJSON(t, response, []byte(strings.ReplaceAll(string(result), `"native.pdf"`, `"document.pdf"`)))
		case "/ready":
			writeJSON(t, response, map[string]string{"status": "ok"})
		default:
			http.NotFound(response, request)
		}
	}))
	defer server.Close()

	rendered := renderLayout(t, server.URL, layoutNativePDF, "pdf", "application/pdf")
	assert.Equal(t, document.EvidencePartial, rendered.Evidence.Completeness)
	require.Len(t, rendered.Evidence.Units, 1)
	assert.Contains(t, rendered.Evidence.Units[0].Text, "Synthetic native text layer")
	assert.Contains(t, rendered.Receipt.Warnings, document.RenditionWarningDegradedProvenance)
}

func TestLayoutEngineThatIsDownIsRetriedNotEscalated(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	endpoint := server.URL
	server.Close()
	engine, err := NewLayoutEngine(LayoutProfile{Endpoint: endpoint}, nil)
	require.NoError(t, err)

	_, err = engine.Analyze(t.Context(), layout.Source{Content: layoutNativePDF, MediaType: "application/pdf", Pages: 1})
	require.Error(t, err)
	var providerErr *document.RenditionProviderError
	require.ErrorAs(t, err, &providerErr)
	assert.Equal(t, document.RenditionErrorTransient, providerErr.Code(), "nothing was submitted, so the job can wait for the engine")
}
