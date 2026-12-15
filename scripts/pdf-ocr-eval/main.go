// Command pdf-ocr-eval measures per-page PDF text extraction over a synthetic
// document set: pages with a text layer, image-only pages, a page whose OCR
// fails once, and a page whose OCR always fails.
//
// Run it on the base commit and on the branch, and compare the output:
//
//	go run -tags fts5 ./scripts/pdf-ocr-eval                      # base: native text layer only
//	EVAL_BASE=whole-ocr go run -tags fts5 ./scripts/pdf-ocr-eval  # base: whole-document OCR
//	go run -tags fts5,ocr ./scripts/pdf-ocr-eval                  # branch: per-page OCR fallback
//
// On the base commit only the default build (before.go) compiles, because
// after.go needs pdftext.OCRProfile. Copy this directory to a base checkout to
// run it there. Add -json for machine-readable output.
//
// It needs no model, network or rasterizer: a stand-in renderer and a stand-in
// local OCR service replace them, so only the extraction logic is measured.
// Every text is made of invented pseudo-words.
package main

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"strings"
	"time"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/media/mediatest"
)

const ocrLatency = 5 * time.Millisecond

// scenario is one synthetic document. A page's text is empty for an image-only
// page; its golden is the text a reader would see on that page.
type scenario struct {
	Name    string   `json:"name"`
	Pages   []string `json:"-"` // embedded text layer; "" means image-only
	Goldens []string `json:"-"` // text a reader sees on each page
	// OCRFailures maps a one-based page to the number of leading OCR attempts
	// that fail transiently; a value of 99 means the page always fails.
	OCRFailures map[int]int `json:"-"`
}

func goldenOCR(page int) string { return fmt.Sprintf("zorble %d quistan velmo %d", page, page*7) }

func scenarios() []scenario {
	native := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("plinth %d marrow tessa %d", i+1, (i+1)*3)
		}
		return out
	}
	mix := func(layout string) (pages, goldens []string) {
		for i, kind := range layout {
			if kind == 'T' {
				text := fmt.Sprintf("plinth %d marrow tessa %d", i+1, (i+1)*3)
				pages, goldens = append(pages, text), append(goldens, text)
			} else {
				pages, goldens = append(pages, ""), append(goldens, goldenOCR(i+1))
			}
		}
		return
	}
	var out []scenario
	add := func(name, layout string, failures map[int]int) {
		pages, goldens := mix(layout)
		out = append(out, scenario{Name: name, Pages: pages, Goldens: goldens, OCRFailures: failures})
	}
	out = append(out, scenario{Name: "text-only", Pages: native(3), Goldens: native(3)})
	add("mixed", "TIT", nil)
	add("mixed-transient-once", "TII", map[int]int{2: 1})
	add("mixed-permanent-failure", "TII", map[int]int{3: 99})
	add("scan-only", "IIII", nil)
	add("scan-only-one-bad-page", "IIII", map[int]int{2: 99})
	return out
}

type scenarioResult struct {
	Name         string  `json:"name"`
	Pages        int     `json:"pages"`
	Aborted      bool    `json:"aborted"`
	Error        string  `json:"error,omitempty"`
	PagesWithTxt int     `json:"pages_with_text"`
	Placeholders int     `json:"placeholder_pages"`
	Omitted      int     `json:"omitted_pages"`
	OCRCalls     int64   `json:"ocr_requests"`
	Recall       float64 `json:"text_recall"`
	Warnings     string  `json:"warnings"`
	MillisPerPg  float64 `json:"ms_per_page"`
}

type report struct {
	Mode      string           `json:"mode"`
	Scenarios []scenarioResult `json:"scenarios"`
	Summary   struct {
		Documents    int     `json:"documents"`
		Aborted      int     `json:"documents_aborted"`
		Recall       float64 `json:"mean_text_recall"`
		Placeholders int     `json:"placeholder_pages"`
		Omitted      int     `json:"omitted_pages"`
		OCRCalls     int64   `json:"ocr_requests"`
		MillisPerPg  float64 `json:"mean_ms_per_page"`
	} `json:"summary"`
}

