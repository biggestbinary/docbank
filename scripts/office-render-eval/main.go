// Command office-render-eval measures, for one checkout, how each Office-family
// format fares through admission and the sandboxed LibreOffice lane.
//
// It uses only APIs that exist before and after the office-render change, so
// the same file builds at the PR base and on the PR branch. Setting the
// optional LocalOffice inspection flag goes through reflection for that reason.
//
//	go run -tags fts5 ./scripts/office-render-eval -fixtures DIR -reps 5 > result.json
//	go run -tags fts5 ./scripts/office-render-eval compare before.json after.json
//
// Run it where LibreOffice and bubblewrap exist (the render-pdf CI image) with
// DOCBANK_TEST_LIBREOFFICE_EXECUTABLE set to soffice.bin. Every fixture is
// synthetic; see make_fixtures.py.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/media"
	"go.kenn.io/docbank/document/ocr"
	"go.kenn.io/docbank/document/renderpdf"
	"go.kenn.io/docbank/internal/pdfproduction"
)

const marker = "cedar 7319"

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

// Row is the measurement for one extension.
type Row struct {
	Extension      string  `json:"extension"`
	AdmittedOther  bool    `json:"admitted_other_provider"`
	ReasonOther    string  `json:"reason_other_provider"`
	AdmittedOffice bool    `json:"admitted_office_provider"`
	ReasonOffice   string  `json:"reason_office_provider"`
	InCatalog      bool    `json:"in_format_catalog"`
	Converted      int     `json:"converted"`
	NonEmptyText   int     `json:"non_empty_text"`
	Pages          int     `json:"pages"`
	Failures       int     `json:"failures"`
	FirstError     string  `json:"first_error,omitempty"`
	P50MS          float64 `json:"p50_ms"`
	P95MS          float64 `json:"p95_ms"`
	Attempts       int     `json:"attempts"`
}

// Result is the whole run.
type Result struct {
	Label   string `json:"label"`
	Commit  string `json:"commit,omitempty"`
	Reps    int    `json:"reps"`
	Rows    []Row  `json:"rows"`
	Runtime string `json:"runtime"`
}

func main() {
	if len(os.Args) == 4 && os.Args[1] == "compare" {
		if err := compare(os.Stdout, os.Args[2], os.Args[3]); err != nil {
			fmt.Fprintln(os.Stderr, "office-render-eval:", err)
			os.Exit(1)
		}
		return
	}
	fixtures := flag.String("fixtures", "document/renderpdf/testdata/office", "directory of synthetic.<ext> fixtures")
	reps := flag.Int("reps", 5, "conversion attempts per fixture")
	label := flag.String("label", "", "run label")
	commit := flag.String("commit", "", "commit under test")
	flag.Parse()
	result, err := run(context.Background(), *fixtures, *reps)
	if err != nil {
		fmt.Fprintln(os.Stderr, "office-render-eval:", err)
		os.Exit(1)
	}
	result.Label, result.Commit = *label, *commit
	if err := json.MarshalWrite(os.Stdout, result, jsontext.WithIndent("  ")); err != nil {
		fmt.Fprintln(os.Stderr, "office-render-eval:", err)
		os.Exit(1)
	}
	fmt.Println()
}

func run(ctx context.Context, fixtures string, reps int) (Result, error) {
	executable := os.Getenv("DOCBANK_TEST_LIBREOFFICE_EXECUTABLE")
	if executable == "" {
		return Result{}, fmt.Errorf("DOCBANK_TEST_LIBREOFFICE_EXECUTABLE is unset")
	}
	content, err := os.ReadFile(executable)
	if err != nil {
		return Result{}, err
	}
	manifest, err := renderpdf.DiscoverRuntime(renderpdf.DefaultRuntimeRoots())
	if err != nil {
		return Result{}, err
	}
	policy, err := renderpdf.NewPolicy(renderpdf.Renderer{
		Executable: executable, ExecutableSHA256: sum(content),
		Runtime: manifest.Files, RuntimeSymlinks: manifest.Symlinks, RuntimeIdentity: manifest.Identity,
	}, renderpdf.DefaultLimits())
	if err != nil {
		return Result{}, err
	}
	catalog := map[string]bool{}
	for _, format := range document.FormatMetadataCatalog() {
		catalog[format.ID] = true
	}
	extensions := make([]string, 0, len(mediaTypes))
	for extension := range mediaTypes {
		extensions = append(extensions, extension)
	}
	sort.Strings(extensions)
	result := Result{Reps: reps, Runtime: manifest.Identity}
	for _, extension := range extensions {
		data, err := os.ReadFile(filepath.Join(fixtures, "synthetic."+extension))
		if err != nil {
			return Result{}, err
		}
		row := Row{Extension: extension, InCatalog: catalog[extension]}
		row.AdmittedOther, row.ReasonOther = inspect(ctx, data, extension, false)
		row.AdmittedOffice, row.ReasonOffice = inspect(ctx, data, extension, true)
		measure(ctx, &row, data, policy, reps)
		result.Rows = append(result.Rows, row)
	}
	return result, nil
}

