package renderpdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/internal/formatdetect"
	"go.kenn.io/docbank/document/internal/providerutil"
	"go.kenn.io/docbank/document/ocr"
	"go.kenn.io/docbank/internal/pdfproduction"
	"go.kenn.io/docbank/internal/recordtime"
)

const (
	// AdapterContract selects this provider in a daemon rendition profile.
	AdapterContract = "docbank-office-rendition/v1"
	// ProviderID identifies the provider descriptor.
	ProviderID = "renderpdf.libreoffice-sandbox-v1"

	renderProvider  = providerutil.Provider("renderpdf")
	providerVersion = "renderpdf-provider/v1:convert-then-pdf-text;word=pages;other=degraded"
	pageTextBudget  = 4_000_000
)

// Provider converts an admitted Office, OpenDocument, RTF or Visio source to a
// PDF inside the sandbox, then reads that PDF's text layer.
type Provider struct {
	descriptor document.RenditionDescriptor
	runtime    *Runtime
	maxBytes   int64
	maxPages   int64
	readPages  func(context.Context, []byte, int, int64, int, func(pdfproduction.PDFTextPage) (int, error)) error
}

// ProviderProfile fixes the byte and page limits in the provider identity.
type ProviderProfile struct {
	MaxDocumentBytes int64
	MaxPages         int64
}

// ProviderDescriptor builds the immutable provider identity. It depends on the
// profile limits and the converter contract, not on the host's installed
// LibreOffice, so an operator can compute the same fingerprint anywhere. The
// runtime identity is recorded per conversion in the receipt instead.
func ProviderDescriptor(profile ProviderProfile) (document.RenditionDescriptor, error) {
	ceiling := DefaultLimits()
	if profile.MaxDocumentBytes < 1 || profile.MaxDocumentBytes > ceiling.MaxSourceBytes ||
		profile.MaxPages < 1 || profile.MaxPages > int64(ceiling.MaxPages) {
		return document.RenditionDescriptor{}, errors.New("renderpdf: invalid byte or page limit")
	}
	identity := providerVersion + "\x00" + ConverterVersion + "\x00" + WarmupContractVersion + "\x00" +
		pdfproduction.PDFTextPolicy + "\x00" + formatdetect.DetectionImplementationID + "\x00" +
		strings.Join(supportedFormats(), ",") + "\x00" +
		strconv.FormatInt(profile.MaxDocumentBytes, 10) + "\x00" + strconv.FormatInt(profile.MaxPages, 10)
	// Every render profile is a catalog row; a profile without one is a build
	// defect, not a runtime condition.
	formats := make([]document.RenditionFormatCapability, 0, len(renderProfiles))
	for index := range renderProfiles {
		format, ok := formatdetect.DetectableFormatByID(renderProfiles[index].ID)
		if !ok {
			return document.RenditionDescriptor{}, fmt.Errorf("renderpdf: profile %q is not in the format catalog", renderProfiles[index].ID)
		}
		formats = append(formats, document.RenditionFormatCapability{
			MediaFamily: format.Family, MediaType: format.MediaType, InputKind: document.RenditionInputOriginalFile})
	}
	return document.NewRenditionDescriptor(document.RenditionDescriptor{
		ID: ProviderID, ContractVersion: document.RenditionProviderContractVersion,
		PolicyFingerprint: providerutil.SHA256Hex([]byte(identity)),
		TrustBoundary:     document.RenditionTrustLocalProcess,
		SupportedFormats:  formats, ReturnsStructured: true,
		ArtifactRoles: []document.EvidenceArtifactRole{document.EvidenceArtifactStructured},
	})
}

// NewProvider binds a runtime to immutable limits. The runtime may still be
// qualifying: Render fails with a retryable error until it is qualified.
func NewProvider(runtime *Runtime, profile ProviderProfile) (*Provider, error) {
	if runtime == nil {
		return nil, ErrUnavailable
	}
	descriptor, err := ProviderDescriptor(profile)
	if err != nil {
		return nil, err
	}
	return &Provider{descriptor: descriptor, runtime: runtime, maxBytes: profile.MaxDocumentBytes,
		maxPages: profile.MaxPages, readPages: pdfproduction.ReadPDFTextPages}, nil
}

