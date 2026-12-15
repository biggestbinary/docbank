package pdftext

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"image/color"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/glmocr"
	"go.kenn.io/docbank/document/media/mediatest"
	"go.kenn.io/docbank/document/ocr"
	"go.kenn.io/docbank/document/pagerender"
)

// fakeRenderer returns a distinct synthetic PNG per page and records requests.
type fakeRenderer struct {
	mu        sync.Mutex
	requested [][]int
	failPages map[int]bool
	err       error
}

func (r *fakeRenderer) Fingerprint() string { return strings.Repeat("a", 64) }

func (r *fakeRenderer) RenderPages(_ context.Context, _ []byte, _ document.PageSource, pages []int, _ float64) ([]pagerender.RenderedPage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requested = append(r.requested, append([]int(nil), pages...))
	if r.err != nil {
		return nil, r.err
	}
	out := make([]pagerender.RenderedPage, len(pages))
	for i, page := range pages {
		out[i] = pagerender.RenderedPage{Page: page, PNG: mediatest.PNG(8+page, 8, color.White)}
		if r.failPages[page] {
			out[i].PNG, out[i].Err = nil, pagerender.ErrInvalidOutput
		}
	}
	return out, nil
}

func (r *fakeRenderer) renderedPages() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	var all []int
	for _, batch := range r.requested {
		all = append(all, batch...)
	}
	return all
}

// fakeProcessor decodes the page from the synthetic PNG width and scripts the
// outcome of each attempt.
type fakeProcessor struct {
	mu       sync.Mutex
	attempts map[int]int
	script   map[int][]error // errors per attempt; nil entry or missing means success
	local    bool
	delay    time.Duration
	policy   string
	// internalRetries is what the fake reports about its own retry budget.
	internalRetries int
}

func newFakeProcessor(script map[int][]error) *fakeProcessor {
	return &fakeProcessor{attempts: map[int]int{}, script: script, local: true}
}

func (p *fakeProcessor) Identity() ocr.Identity {
	identity, _ := ocr.NewIdentity("fake-ocr", "synthetic-model", "rev-1")
	return identity
}

func (p *fakeProcessor) LocalOnly() bool { return p.local }

func (p *fakeProcessor) PolicyFingerprint() string {
	if p.policy != "" {
		return p.policy
	}
	return strings.Repeat("b", 64)
}

func (p *fakeProcessor) InternalRetries() int { return p.internalRetries }

func (p *fakeProcessor) Process(ctx context.Context, source ocr.Source) (ocr.Result, error) {
	data := make([]byte, 0, source.Size)
	buffer := make([]byte, 4096)
	for {
		n, err := source.Content.Read(buffer)
		data = append(data, buffer[:n]...)
		if err != nil {
			break
		}
	}
	_ = source.Content.Close()
	// mediatest.PNG writes the width as a big-endian uint32 at offset 16.
	page := int(data[19]) - 8
	p.mu.Lock()
	attempt := p.attempts[page]
	p.attempts[page]++
	steps := p.script[page]
	p.mu.Unlock()
	if p.delay > 0 {
		select {
		case <-time.After(p.delay):
		case <-ctx.Done():
			return ocr.Result{}, &ocr.ProviderError{Kind: ocr.ErrorTransient, Cause: ctx.Err()}
		}
	}
	if attempt < len(steps) && steps[attempt] != nil {
		return ocr.Result{}, steps[attempt]
	}
	return ocr.Result{Metrics: ocr.RequestMetrics{Requests: 1}, Document: document.NormalizedDocument{
		Units: []document.NormalizedUnit{{Text: fmt.Sprintf("synthetic ocr text page %d", page)}},
	}}, nil
}

func (p *fakeProcessor) attemptsFor(page int) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.attempts[page]
}

func transient() error {
	return &ocr.ProviderError{Kind: ocr.ErrorTransient, Metrics: ocr.RequestMetrics{Requests: 1}, Cause: errors.New("synthetic transient")}
}

