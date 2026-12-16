//go:build docbank_eval

package pdfocreval

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/ocr"
)

var errEval = errors.New("synthetic ocr failure")

// pagePNGOffset locates the width byte of the stand-in "image" of a page: a PNG
// whose width encodes the page number, so the stand-in OCR service knows which
// page it was handed.
const pagePNGOffset = 19

// ocrLatency is the fixed latency of one stand-in OCR request. Scenarios run
// in a synctest bubble, so it advances fake time and the run does not wait.
const ocrLatency = 5 * time.Millisecond

// processor is a stand-in local OCR service with a fixed latency per call. It
// fails the first failures[page] calls for a page with a transient error.
type processor struct {
	failures map[int]int
	mu       sync.Mutex
	calls    map[int]int
	requests int // requests that reached the stand-in service
	retries  int // requests for a page the service already saw, success or not
	latency  time.Duration
}

func newProcessor(failures map[int]int) *processor {
	return &processor{failures: failures, calls: map[int]int{}, latency: ocrLatency}
}

func (*processor) Identity() ocr.Identity {
	identity, _ := ocr.NewIdentity("eval-ocr", "synthetic", "rev-1")
	return identity
}

func (p *processor) Process(ctx context.Context, source ocr.Source) (ocr.Result, error) {
	data, _ := io.ReadAll(source.Content)
	_ = source.Content.Close()
	page := int(data[pagePNGOffset]) - 8
	// Inside a synctest bubble the timer runs on fake time, so the call costs
	// no real wait but still counts toward the simulated duration.
	timer := time.NewTimer(p.latency)
	select {
	case <-timer.C:
	case <-ctx.Done():
		timer.Stop()
		return ocr.Result{}, fmt.Errorf("stand-in OCR canceled: %w", ctx.Err())
	}
	p.mu.Lock()
	p.requests++
	call := p.calls[page]
	p.calls[page]++
	if call > 0 {
		p.retries++
	}
	p.mu.Unlock()
	if call < p.failures[page] {
		return ocr.Result{}, &ocr.ProviderError{Kind: ocr.ErrorTransient, Metrics: ocr.RequestMetrics{Requests: 1}, Cause: errEval}
	}
	return ocr.Result{Metrics: ocr.RequestMetrics{Requests: 1}, Document: document.NormalizedDocument{
		Units: []document.NormalizedUnit{{Text: goldenOCR(page)}},
	}}, nil
}
