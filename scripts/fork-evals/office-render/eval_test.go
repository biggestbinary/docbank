//go:build docbank_eval && linux

// Package officerendereval measures, for one checkout, how each Office-family
// format fares through admission and the sandboxed LibreOffice lane.
//
// It uses only APIs that exist before and after the office-render change, so
// the same file builds at the PR base and on the PR branch. The optional
// LocalOffice inspection flag is set through reflection for that reason, so no
// before shim is needed.
//
// Run it where LibreOffice and bubblewrap exist (the render-pdf CI image) with
// DOCBANK_TEST_LIBREOFFICE_EXECUTABLE set to soffice.bin; without it the test
// skips. Every fixture is synthetic; see make_fixtures.py.
//
//	EVAL_LABEL=after EVAL_OUT=after.json EVAL_REPS=5 go test -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/office-render
//
// EVAL_FIXTURES overrides the fixture directory. RESULTS.md holds the committed
// before/after summary.
package officerendereval

import (
	"bytes"
	"cmp"
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/media"
	"go.kenn.io/docbank/document/ocr"
	"go.kenn.io/docbank/document/renderpdf"
	"go.kenn.io/docbank/internal/pdfproduction"
	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

const (
	marker          = "cedar 7319"
	defaultFixtures = "../../../document/renderpdf/testdata/office"
	defaultReps     = 5
)

var mediaTypes = map[string]string{
	"doc":  "application/msword",
	"docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	"docm": "application/vnd.ms-word.document.macroenabled.12",
	"odt":  "application/vnd.oasis.opendocument.text",
	"rtf":  "application/rtf",
	"xls":  "application/vnd.ms-excel",
	"ods":  "application/vnd.oasis.opendocument.spreadsheet",
	"ppt":  "application/vnd.ms-powerpoint",
	"odp":  "application/vnd.oasis.opendocument.presentation",
	"vsd":  "application/vnd.visio",
	"vsdx": "application/vnd.ms-visio.drawing.main+xml",
}

func TestEval(t *testing.T) {
	executable := os.Getenv("DOCBANK_TEST_LIBREOFFICE_EXECUTABLE")
	if executable == "" {
		t.Skip("set DOCBANK_TEST_LIBREOFFICE_EXECUTABLE to soffice.bin to run the Office render eval")
	}
	fixtures := cmp.Or(os.Getenv("EVAL_FIXTURES"), defaultFixtures)
	reps := defaultReps
	if value := os.Getenv("EVAL_REPS"); value != "" {
		var err error
		reps, err = strconv.Atoi(value)
		require.NoError(t, err)
	}
	content, err := os.ReadFile(executable)
	require.NoError(t, err)
	manifest, err := renderpdf.DiscoverRuntime(t.Context(), renderpdf.DefaultRuntimeRoots())
	require.NoError(t, err)
	policy, err := renderpdf.NewPolicy(renderpdf.Renderer{
		Executable: executable, ExecutableSHA256: evalkit.SHA256Hex(content),
		Runtime: manifest.Files, RuntimeSymlinks: manifest.Symlinks, RuntimeIdentity: manifest.Identity,
	}, renderpdf.DefaultLimits())
	require.NoError(t, err)

	catalog := map[string]bool{}
	for _, format := range document.FormatMetadataCatalog() {
		catalog[format.ID] = true
	}
	extensions := make([]string, 0, len(mediaTypes))
	for extension := range mediaTypes {
		extensions = append(extensions, extension)
	}
	slices.Sort(extensions)

	result := evalkit.NewResult()
	for _, extension := range extensions {
		data, err := os.ReadFile(filepath.Join(fixtures, "synthetic."+extension))
		require.NoError(t, err)
		group := result.Group("." + extension)
		group["in_format_catalog"] = evalkit.Bool(catalog[extension])
		other, otherReason := inspect(t.Context(), t, data, extension, false)
		office, officeReason := inspect(t.Context(), t, data, extension, true)
		group["admitted_other_provider"] = evalkit.Bool(other)
		group["admitted_office_provider"] = evalkit.Bool(office)
		attrs := map[string]string{"reason_other_provider": otherReason, "reason_office_provider": officeReason}
		measure(t.Context(), group, attrs, data, extension, policy, reps)
		result.AddSample("synthetic."+extension, attrs)
	}
	result.Report(t)
}

// inspect runs preflight inspection, with or without the local-converter flag.
// Before the change the flag does not exist, so both runs are identical.
func inspect(ctx context.Context, t *testing.T, data []byte, extension string, localOffice bool) (bool, string) {
	t.Helper()
	policy := evalkit.InspectionPolicy("synthetic."+extension, mediaTypes[extension], data)
	if field := reflect.ValueOf(&policy).Elem().FieldByName("LocalOffice"); field.IsValid() && field.CanSet() {
		field.SetBool(localOffice)
	}
	record, err := media.InspectCapability(ctx, bytes.NewReader(data), policy)
	if err != nil {
		return false, "error:" + err.Error()
	}
	return record.Eligible, string(record.Reason)
}

// measure converts one fixture reps times and records counts and timings.
func measure(ctx context.Context, group evalkit.Group, attrs map[string]string, data []byte, extension string, policy renderpdf.Policy, reps int) {
	for _, counter := range []string{"attempts", "converted", "non_empty_text", "failures", "pages"} {
		group[counter] = 0
	}
	var durations []float64
	for range reps {
		group["attempts"]++
		started := time.Now()
		pages, text, err := convert(ctx, data, extension, policy)
		elapsed := float64(time.Since(started).Microseconds()) / 1000
		if err != nil {
			group["failures"]++
			if _, seen := attrs["first_error"]; !seen {
				attrs["first_error"] = firstLine(err.Error())
			}
			continue
		}
		durations = append(durations, elapsed)
		group["converted"]++
		group["pages"] = float64(pages)
		if strings.Contains(text, marker) {
			group["non_empty_text"]++
		}
	}
	group["p50_ms"], group["p95_ms"] = evalkit.Percentile(durations, 0.50), evalkit.Percentile(durations, 0.95)
}

func convert(ctx context.Context, data []byte, extension string, policy renderpdf.Policy) (int, string, error) {
	// The conversion runs LibreOffice in a sandbox, so this bounds a hung run.
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	source, err := ocr.NewSource(io.NopCloser(bytes.NewReader(data)), mediaTypes[extension], int64(len(data)), evalkit.SHA256Hex(data))
	if err != nil {
		return 0, "", err
	}
	converted, err := renderpdf.Convert(ctx, source, extension, policy)
	if err != nil {
		return 0, "", err
	}
	pages := converted.Receipt().Pages
	text, err := convertedText(ctx, converted.PDF(), pages)
	return pages, text, err
}

// convertedText joins the text layer of every converted page.
func convertedText(ctx context.Context, pdf []byte, pages int) (string, error) {
	var text strings.Builder
	for read := 0; read < pages; {
		err := pdfproduction.ReadPDFTextPages(ctx, pdf, read, 500, 4_000_000, func(page pdfproduction.PDFTextPage) (int, error) {
			text.WriteString(page.Text)
			read++
			return 4_000_000, nil
		})
		if err != nil {
			return "", err
		}
	}
	return text.String(), nil
}

func firstLine(value string) string {
	line, _, _ := strings.Cut(value, "\n")
	return line[:min(len(line), 120)]
}