func rejectedOCR() error {
	return &ocr.ProviderError{Kind: ocr.ErrorRejected, Metrics: ocr.RequestMetrics{Requests: 1}, Cause: errors.New("synthetic rejection")}
}

func newOCRProvider(t *testing.T, renderer PageRenderer, processor ocr.LocalProcessor) *Provider {
	t.Helper()
	p, err := New(Profile{MaxDocumentBytes: 4 << 20, MaxPages: 10, OCR: &OCRProfile{
		Renderer: renderer, Processor: processor, RetryDelay: time.Millisecond, PageTimeout: 5 * time.Second,
	}})
	require.NoError(t, err)
	return p
}

func renderMixed(t *testing.T, p *Provider, pages []string) document.RenditionResult {
	t.Helper()
	upload := newTestUpload(mediatest.PDFTextPages(pages, false))
	authorization := mediatest.Authorization(p.Descriptor(), upload.Metadata())
	authorization.AllowedArtifactRoles = []document.EvidenceArtifactRole{document.EvidenceArtifactStructured}
	authorization.MaxArtifacts, authorization.MaxArtifactBytes = 1, 1<<16
	result, err := document.RenderRendition(t.Context(), p, upload, authorization)
	require.NoError(t, err)
	return result
}

func provenance(t *testing.T, result document.RenditionResult) EvidenceV1 {
	t.Helper()
	require.Len(t, result.Artifacts, 1)
	var value EvidenceV1
	require.NoError(t, jsonUnmarshal(result.Artifacts[0].Payload, &value))
	return value
}

func TestOCRMixedDocumentNativeThenRetryThenPlaceholder(t *testing.T) {
	renderer := &fakeRenderer{}
	// Page 2 succeeds after one transient failure; page 3 fails both attempts.
	processor := newFakeProcessor(map[int][]error{2: {transient()}, 3: {transient(), transient()}})
	p := newOCRProvider(t, renderer, processor)

	result := renderMixed(t, p, []string{"synthetic native text", "", ""})

	require.Equal(t, []int{2, 3}, renderer.renderedPages(), "native page 1 is never rasterized")
	require.Equal(t, 2, processor.attemptsFor(2))
	require.Equal(t, 2, processor.attemptsFor(3), "one retry only")
	require.Len(t, result.Evidence.Units, 3)
	require.Contains(t, result.Evidence.Units[0].Text, "synthetic")
	require.Equal(t, "synthetic ocr text page 2", result.Evidence.Units[1].Text)
	require.Equal(t, "[OCR failed for page 3]", result.Evidence.Units[2].Text)
	for i, unit := range result.Evidence.Units {
		require.Equal(t, int64(i+1), unit.Locator.Start, "page locator is preserved")
	}
	require.Empty(t, result.Evidence.Omissions)
	require.Equal(t, []string{WarningMachineOCR, WarningPartialOCRFailure, WarningDegradedProvenance}, result.Receipt.Warnings)
	require.Equal(t, int64(1+2+2), result.Receipt.Usage.Requests)
	require.Equal(t, int64(2), result.Receipt.Usage.Retries)

	evidence := provenance(t, result)
	require.Equal(t, EvidenceContractV1, evidence.ContractVersion)
	require.Equal(t, []int{3}, evidence.FailedOCRPages)
	require.Equal(t, []PageProvenanceV1{{1, ProvenanceNativeText}, {2, ProvenanceOCR}, {3, ProvenanceOCRFailedPlaceholder}}, evidence.Pages)
	require.Len(t, result.Evidence.Artifacts, 1)
}

func TestOCRNormalizesIntoRendition(t *testing.T) {
	p := newOCRProvider(t, &fakeRenderer{}, newFakeProcessor(map[int][]error{3: {rejectedOCR()}}))
	result := renderMixed(t, p, []string{"synthetic native text", "", ""})
	_, err := document.NormalizeEvidenceV1(result.Evidence, mustEvidencePolicy(t))
	require.NoError(t, err)
}

