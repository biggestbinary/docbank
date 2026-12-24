// Package pdfpage reads a PDF's text layer page by page for rendition providers.
//
// It sits outside providerutil because pdfproduction already imports
// providerutil through pagerender.
package pdfpage

import (
	"context"
	"errors"
	"strings"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/internal/providerutil"
	"go.kenn.io/docbank/internal/pdfproduction"
)

// MaxPageTextBytes caps the text one page read may return.
const MaxPageTextBytes = 4_000_000

// ReadFunc visits consecutive zero-based pages from first until its lease
// ends. pdfproduction.ReadPDFTextPages is the production implementation;
// tests inject failures.
type ReadFunc func(ctx context.Context, pdf []byte, first int, maxPages int64, maxBytes int, visit func(pdfproduction.PDFTextPage) (int, error)) error

// Reader reads and classifies pages of one PDF for one provider.
type Reader struct {
	Provider providerutil.Provider
	Read     ReadFunc
	// Subject names the PDF in error messages, such as "PDF" or "converted PDF".
	Subject string
	// OutputLimitMessage is the rejection message for a spent byte budget.
	OutputLimitMessage string
	// Pages is the page count the caller admitted; every read must agree.
	Pages    int64
	MaxPages int64
}

// Page is one page's outcome: Text holds escaped text, or Omission names why
// the page has none (no_text_layer or no_readable_text).
type Page struct {
	Text     string
	Omission string
	Locator  document.SourceEvidenceLocatorV1
}

// ReadPages reads every page in order, charges escaped text to remaining, and
// passes each zero-based page to visit. Memory-limit and deadline failures are
// capacity errors a caller may retry; other read failures, a page-count
// disagreement and a spent budget are policy rejections. A finished operation
// reports its own error first.
func (r Reader) ReadPages(ctx context.Context, operation *providerutil.Operation, pdf []byte, remaining *int, visit func(index int, page Page) error) error {
	index := 0
	classify := func(raw pdfproduction.PDFTextPage) (int, error) {
		page, err := r.classify(raw, index, remaining)
		if err == nil {
			err = visit(index, page)
		}
		if err != nil {
			return 0, err
		}
		index++
		return min(*remaining, MaxPageTextBytes), nil
	}
	for index < int(r.Pages) {
		err := r.Read(ctx, pdf, index, r.MaxPages, min(*remaining, MaxPageTextBytes), classify)
		if err == nil {
			continue
		}
		if operationErr := operation.Check(); operationErr != nil {
			return operationErr
		}
		if refusal, ok := errors.AsType[*document.RenditionProviderError](err); ok {
			return refusal
		}
		code := document.RenditionErrorPolicyRejected
		if _, ok := errors.AsType[*pdfproduction.RSSLimitError](err); ok || errors.Is(err, context.DeadlineExceeded) {
			code = document.RenditionErrorCapacity
		}
		return r.Provider.Classified(code, "extract "+r.Subject+" text", err)
	}
	return nil
}

func (r Reader) classify(page pdfproduction.PDFTextPage, index int, remaining *int) (Page, error) {
	if int64(page.Pages) != r.Pages {
		return Page{}, r.reject(r.Subject + " page counts disagree")
	}
	result := Page{Locator: document.SourceEvidenceLocatorV1{Kind: document.EvidenceLocatorPage,
		IndexOrigin: document.EvidenceIndexOriginOne, Start: int64(index + 1), End: int64(index + 1)}}
	switch {
	case page.Characters == 0:
		result.Omission = "no_text_layer"
	case strings.TrimSpace(page.Text) == "":
		result.Omission = "no_readable_text"
	default:
		result.Text = document.EscapeRenditionText(page.Text)
		if len(result.Text) > *remaining {
			return Page{}, r.reject(r.OutputLimitMessage)
		}
		*remaining -= len(result.Text)
	}
	return result, nil
}

func (r Reader) reject(message string) error {
	return r.Provider.Classified(document.RenditionErrorPolicyRejected, message, nil)
}
