//go:build docbank_eval && pdf_ocr_eval_before

package pdfocreval

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image/color"
	"io"
	"os"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/media/mediatest"
	"go.kenn.io/docbank/document/ocr"
	"go.kenn.io/docbank/document/pdftext"
)

// The base commit has two ways to get page text. pdftext reads the native text
// layer and omits pages without one. A whole-document OCR processor sends every
// page to OCR and fails the document when any page fails. EVAL_BASE=whole-ocr
// emulates the second path over the same stand-in service; the default is the
// first. Only APIs that exist on the base commit are used here.
var mode = func() string {
	if os.Getenv("EVAL_BASE") == "whole-ocr" {
		return "base: whole-document OCR (one failed page fails the document)"
	}
	return "base: native text layer only"
}()

func newProvider(t *testing.T, s scenario, p *processor) document.RenditionProvider {
	t.Helper()
	native, err := pdftext.New(pdftext.Profile{MaxDocumentBytes: 4 << 20, MaxPages: 20})
	require.NoError(t, err)
	if os.Getenv("EVAL_BASE") != "whole-ocr" {
		return native
	}
	return &wholeOCR{RenditionProvider: native, processor: p, layers: s.Pages}
}

type wholeOCR struct {
	document.RenditionProvider
	processor *processor
	layers    []string
}

func (w *wholeOCR) Render(ctx context.Context, upload document.AuthorizedUpload, authorization document.RenditionAuthorization) (document.RenditionResult, error) {
	result, err := w.RenditionProvider.Render(ctx, upload, authorization)
	if err != nil {
		return result, err
	}
	for page := 1; page <= len(w.layers); page++ {
		png := mediatest.PNG(8+page, 8, color.White)
		sum := sha256.Sum256(png)
		source, err := ocr.NewSource(io.NopCloser(bytes.NewReader(png)), "image/png", int64(len(png)), hex.EncodeToString(sum[:]))
		if err != nil {
			return document.RenditionResult{}, err
		}
		recognized, err := w.processor.Process(ctx, source)
		if err != nil {
			// The base OCR client also retries a transient failure once.
			png = mediatest.PNG(8+page, 8, color.White)
			sum = sha256.Sum256(png)
			source, _ = ocr.NewSource(io.NopCloser(bytes.NewReader(png)), "image/png", int64(len(png)), hex.EncodeToString(sum[:]))
			recognized, err = w.processor.Process(ctx, source)
		}
		if err != nil {
			aborted, abortErr := document.NewRenditionProviderError(document.RenditionErrorTransient, 0, errors.New("OCR failed; document aborted"))
			if abortErr != nil {
				return document.RenditionResult{}, abortErr
			}
			return document.RenditionResult{}, aborted
		}
		if w.layers[page-1] == "" {
			result.Evidence.Units = append(result.Evidence.Units, document.SourceEvidenceUnitV1{
				Order: len(result.Evidence.Units), Text: recognized.Document.Units[0].Text,
				Locator: document.SourceEvidenceLocatorV1{Kind: document.EvidenceLocatorPage, IndexOrigin: document.EvidenceIndexOriginOne, Start: int64(page), End: int64(page)},
			})
		}
	}
	slices.SortFunc(result.Evidence.Units, func(a, b document.SourceEvidenceUnitV1) int { return cmp.Compare(a.Locator.Start, b.Locator.Start) })
	for i := range result.Evidence.Units {
		result.Evidence.Units[i].Order = i
	}
	result.Evidence.Omissions = nil
	result.Evidence.Completeness = document.EvidenceComplete
	result.Receipt.Warnings = []string{"machine_ocr"}
	return result, nil
}