func TestOCRSuccessWithoutFailuresIsCompleteWithMachineWarning(t *testing.T) {
	p := newOCRProvider(t, &fakeRenderer{}, newFakeProcessor(nil))
	result := renderMixed(t, p, []string{"", "synthetic native text"})
	require.Equal(t, document.EvidenceComplete, result.Evidence.Completeness)
	require.Equal(t, []string{WarningMachineOCR}, result.Receipt.Warnings)
	require.Equal(t, int64(2), result.Receipt.Usage.Requests)
	require.Zero(t, result.Receipt.Usage.Retries)
	require.Equal(t, []int{}, provenance(t, result).FailedOCRPages)
}

func TestOCRNeverRunsWhenEveryPageHasText(t *testing.T) {
	renderer := &fakeRenderer{}
	processor := newFakeProcessor(nil)
	p := newOCRProvider(t, renderer, processor)
	result := renderMixed(t, p, []string{"synthetic one", "synthetic two"})
	require.Empty(t, renderer.requested)
	require.Empty(t, result.Receipt.Warnings)
	require.Empty(t, result.Artifacts)
	require.Equal(t, int64(1), result.Receipt.Usage.Requests)
}

func TestOCRDoesNotRetryPermanentFailure(t *testing.T) {
	processor := newFakeProcessor(map[int][]error{1: {rejectedOCR()}})
	p := newOCRProvider(t, &fakeRenderer{}, processor)
	result := renderMixed(t, p, []string{"", "synthetic native text"})
	require.Equal(t, 1, processor.attemptsFor(1))
	require.Equal(t, "[OCR failed for page 1]", result.Evidence.Units[0].Text)
	require.Equal(t, []int{1}, provenance(t, result).FailedOCRPages)
}

func TestOCRRetriesAttemptTimeout(t *testing.T) {
	processor := newFakeProcessor(nil)
	processor.delay = time.Hour
	p, err := New(Profile{MaxDocumentBytes: 4 << 20, MaxPages: 10, OCR: &OCRProfile{
		Renderer: &fakeRenderer{}, Processor: processor, RetryDelay: time.Millisecond, PageTimeout: 20 * time.Millisecond,
	}})
	require.NoError(t, err)
	result := renderMixed(t, p, []string{"", "synthetic native text"})
	require.Equal(t, 2, processor.attemptsFor(1), "a timed-out attempt is retried once")
	require.Equal(t, "[OCR failed for page 1]", result.Evidence.Units[0].Text)
}

func TestOCRRendererFailuresBecomePlaceholders(t *testing.T) {
	t.Run("one page", func(t *testing.T) {
		processor := newFakeProcessor(nil)
		p := newOCRProvider(t, &fakeRenderer{failPages: map[int]bool{1: true}}, processor)
		result := renderMixed(t, p, []string{"", ""})
		require.Equal(t, 0, processor.attemptsFor(1), "an unrendered page is never sent to OCR")
		require.Equal(t, "[OCR failed for page 1]", result.Evidence.Units[0].Text)
		require.Equal(t, "synthetic ocr text page 2", result.Evidence.Units[1].Text)
	})
	t.Run("whole renderer", func(t *testing.T) {
		p := newOCRProvider(t, &fakeRenderer{err: errors.New("renderer down")}, newFakeProcessor(nil))
		result := renderMixed(t, p, []string{"", ""})
		require.Equal(t, []int{1, 2}, provenance(t, result).FailedOCRPages)
		require.Equal(t, []string{WarningPartialOCRFailure, WarningDegradedProvenance}, result.Receipt.Warnings)
	})
}

func TestOCRWithoutProfileKeepsOmissions(t *testing.T) {
	p, err := New(Profile{MaxDocumentBytes: 4 << 20, MaxPages: 10})
	require.NoError(t, err)
	result := renderMixed(t, p, []string{"synthetic native text", ""})
	require.Len(t, result.Evidence.Omissions, 1)
	require.Empty(t, result.Receipt.Warnings)
}

