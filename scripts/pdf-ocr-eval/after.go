//go:build ocr

package main

import (
	"context"
	"image/color"
	"time"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/media/mediatest"
	"go.kenn.io/docbank/document/pagerender"
	"go.kenn.io/docbank/document/pdftext"
)

const mode = "branch: per-page embedded-text-else-OCR"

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

func (*processor) InternalRetries() int { return 0 }

func newProvider(s scenario) document.RenditionProvider {
	provider, err := pdftext.New(pdftext.Profile{MaxDocumentBytes: 4 << 20, MaxPages: 20, OCR: &pdftext.OCRProfile{
		Renderer: renderer{}, Processor: newProcessor(s.OCRFailures), RetryDelay: time.Millisecond,
	}})
	exitOn(err)
	return provider
}
