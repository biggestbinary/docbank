// Package pdfpage reads one PDF page's text layer for rendition providers.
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

// ReadFunc reads one zero-based page. pdfproduction.ReadPDFTextPage is the
// production implementation; tests inject failures.
type ReadFunc func(ctx context.Context, pdf []byte, index int, maxPages int64, maxBytes int) (pdfproduction.PDFTextPage, error)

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

// ReadPage reads the zero-based page and charges its escaped text to remaining.
// Memory-limit and deadline failures are capacity errors a caller may retry;
// other read failures, a page-count disagreement and a spent budget are
// policy rejections. A finished operation reports its own error first.
func (r Reader) ReadPage(ctx context.Context, operation *providerutil.Operation, pdf []byte, index int, remaining *int) (Page, error) {
	page, err := r.Read(ctx, pdf, index, r.MaxPages, min(*remaining, MaxPageTextBytes))
	if err != nil {
		if operationErr := operation.Check(); operationErr != nil {
			return Page{}, operationErr
		}
		code := document.RenditionErrorPolicyRejected
		if _, ok := errors.AsType[*pdfproduction.RSSLimitError](err); ok || errors.Is(err, context.DeadlineExceeded) {
			code = document.RenditionErrorCapacity
		}
		return Page{}, r.Provider.Classified(code, "extract "+r.Subject+" text", err)
	}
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
