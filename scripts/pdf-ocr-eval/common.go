package main

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/ocr"
)

// ocrCalls counts requests that reached the stand-in OCR service.
var ocrCalls atomic.Int64

var errEval = errors.New("synthetic ocr failure")

// pagePNGWidth is the stand-in "image" of a page: a PNG whose width encodes the
// page number, so the stand-in OCR service knows which page it was handed.
const pagePNGOffset = 19

// processor is a stand-in local OCR service with a fixed latency per call. It
// fails the first failures[page] calls for a page with a transient error.
type processor struct {
	failures map[int]int
	mu       sync.Mutex
	calls    map[int]int
}

func newProcessor(failures map[int]int) *processor {
	return &processor{failures: failures, calls: map[int]int{}}
}

func (*processor) Identity() ocr.Identity {
	identity, _ := ocr.NewIdentity("eval-ocr", "synthetic", "rev-1")
	return identity
}

func (p *processor) Process(_ context.Context, source ocr.Source) (ocr.Result, error) {
	data, _ := io.ReadAll(source.Content)
	_ = source.Content.Close()
	page := int(data[pagePNGOffset]) - 8
	ocrCalls.Add(1)
	time.Sleep(ocrLatency)
	p.mu.Lock()
	call := p.calls[page]
	p.calls[page]++
	p.mu.Unlock()
	if call < p.failures[page] {
		return ocr.Result{}, &ocr.ProviderError{Kind: ocr.ErrorTransient, Metrics: ocr.RequestMetrics{Requests: 1}, Cause: errEval}
	}
	return ocr.Result{Metrics: ocr.RequestMetrics{Requests: 1}, Document: document.NormalizedDocument{
		Units: []document.NormalizedUnit{{Text: goldenOCR(page)}},
	}}, nil
}