func TestOCRProfileIsPartOfProviderIdentity(t *testing.T) {
	plain, err := New(Profile{MaxDocumentBytes: 4 << 20, MaxPages: 10})
	require.NoError(t, err)
	withOCR := newOCRProvider(t, &fakeRenderer{}, newFakeProcessor(nil))
	require.NotEqual(t, plain.Descriptor().PolicyFingerprint, withOCR.Descriptor().PolicyFingerprint)
}

func TestOCRRejectsProcessorWithOwnRetries(t *testing.T) {
	processor := newFakeProcessor(nil)
	processor.internalRetries = 2
	_, err := New(Profile{MaxDocumentBytes: 1 << 20, MaxPages: 5, OCR: &OCRProfile{Renderer: &fakeRenderer{}, Processor: processor}})
	require.ErrorContains(t, err, "retry")
}

func TestOCRProfileValidation(t *testing.T) {
	good := func() OCRProfile {
		return OCRProfile{Renderer: &fakeRenderer{}, Processor: newFakeProcessor(nil)}
	}
	for name, mutate := range map[string]func(*OCRProfile){
		"no renderer":        func(o *OCRProfile) { o.Renderer = nil },
		"no processor":       func(o *OCRProfile) { o.Processor = nil },
		"remote processor":   func(o *OCRProfile) { o.Processor = &fakeProcessor{attempts: map[int]int{}} },
		"dpi too high":       func(o *OCRProfile) { o.DPI = document.MaxPDFPageDPI + 1 },
		"negative timeout":   func(o *OCRProfile) { o.PageTimeout = -1 },
		"excessive delay":    func(o *OCRProfile) { o.RetryDelay = time.Hour },
		"unavailable render": func(o *OCRProfile) { o.Renderer = &unavailableRenderer{} },
	} {
		t.Run(name, func(t *testing.T) {
			profile := good()
			mutate(&profile)
			_, err := New(Profile{MaxDocumentBytes: 1 << 20, MaxPages: 5, OCR: &profile})
			require.Error(t, err)
		})
	}
}

type unavailableRenderer struct{ fakeRenderer }

func (*unavailableRenderer) Fingerprint() string { return "" }

// A local-profile OCR processor must reject every non-loopback endpoint.
func TestOCRLocalOnlyProcessorRejectsNonLoopbackEndpoints(t *testing.T) {
	normalize, err := document.NewNormalizePolicy(1_000_000)
	require.NoError(t, err)
	for _, endpoint := range []string{
		"http://192.0.2.10:30004/glmocr/parse", "http://example.org:30004/glmocr/parse",
		"https://127.0.0.1:30004/glmocr/parse", "http://10.0.0.5:30004/glmocr/parse",
	} {
		_, err := glmocr.NewPolicy(glmocr.PolicyConfig{Endpoint: endpoint, MaxDocumentBytes: 1 << 20, MaxResponseBytes: 1 << 20, MaxUnits: 4, NormalizePolicy: normalize})
		require.Error(t, err, endpoint)
	}
	policy, err := glmocr.NewPolicy(glmocr.PolicyConfig{MaxDocumentBytes: 1 << 20, MaxResponseBytes: 1 << 20, MaxUnits: 4, NormalizePolicy: normalize})
	require.NoError(t, err)

	single, err := glmocr.NewClient(policy, glmocr.ClientConfig{DisableRetries: true})
	require.NoError(t, err)
	_, err = New(Profile{MaxDocumentBytes: 1 << 20, MaxPages: 5, OCR: &OCRProfile{Renderer: &fakeRenderer{}, Processor: single}})
	require.NoError(t, err, "the enforced-loopback single-attempt GLM-OCR client is accepted")

	retrying, err := glmocr.NewClient(policy, glmocr.ClientConfig{})
	require.NoError(t, err)
	_, err = New(Profile{MaxDocumentBytes: 1 << 20, MaxPages: 5, OCR: &OCRProfile{Renderer: &fakeRenderer{}, Processor: retrying}})
	require.ErrorContains(t, err, "retry", "a client with its own retries would break the one-retry page budget")

	// A caller-supplied transport can proxy or dial off-host, so it is not
	// certified local even when its endpoint is loopback.
	supplied, err := glmocr.NewClient(policy, glmocr.ClientConfig{DisableRetries: true, HTTPClient: &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: "198.51.100.7:3128"})}}})
	require.NoError(t, err)
	require.False(t, supplied.LocalOnly())
	_, err = New(Profile{MaxDocumentBytes: 1 << 20, MaxPages: 5, OCR: &OCRProfile{Renderer: &fakeRenderer{}, Processor: supplied}})
	require.ErrorContains(t, err, "local-only")
}

