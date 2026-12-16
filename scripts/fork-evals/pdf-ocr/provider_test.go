//go:build docbank_eval && !pdf_ocr_eval_before

package pdfocreval

import (
	"context"
	"image/color"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/media/mediatest"
	"go.kenn.io/docbank/document/pagerender"
	"go.kenn.io/docbank/document/pdftext"
)

const mode = "per-page embedded-text-else-OCR"

// renderer is a stand-in that returns a tiny PNG whose width encodes the page.
type renderer struct{}

func (renderer) Fingerprint() string { return "eval-renderer" }
func (renderer) RenderPages(_ context.Context, _ []byte, _ document.PageSource, pages []int, _ float64) ([]pagerender.RenderedPage, error) {
	out := make([]pagerender.RenderedPage, len(pages))
	for i, page := range pages {
		out[i] = pagerender.RenderedPage{Page: page, PNG: mediatest.PNG(8+page, 8, color.White)}
	}
	return out, nil
}

// LocalOnly marks the stand-in service as local, as the OCR profile requires.
func (*processor) LocalOnly() bool { return true }

func (*processor) PolicyFingerprint() string { return "eval-policy" }

// InternalRetries keeps the stand-in compiling against a base whose
// ocr.LocalProcessor still has it; the interface on this branch ignores it.
func (*processor) InternalRetries() int { return 0 }

func newProvider(t *testing.T, s scenario, p *processor) document.RenditionProvider {
	t.Helper()
	provider, err := pdftext.New(pdftext.Profile{MaxDocumentBytes: 4 << 20, MaxPages: 20, OCR: &pdftext.OCRProfile{
		Renderer: renderer{}, Processor: p, RetryDelay: time.Millisecond,
	}})
	require.NoError(t, err)
	return provider
}
