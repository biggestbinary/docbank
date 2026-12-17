package pdftext

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/internal/providerutil"
	"go.kenn.io/docbank/document/ocr"
	"go.kenn.io/docbank/document/pagerender"
	"go.kenn.io/docbank/internal/canonical"
)

const (
	// EvidenceContractV1 identifies the per-page provenance artifact that a
	// provider with OCR retains as a structured artifact.
	EvidenceContractV1 = "pdftext-evidence/v1"
	evidencePointer    = "pdftext-evidence.json"

	// ProvenanceNativeText marks a page read from its embedded text layer.
	ProvenanceNativeText = "native_text"
	// ProvenanceOCR marks a page whose text came from local machine OCR.
	ProvenanceOCR = "ocr"
	// ProvenanceOCRFailedPlaceholder marks a page that carries a placeholder
	// because OCR failed after its retry.
	ProvenanceOCRFailedPlaceholder = "ocr_failed_placeholder"

	// WarningMachineOCR is set when at least one page used OCR text.
	WarningMachineOCR = document.RenditionWarningMachineOCR
	// WarningPartialOCRFailure is set when at least one page is a placeholder.
	WarningPartialOCRFailure = document.RenditionWarningPartialOCRFailure
	// WarningDegradedProvenance is set with WarningPartialOCRFailure.
	WarningDegradedProvenance = document.RenditionWarningDegradedProvenance

	defaultOCRDPI         = 300
	defaultOCRPageTimeout = 2 * time.Minute
	maxOCRPageTimeout     = 30 * time.Minute
	defaultOCRRetryDelay  = 500 * time.Millisecond
	maxOCRRetryDelay      = 30 * time.Second
	// ocrAttempts is the first try plus one retry.
	ocrAttempts = 2
)

// PageRenderer renders chosen PDF pages to PNG images. *pagerender.Runtime
// implements it.
type PageRenderer interface {
	RenderPages(ctx context.Context, data []byte, source document.PageSource, pageNumbers []int, dpi float64) ([]pagerender.RenderedPage, error)
	// Fingerprint identifies the renderer in the provider policy.
	Fingerprint() string
}

// OCRProfile enables targeted OCR for pages without embedded text. Only the
// pages that lack text are rendered and sent to the processor, which must keep
// every byte on the local host.
type OCRProfile struct {
	Renderer  PageRenderer
	Processor ocr.LocalProcessor
	// DPI is the page render density. Zero selects 300.
	DPI float64
	// PageTimeout bounds one OCR attempt. Zero selects two minutes.
	PageTimeout time.Duration
	// RetryDelay is the pause before the single retry. Zero selects 500 ms.
	RetryDelay time.Duration
}

func (o OCRProfile) normalize() (OCRProfile, error) {
	if o.Renderer == nil || o.Processor == nil {
		return OCRProfile{}, errors.New("pdftext: OCR requires a page renderer and a processor")
	}
	if !o.Processor.LocalOnly() {
		return OCRProfile{}, errors.New("pdftext: OCR processor must be local-only")
	}
	if o.Renderer.Fingerprint() == "" {
		return OCRProfile{}, errors.New("pdftext: OCR page renderer is unavailable")
	}
	if o.Processor.Identity().Fingerprint == "" || o.Processor.PolicyFingerprint() == "" {
		return OCRProfile{}, errors.New("pdftext: OCR processor identity and policy are required")
	}
	if o.DPI == 0 {
		o.DPI = defaultOCRDPI
	}
	if o.DPI < document.MinPDFPageDPI || o.DPI > document.MaxPDFPageDPI {
		return OCRProfile{}, errors.New("pdftext: OCR DPI is outside the supported range")
	}
	if !providerutil.Bounded(&o.PageTimeout, defaultOCRPageTimeout, maxOCRPageTimeout) {
		return OCRProfile{}, errors.New("pdftext: OCR page timeout is outside the supported range")
	}
	if !providerutil.Bounded(&o.RetryDelay, defaultOCRRetryDelay, maxOCRRetryDelay) {
		return OCRProfile{}, errors.New("pdftext: OCR retry delay is outside the supported range")
	}
	return o, nil
}

// identity binds output-affecting OCR choices to the provider policy.
func (o OCRProfile) identity() string {
	return strings.Join([]string{"ocr/v2", o.Renderer.Fingerprint(), o.Processor.Identity().Fingerprint, o.Processor.PolicyFingerprint(),
		strconv.FormatFloat(o.DPI, 'f', -1, 64), strconv.Itoa(ocrAttempts),
		o.PageTimeout.String(), o.RetryDelay.String()}, "\x00")
}

// PageProvenanceV1 records where one page's text came from.
type PageProvenanceV1 struct {
	Page       int    `json:"page"`
	Provenance string `json:"provenance"`
}

// EvidenceV1 is the structured artifact retained when OCR is configured.
type EvidenceV1 struct {
	ContractVersion string             `json:"contract_version"`
	FailedOCRPages  []int              `json:"failed_ocr_pages"`
	OCR             ocr.Identity       `json:"ocr"`
	Pages           []PageProvenanceV1 `json:"pages"`
}

const (
	stateNative = iota
	stateMissing
	stateOCR
	stateFailed
)

type pageEntry struct {
	state  int
	text   string
	reason string
}

// recognition accumulates the OCR request accounting for the receipt.
type recognition struct {
	requests, retries int64
}

func placeholder(page int) string {
	return "[OCR failed for page " + strconv.Itoa(page) + "]"
}