func main() {
	rep := report{Mode: mode}
	for _, s := range scenarios() {
		rep.Scenarios = append(rep.Scenarios, run(s))
	}
	for _, r := range rep.Scenarios {
		rep.Summary.Documents++
		if r.Aborted {
			rep.Summary.Aborted++
		}
		rep.Summary.Recall += r.Recall
		rep.Summary.Placeholders += r.Placeholders
		rep.Summary.Omitted += r.Omitted
		rep.Summary.OCRCalls += r.OCRCalls
		rep.Summary.MillisPerPg += r.MillisPerPg
	}
	rep.Summary.Recall = round(rep.Summary.Recall / float64(rep.Summary.Documents))
	rep.Summary.MillisPerPg = round(rep.Summary.MillisPerPg / float64(rep.Summary.Documents))
	if len(os.Args) > 1 && os.Args[1] == "-json" {
		encoded, err := json.Marshal(rep)
		exitOn(err)
		fmt.Println(string(encoded))
		return
	}
	fmt.Printf("mode: %s\n\n", rep.Mode)
	fmt.Printf("%-26s %5s %7s %6s %11s %7s %5s %7s  %s\n", "scenario", "pages", "aborted", "text", "placeholder", "omitted", "ocr", "recall", "warnings")
	for _, r := range rep.Scenarios {
		fmt.Printf("%-26s %5d %7v %6d %11d %7d %5d %7.3f  %s\n", r.Name, r.Pages, r.Aborted, r.PagesWithTxt, r.Placeholders, r.Omitted, r.OCRCalls, r.Recall, r.Warnings)
	}
	s := rep.Summary
	fmt.Printf("\ndocuments=%d aborted=%d mean_recall=%.3f placeholders=%d omitted=%d ocr_requests=%d mean_ms_per_page=%.2f\n",
		s.Documents, s.Aborted, s.Recall, s.Placeholders, s.Omitted, s.OCRCalls, s.MillisPerPg)
}

func run(s scenario) scenarioResult {
	result := scenarioResult{Name: s.Name, Pages: len(s.Pages)}
	provider := newProvider(s)
	upload := mediatest.NewUpload(mediatest.PDFTextPages(s.Pages, false), document.AuthorizedUploadMetadata{Filename: "source.pdf", MediaFamily: "pdf", MediaType: "application/pdf"})
	authorization := mediatest.Authorization(provider.Descriptor(), upload.Metadata())
	authorization.AllowedArtifactRoles = []document.EvidenceArtifactRole{document.EvidenceArtifactStructured}
	authorization.MaxArtifacts, authorization.MaxArtifactBytes = 1, 1<<16
	ocrCalls.Store(0)
	started := time.Now()
	rendition, err := document.RenderRendition(context.Background(), provider, upload, authorization)
	result.MillisPerPg = round(float64(time.Since(started).Microseconds()) / 1000 / float64(len(s.Pages)))
	result.OCRCalls = ocrCalls.Load()
	if err != nil {
		result.Aborted, result.Error = true, err.Error()
		return result
	}
	text := make(map[int]string)
	for _, unit := range rendition.Evidence.Units {
		page := int(unit.Locator.Start)
		text[page] = unit.Text
		if strings.HasPrefix(unit.Text, "[OCR failed for page") {
			result.Placeholders++
		}
	}
	result.Omitted = len(rendition.Evidence.Omissions)
	result.PagesWithTxt = len(text) - result.Placeholders
	// Recall: the share of golden words found on the right page.
	var found, total int
	for i, golden := range s.Goldens {
		page := strings.ToLower(text[i+1])
		for word := range strings.FieldsSeq(strings.ToLower(golden)) {
			total++
			if strings.Contains(page, word) {
				found++
			}
		}
	}
	result.Recall = round(float64(found) / float64(max(total, 1)))
	result.Warnings = strings.Join(rendition.Receipt.Warnings, ",")
	if result.Warnings == "" {
		result.Warnings = "-"
	}
	return result
}

func round(v float64) float64 { return float64(int(v*1000+0.5)) / 1000 }

func exitOn(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