// inspect runs preflight inspection, with or without the local-converter flag.
// Before the change the flag does not exist, so both runs are identical.
func inspect(ctx context.Context, data []byte, extension string, localOffice bool) (bool, string) {
	policy := media.InspectionPolicy{
		Filename: "synthetic." + extension, DeclaredMediaType: mediaTypes[extension],
		ExpectedBytes: int64(len(data)), ExpectedSHA256: sum(data),
		DescriptorFingerprint: strings.Repeat("a", 64), ProfileFingerprint: strings.Repeat("b", 64),
		DisclosureFingerprint: strings.Repeat("c", 64), InputKind: document.RenditionInputOriginalFile,
		MaxSourceBytes: 32 << 20, MaxExpandedBytes: 128 << 20, MaxEntryBytes: 64 << 20,
		MaxEntries: 10_000, MaxNestingDepth: 1, MaxTextLines: 1_000_000, MaxCharacters: 16 << 20,
		MaxRecords: 1_000, MaxPages: 500, MaxSlides: 500, MaxSheets: 500, MaxCells: 1_000_000,
		MaxSpineItems: 1_000, MaxResources: 10_000,
	}
	if field := reflect.ValueOf(&policy).Elem().FieldByName("LocalOffice"); field.IsValid() && field.CanSet() {
		field.SetBool(localOffice)
	}
	record, err := media.InspectCapability(ctx, bytes.NewReader(data), policy)
	if err != nil {
		return false, "error:" + err.Error()
	}
	return record.Eligible, string(record.Reason)
}

func measure(ctx context.Context, row *Row, data []byte, policy renderpdf.Policy, reps int) {
	var durations []float64
	for range reps {
		row.Attempts++
		started := time.Now()
		pages, text, err := convert(ctx, data, row.Extension, policy)
		elapsed := float64(time.Since(started).Microseconds()) / 1000
		if err != nil {
			row.Failures++
			if row.FirstError == "" {
				row.FirstError = firstLine(err.Error())
			}
			continue
		}
		durations = append(durations, elapsed)
		row.Converted++
		row.Pages = pages
		if strings.Contains(text, marker) {
			row.NonEmptyText++
		}
	}
	row.P50MS, row.P95MS = percentile(durations, 0.50), percentile(durations, 0.95)
}

func convert(ctx context.Context, data []byte, extension string, policy renderpdf.Policy) (int, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	source, err := ocr.NewSource(io.NopCloser(bytes.NewReader(data)), mediaTypes[extension], int64(len(data)), sum(data))
	if err != nil {
		return 0, "", err
	}
	converted, err := renderpdf.Convert(ctx, source, extension, policy)
	if err != nil {
		return 0, "", err
	}
	pages := converted.Receipt().Pages
	var text strings.Builder
	for index := range pages {
		page, err := pdfproduction.ReadPDFTextPage(ctx, converted.PDF(), index, 500, 4_000_000)
		if err != nil {
			return pages, "", err
		}
		text.WriteString(page.Text)
	}
	return pages, text.String(), nil
}

// percentile uses the nearest-rank method; it returns 0 for no samples.
func percentile(samples []float64, fraction float64) float64 {
	if len(samples) == 0 {
		return 0
	}
	sorted := append([]float64(nil), samples...)
	sort.Float64s(sorted)
	rank := int(fraction*float64(len(sorted))+0.999999) - 1
	return sorted[min(max(rank, 0), len(sorted)-1)]
}

func firstLine(value string) string {
	line, _, _ := strings.Cut(value, "\n")
	if len(line) > 120 {
		line = line[:120]
	}
	return line
}

func sum(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}