func TestOCRPolicyIdentityTracksOutputAffectingSettings(t *testing.T) {
	identity := func(mutate func(*OCRProfile)) string {
		profile := OCRProfile{Renderer: &fakeRenderer{}, Processor: newFakeProcessor(nil), PageTimeout: time.Minute, RetryDelay: time.Second}
		mutate(&profile)
		p, err := New(Profile{MaxDocumentBytes: 1 << 20, MaxPages: 5, OCR: &profile})
		require.NoError(t, err)
		return p.Descriptor().PolicyFingerprint
	}
	base := identity(func(*OCRProfile) {})
	require.Equal(t, base, identity(func(*OCRProfile) {}), "an equivalent profile keeps its identity")
	require.Equal(t, base, identity(func(o *OCRProfile) { o.DPI = 300 }), "defaults are normalized")
	require.NotEqual(t, base, identity(func(o *OCRProfile) { o.PageTimeout = 2 * time.Minute }))
	require.NotEqual(t, base, identity(func(o *OCRProfile) { o.RetryDelay = 2 * time.Second }))
	require.NotEqual(t, base, identity(func(o *OCRProfile) { o.DPI = 150 }))
	other := newFakeProcessor(nil)
	other.policy = strings.Repeat("c", 64)
	require.NotEqual(t, base, identity(func(o *OCRProfile) { o.Processor = other }), "processor output policy is part of identity")
}

func TestOCRProvenanceArtifactIsDroppedWhenItWouldOverflowTheResult(t *testing.T) {
	render := func(limit int) (document.RenditionResult, error) {
		p := newOCRProvider(t, &fakeRenderer{}, newFakeProcessor(nil))
		upload := newTestUpload(mediatest.PDFTextPages([]string{"", "synthetic native text"}, false))
		authorization := mediatest.Authorization(p.Descriptor(), upload.Metadata())
		authorization.AllowedArtifactRoles = []document.EvidenceArtifactRole{document.EvidenceArtifactStructured}
		authorization.MaxArtifacts, authorization.MaxArtifactBytes = 1, 1<<16
		authorization.MaxTotalResultBytes = limit
		return document.RenderRendition(t.Context(), p, upload, authorization)
	}
	full, err := render(1 << 20)
	require.NoError(t, err)
	require.Len(t, full.Artifacts, 1)
	// Binary-search the smallest limit that still admits the page text.
	low, high := 1, 1<<14
	for low < high {
		mid := (low + high) / 2
		if _, err := render(mid); err == nil {
			high = mid
		} else {
			low = mid + 1
		}
	}
	result, err := render(low)
	require.NoError(t, err)
	require.Empty(t, result.Artifacts, "at limit %d the text fits but the optional artifact does not", low)
	require.Equal(t, []string{WarningMachineOCR}, result.Receipt.Warnings)
	require.Len(t, result.Evidence.Units, 2)
	require.Empty(t, result.Evidence.Artifacts)
	_, err = render(low - 1)
	require.Error(t, err, "the boundary is exact")
}

func mustEvidencePolicy(t *testing.T) document.EvidencePolicy {
	t.Helper()
	policy, err := document.NewEvidencePolicy(1_000_000)
	require.NoError(t, err)
	return policy
}

func jsonUnmarshal(data []byte, value any) error { return json.Unmarshal(data, value) }