// Descriptor returns a defensive copy of the provider identity.
func (p *Provider) Descriptor() document.RenditionDescriptor {
	if p == nil {
		return document.RenditionDescriptor{}
	}
	return providerutil.CloneDescriptor(p.descriptor)
}

// Render converts the verified upload and records the converted PDF's text.
func (p *Provider) Render(
	ctx context.Context, upload document.AuthorizedUpload, authorization document.RenditionAuthorization,
) (document.RenditionResult, error) {
	if p == nil {
		return document.RenditionResult{}, errors.New("renderpdf: provider is required")
	}
	metadata := upload.Metadata()
	if metadata.ByteLength < 1 || metadata.ByteLength > p.maxBytes {
		return document.RenditionResult{}, rejected("source exceeds byte limit")
	}
	operation, err := providerutil.NewOperation(ctx, renderProvider, authorization.ExpiresAt, 0)
	if err != nil {
		return document.RenditionResult{}, err
	}
	defer operation.Cancel()
	ctx = operation.Context()
	started := recordtime.Now().UTC()
	source, err := operation.ReadUpload(upload)
	if err != nil {
		return document.RenditionResult{}, err
	}
	converted, err := p.convertSource(ctx, operation, source, metadata)
	if err != nil {
		return document.RenditionResult{}, err
	}
	pages := int64(converted.Receipt().Pages)
	if pages > p.maxPages {
		return document.RenditionResult{}, rejected("converted PDF exceeds page limit")
	}
	evidence, written, err := p.extract(ctx, operation, converted.PDF(), pages, metadata.MediaFamily, authorization.MaxTotalResultBytes)
	if err != nil {
		return document.RenditionResult{}, err
	}
	if err := document.ValidateSourceEvidenceV1(evidence); err != nil {
		return document.RenditionResult{}, renderProvider.Malformed("converted evidence is invalid", err)
	}
	receipt, err := providerutil.NewReceipt(renderProvider, providerutil.Receipt{
		Descriptor: p.descriptor, Authorization: authorization, SourceSHA256: metadata.SHA256,
		UploadSHA256: metadata.SHA256, OperationID: "renderpdf-" + authorization.RenditionRequestFingerprint,
		StartedAt: started, CompletedAt: recordtime.Now().UTC(), Warnings: []string{document.RenditionWarningConvertedFormat},
		Conversion: conversionRecord(converted.Receipt()),
		Usage:      document.RenditionUsage{Requests: 1, InputBytes: int64(len(source)), OutputBytes: int64(written), Units: pages},
	})
	if err != nil {
		return document.RenditionResult{}, err
	}
	if err := operation.Check(); err != nil {
		return document.RenditionResult{}, err
	}
	return document.RenditionResult{Evidence: evidence, Receipt: receipt}, nil
}

func (p *Provider) convertSource(
	ctx context.Context, operation *providerutil.Operation, source []byte, metadata document.AuthorizedUploadMetadata,
) (*Result, error) {
	formatID, err := detectedFormat(source, metadata.MediaType)
	if err != nil || !Supports(formatID) {
		return nil, renderProvider.Classified(
			document.RenditionErrorUnsupportedInput, "source is not a supported office format", err)
	}
	src, err := ocr.NewSource(io.NopCloser(bytes.NewReader(source)), metadata.MediaType, int64(len(source)), metadata.SHA256)
	if err != nil {
		return nil, rejected("source identity is invalid")
	}
	converted, err := p.runtime.Convert(ctx, src, formatID)
	if err != nil {
		if operationErr := operation.Check(); operationErr != nil {
			return nil, operationErr
		}
		return nil, classifyConversion(err)
	}
	return converted, nil
}