// pageSource derives a stable page-source identity from the document digest;
// the provider sees only bytes, so the version is synthetic and never stored.
func pageSource(data []byte) document.PageSource {
	digest := sha256.Sum256(data)
	var id uuid.UUID
	copy(id[:], digest[:16])
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	return document.PageSource{VersionID: id.String(), SHA256: hex.EncodeToString(digest[:]), Size: int64(len(data))}
}

// recognize fills entries for the one-based missing pages, which lack native
// text, and adds its request accounting to stats. Page failures become
// placeholders; only operation cancellation or expiry returns an error.
func (p *Provider) recognize(ctx context.Context, operation *providerutil.Operation, data []byte, missing []int, entries []pageEntry, remaining *int, stats *recognition) error {
	source := pageSource(data)
	for batch := range slices.Chunk(missing, document.MaxRenderPages) {
		rendered, err := renderOCRBatch(ctx, operation, p.profile.OCR, data, source, batch)
		if err != nil {
			return err
		}
		for i, page := range rendered {
			entry := &entries[batch[i]-1]
			if page.Page != batch[i] || page.Err != nil || len(page.PNG) == 0 {
				entry.state = stateFailed
				continue
			}
			text, err := p.recognizePage(ctx, operation, page.PNG, stats)
			if err != nil {
				if checkErr := operation.Check(); checkErr != nil {
					return checkErr
				}
				entry.state = stateFailed
				continue
			}
			if len(text) > *remaining {
				entry.state = stateFailed
				continue
			}
			*remaining -= len(text)
			entry.state, entry.text = stateOCR, text
		}
	}
	return nil
}

func renderOCRBatch(
	ctx context.Context, operation *providerutil.Operation, profile *OCRProfile,
	data []byte, source document.PageSource, batch []int,
) ([]pagerender.RenderedPage, error) {
	rendered, err := profile.Renderer.RenderPages(ctx, data, source, batch, profile.DPI)
	if checkErr := operation.Check(); checkErr != nil {
		return nil, checkErr
	}
	if err == nil && len(rendered) == len(batch) {
		return rendered, nil
	}
	failed := make([]pagerender.RenderedPage, len(batch))
	for index, number := range batch {
		failed[index] = pagerender.RenderedPage{Page: number, Err: errors.New("page renderer failed")}
	}
	return failed, nil
}

// recognizePage runs OCR with at most one retry on a transient failure or a
// timeout and adds the requests and retries it used to stats.
func (p *Provider) recognizePage(ctx context.Context, operation *providerutil.Operation, png []byte, stats *recognition) (text string, err error) {
	profile := p.profile.OCR
	digest := providerutil.SHA256Hex(png)
	for attempt := range ocrAttempts {
		source, sourceErr := ocr.NewSource(io.NopCloser(bytes.NewReader(png)), "image/png", int64(len(png)), digest)
		if sourceErr != nil {
			return "", sourceErr
		}
		attemptCtx, cancel := context.WithTimeout(ctx, profile.PageTimeout)
		result, processErr := profile.Processor.Process(attemptCtx, source)
		cancel()
		metrics := result.Metrics
		if processErr != nil {
			metrics = ocr.MetricsFromError(processErr)
		}
		stats.requests += max(int64(metrics.Requests), 1)
		stats.retries += int64(metrics.Retries)
		if processErr == nil {
			return joinRecognizedUnits(result.Document.Units)
		}
		err = processErr
		if checkErr := operation.Check(); checkErr != nil {
			return "", checkErr
		}
		if (!ocr.IsRetryable(processErr) && !errors.Is(processErr, context.DeadlineExceeded)) || attempt == ocrAttempts-1 {
			return "", err
		}
		stats.retries++
		if waitErr := operation.Wait(profile.RetryDelay); waitErr != nil {
			return "", waitErr
		}
	}
	return "", err
}

func joinRecognizedUnits(units []document.NormalizedUnit) (string, error) {
	var parts []string
	for _, unit := range units {
		if trimmed := strings.TrimSpace(unit.Text); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	if len(parts) == 0 {
		return "", errors.New("OCR returned no text")
	}
	return strings.Join(parts, "\n\n"), nil
}

// provenanceArtifact builds the per-page artifact for the receipt and evidence.
func (p *Provider) provenanceArtifact(entries []pageEntry) (document.RenditionArtifact, document.SourceEvidenceArtifactV1, error) {
	value := EvidenceV1{
		ContractVersion: EvidenceContractV1, FailedOCRPages: []int{}, OCR: p.profile.OCR.Processor.Identity(),
		Pages: make([]PageProvenanceV1, len(entries)),
	}
	for index, entry := range entries {
		page := PageProvenanceV1{Page: index + 1, Provenance: ProvenanceNativeText}
		switch entry.state {
		case stateOCR:
			page.Provenance = ProvenanceOCR
		case stateFailed:
			page.Provenance = ProvenanceOCRFailedPlaceholder
			value.FailedOCRPages = append(value.FailedOCRPages, index+1)
		}
		value.Pages[index] = page
	}
	payload, err := canonical.Marshal(value)
	if err != nil {
		return document.RenditionArtifact{}, document.SourceEvidenceArtifactV1{}, fmt.Errorf("encode PDF text evidence: %w", err)
	}
	checksum := providerutil.SHA256Hex(payload)
	return document.RenditionArtifact{Role: document.EvidenceArtifactStructured, MediaType: "application/json", Payload: payload, SHA256: checksum},
		document.SourceEvidenceArtifactV1{Pointer: evidencePointer, ProviderID: "pdftext", Role: document.EvidenceArtifactStructured, SHA256: checksum}, nil
}
