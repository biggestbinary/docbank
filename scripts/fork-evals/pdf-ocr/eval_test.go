//go:build docbank_eval

// Package pdfocreval measures per-page PDF text extraction over a synthetic
// document set: pages with a text layer, image-only pages, a page whose OCR
// fails once, and a page whose OCR always fails.
//
// Run it on the base commit and on the branch, and compare the results:
//
//	EVAL_LABEL=after  EVAL_OUT=after.json  go test -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/pdf-ocr
//	EVAL_LABEL=before EVAL_OUT=before.json go test -tags "fts5 docbank_eval pdf_ocr_eval_before" -run TestEval ./scripts/fork-evals/pdf-ocr
//	EVAL_BASE=whole-ocr EVAL_LABEL=before-whole-ocr EVAL_OUT=before-whole.json go test -tags "fts5 docbank_eval pdf_ocr_eval_before" -run TestEval ./scripts/fork-evals/pdf-ocr
//	go run -tags docbank_eval ./scripts/fork-evals/internal/evalkit/cmd/evalcompare before.json after.json
//
// The refactor comparison for the single-attempt OCR option runs this eval on
// the PR base and on the branch. The base needs an InternalRetries method on
// the stand-in processor (the old ocr.LocalProcessor interface); add
// `func (*processor) InternalRetries() int { return 0 }` in a scratch file there.
//
// The pdf_ocr_eval_before tag swaps provider_test.go, which needs
// pdftext.OCRProfile, for a shim that uses only base-commit APIs. RESULTS.md
// holds the committed before/after summary.
//
// It needs no model, network or rasterizer: a stand-in renderer and a stand-in
// local OCR service replace them, so only the extraction logic is measured.
// Every text is made of invented pseudo-words. Each scenario runs in a synctest
// bubble, so the stand-in latency is fake time and sim_ms_per_page is exact
// and repeatable: it counts OCR requests and retry delays, not host speed.
package pdfocreval

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/media/mediatest"
	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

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

func TestEval(t *testing.T) {
	result := evalkit.NewResult()
	result.AddSample("mode", map[string]string{"mode": mode})
	summary := result.Group("summary")
	for _, s := range scenarios() {
		outcome := run(t, s)
		group := result.Group(s.Name)
		for key, value := range outcome.metrics {
			group[key] = value
			if key != "pages" && key != "text_recall" && key != "sim_ms_per_page" {
				summary[key] += value
			}
		}
		summary["text_recall"] += outcome.metrics["text_recall"]
		summary["sim_ms_per_page"] += outcome.metrics["sim_ms_per_page"]
		summary["documents"]++
		result.AddSample(s.Name, map[string]string{"warnings": outcome.warnings, "error": outcome.err})
	}
	summary["mean_text_recall"] = evalkit.Round(summary["text_recall"] / summary["documents"])
	summary["mean_sim_ms_per_page"] = evalkit.Round(summary["sim_ms_per_page"] / summary["documents"])
	delete(summary, "text_recall")
	delete(summary, "sim_ms_per_page")
	result.Report(t)
}

type outcome struct {
	metrics  evalkit.Group
	warnings string
	err      string
}

func run(t *testing.T, s scenario) outcome {
	t.Helper()
	var out outcome
	synctest.Test(t, func(t *testing.T) {
		out = runScenario(t.Context(), t, s)
	})
	return out
}

func runScenario(ctx context.Context, t *testing.T, s scenario) outcome {
	t.Helper()
	proc := newProcessor(s.OCRFailures)
	provider := newProvider(t, s, proc)
	upload := mediatest.NewUpload(mediatest.PDFTextPages(s.Pages, false), document.AuthorizedUploadMetadata{Filename: "source.pdf", MediaFamily: "pdf", MediaType: "application/pdf"})
	authorization := mediatest.Authorization(provider.Descriptor(), upload.Metadata())
	authorization.AllowedArtifactRoles = []document.EvidenceArtifactRole{document.EvidenceArtifactStructured}
	authorization.MaxArtifacts, authorization.MaxArtifactBytes = 1, 1<<16
	started := time.Now()
	rendition, err := document.RenderRendition(ctx, provider, upload, authorization)
	metrics := evalkit.Group{
		"pages": float64(len(s.Pages)), "aborted": 0, "pages_with_text": 0, "placeholder_pages": 0,
		"omitted_pages": 0, "ocr_requests": float64(proc.requests), "ocr_retries": 0, "pages_recovered": 0, "text_recall": 0,
		"sim_ms_per_page": evalkit.Round(float64(time.Since(started).Microseconds()) / 1000 / float64(len(s.Pages))),
	}
	if err != nil {
		metrics["aborted"] = 1
		return outcome{metrics: metrics, err: err.Error()}
	}
	text := make(map[int]string)
	for _, unit := range rendition.Evidence.Units {
		text[int(unit.Locator.Start)] = unit.Text
		if strings.HasPrefix(unit.Text, "[OCR failed for page") {
			metrics["placeholder_pages"]++
		}
	}
	metrics["ocr_retries"] = float64(rendition.Receipt.Usage.Retries)
	for i, layer := range s.Pages {
		if layer == "" && text[i+1] != "" && !strings.HasPrefix(text[i+1], "[OCR failed for page") {
			metrics["pages_recovered"]++
		}
	}
	metrics["omitted_pages"] = float64(len(rendition.Evidence.Omissions))
	metrics["pages_with_text"] = float64(len(text)) - metrics["placeholder_pages"]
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
	metrics["text_recall"] = evalkit.Round(float64(found) / float64(max(total, 1)))
	warnings := strings.Join(rendition.Receipt.Warnings, ",")
	if warnings == "" {
		warnings = "-"
	}
	return outcome{metrics: metrics, warnings: warnings}
}