// extract reads each converted page. Word keeps one evidence unit per page.
// Other families join the pages into one generic unit, because PDF pages do not
// identify slides, sheets or drawing pages.
func (p *Provider) extract(
	ctx context.Context, operation *providerutil.Operation, pdf []byte, pages int64, family string, budget int,
) (document.SourceEvidenceV1, int, error) {
	remaining := budget
	var units []document.SourceEvidenceUnitV1
	var omissions []document.SourceEvidenceOmissionV1
	index := 0
	visit := func(page pdfproduction.PDFTextPage) (int, error) {
		locator := document.SourceEvidenceLocatorV1{Kind: document.EvidenceLocatorPage,
			IndexOrigin: document.EvidenceIndexOriginOne, Start: int64(index + 1), End: int64(index + 1)}
		index++
		reason := ""
		switch {
		case page.Characters == 0:
			reason = "no_text_layer"
		case strings.TrimSpace(page.Text) == "":
			reason = "no_readable_text"
		}
		if reason != "" {
			omissions = append(omissions, document.SourceEvidenceOmissionV1{
				Kind: document.EvidenceOmissionUnit, Reason: reason, Locator: &locator})
			return min(remaining, pageTextBudget), nil
		}
		text := document.EscapeRenditionText(page.Text)
		if len(text) > remaining {
			return 0, rejected("converted text exceeds output limit")
		}
		remaining -= len(text)
		units = append(units, document.SourceEvidenceUnitV1{Order: len(units), Text: text, Locator: locator})
		return min(remaining, pageTextBudget), nil
	}
	for index < int(pages) {
		if err := p.readPages(ctx, pdf, index, p.maxPages, min(remaining, pageTextBudget), visit); err != nil {
			if operationErr := operation.Check(); operationErr != nil {
				return document.SourceEvidenceV1{}, 0, operationErr
			}
			if refusal, ok := errors.AsType[*document.RenditionProviderError](err); ok {
				return document.SourceEvidenceV1{}, 0, refusal
			}
			code := document.RenditionErrorPolicyRejected
			if _, ok := errors.AsType[*pdfproduction.RSSLimitError](err); ok || errors.Is(err, context.DeadlineExceeded) {
				code = document.RenditionErrorCapacity
			}
			return document.SourceEvidenceV1{}, 0, renderProvider.Classified(code, "extract converted PDF text", err)
		}
	}
	if len(units) == 0 {
		return document.SourceEvidenceV1{}, 0, renderProvider.Classified(
			document.RenditionErrorUnsupportedInput, "converted document has no readable text", nil)
	}
	written := budget - remaining
	if family != "word" {
		texts := make([]string, 0, len(units))
		for _, unit := range units {
			texts = append(texts, unit.Text)
		}
		return providerutil.DegradedEvidence(family, strings.Join(texts, "\n\n---\n\n"),
			"converted PDF pages do not identify the original units"), written, nil
	}
	evidence := document.SourceEvidenceV1{ContractVersion: document.SourceEvidenceContractV1, Family: "word",
		UnitKind: document.EvidenceUnitPage, Completeness: document.EvidenceComplete, Units: units}
	if len(omissions) > 0 {
		evidence.Completeness = document.EvidencePartial
		evidence.Omissions = omissions
	}
	return evidence, written, nil
}

// conversionRecord copies the converter's receipt into the bounded record the
// rendition receipt retains.
func conversionRecord(receipt Receipt) *document.RenditionConversionV1 {
	return &document.RenditionConversionV1{
		SourceFormat: receipt.SourceFormat, ConverterVersion: receipt.ConverterVersion,
		PolicyFingerprint: receipt.PolicyFingerprint, RuntimeIdentity: receipt.RuntimeIdentity,
		RunnerIdentity: receipt.RunnerIdentity, NormalizedSHA256: receipt.NormalizedSHA256,
		PDFSHA256: receipt.PDFSHA256, PDFBytes: receipt.PDFBytes, Pages: int64(receipt.Pages),
	}
}

func rejected(message string) error {
	return renderProvider.Classified(document.RenditionErrorPolicyRejected, message, nil)
}

// classifyConversion maps a conversion failure to a stable provider class.
func classifyConversion(err error) error {
	switch {
	case errors.Is(err, ErrSourceRejected), errors.Is(err, ErrXMLLimit):
		return renderProvider.Classified(document.RenditionErrorUnsupportedInput, "office conversion rejected the source", err)
	case errors.Is(err, ErrSourceTooLarge), errors.Is(err, ErrPageLimit), errors.Is(err, ErrOutputTooLarge):
		return renderProvider.Classified(document.RenditionErrorPolicyRejected, "office conversion exceeded a limit", err)
	case errors.Is(err, context.DeadlineExceeded):
		return renderProvider.Classified(document.RenditionErrorCapacity, "office conversion timed out", err)
	default:
		return renderProvider.Classified(document.RenditionErrorTransient, "office conversion failed", err)
	}
}

var _ document.RenditionProvider = (*Provider)(nil)
