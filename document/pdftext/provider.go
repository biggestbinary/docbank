// Package pdftext extracts a PDF's existing text layer with embedded PDFium.
package pdftext

import (
	"context"
	"encoding/json/v2"
	"errors"
	"slices"
	"strconv"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/internal/formatdetect"
	"go.kenn.io/docbank/document/internal/pdfpage"
	"go.kenn.io/docbank/document/internal/providerutil"
	"go.kenn.io/docbank/internal/canonical"
	"go.kenn.io/docbank/internal/pdfproduction"
	"go.kenn.io/docbank/internal/recordtime"
)

// AdapterContract selects this provider in a daemon rendition profile.
const AdapterContract = "docbank-pdftext-rendition/v1"
const provider = providerutil.Provider("pdftext")

// Profile fixes the source byte and page limits in the provider identity.
// OCR is optional; without it, pages that lack a text layer are omitted.
type Profile struct {
	MaxDocumentBytes int64
	MaxPages         int64
	OCR              *OCRProfile
}

// Provider extracts verified PDF text without a separate executable or network.
type Provider struct {
	descriptor document.RenditionDescriptor
	profile    Profile
	readPage   func(context.Context, []byte, int, int64, int) (pdfproduction.PDFTextPage, error)
}

// New constructs a provider with immutable admission and extraction limits.
func New(profile Profile) (*Provider, error) {
	if profile.MaxDocumentBytes < 1 || profile.MaxDocumentBytes > formatdetect.MaxDocumentBytes || profile.MaxPages < 1 || profile.MaxPages > 100_000 {
		return nil, errors.New("pdftext: invalid byte or page limit")
	}
	identity := pdfproduction.PDFTextPolicy + "\x00" + formatdetect.DetectionImplementationID + "\x00" + strconv.FormatInt(profile.MaxDocumentBytes, 10) + "\x00" + strconv.FormatInt(profile.MaxPages, 10)
	if profile.OCR != nil {
		normalized, err := profile.OCR.normalize()
		if err != nil {
			return nil, err
		}
		profile.OCR = &normalized
		identity += "\x00" + normalized.identity()
	}
	descriptor, err := document.NewRenditionDescriptor(document.RenditionDescriptor{
		ID: document.PDFTextProviderID, ContractVersion: document.RenditionProviderContractVersion,
		PolicyFingerprint: providerutil.SHA256Hex([]byte(identity)), TrustBoundary: document.RenditionTrustLocalProcess,
		SupportedFormats:  []document.RenditionFormatCapability{{MediaFamily: "pdf", MediaType: "application/pdf", InputKind: document.RenditionInputOriginalFile}},
		ReturnsStructured: true, ArtifactRoles: []document.EvidenceArtifactRole{document.EvidenceArtifactStructured},
	})
	if err != nil {
		return nil, err
	}
	return &Provider{descriptor: descriptor, profile: profile, readPage: pdfproduction.ReadPDFTextPage}, nil
}

// Descriptor returns a defensive copy of the provider identity.
func (p *Provider) Descriptor() document.RenditionDescriptor {
	if p == nil {
		return document.RenditionDescriptor{}
	}
	return providerutil.CloneDescriptor(p.descriptor)
}

// PDFPasswords enables inspection of encrypted PDFs for this provider.
func (p *Provider) PDFPasswords() ([]string, bool, error) {
	return []string{}, true, nil
}

// Render verifies one authorized upload and records present and omitted pages.
func (p *Provider) Render(ctx context.Context, upload document.AuthorizedUpload, authorization document.RenditionAuthorization) (document.RenditionResult, error) {
	if p == nil {
		return document.RenditionResult{}, errors.New("pdftext: provider is required")
	}
	metadata := upload.Metadata()
	if metadata.ByteLength < 1 || metadata.ByteLength > p.profile.MaxDocumentBytes {
		return document.RenditionResult{}, rejected("PDF exceeds byte limit")
	}
	operation, err := providerutil.NewOperation(ctx, provider, authorization.ExpiresAt, 0)
	if err != nil {
		return document.RenditionResult{}, err
	}
	defer operation.Cancel()
	ctx = operation.Context()
	started := recordtime.Now().UTC()
	data, err := operation.ReadUpload(upload)
	if err != nil {
		return document.RenditionResult{}, err
	}
	data, uploadSHA256, err := providerutil.DecryptUpload(ctx, provider, upload, data, p.profile.MaxDocumentBytes)
	if err != nil {
		return document.RenditionResult{}, err
	}
	pages, err := p.pageCount(ctx, data)
	if err != nil {
		if operationErr := operation.Check(); operationErr != nil {
			return document.RenditionResult{}, operationErr
		}
		return document.RenditionResult{}, provider.Classified(document.RenditionErrorUnsupportedInput, "PDF is malformed or unsupported", err)
	}
	if pages > p.profile.MaxPages {
		return document.RenditionResult{}, rejected("PDF exceeds page limit")
	}
	remaining := authorization.MaxTotalResultBytes
	entries, missing, err := p.readPages(ctx, operation, data, pages, &remaining)
	if err != nil {
		return document.RenditionResult{}, err
	}
	var stats recognition
	if len(missing) > 0 && p.profile.OCR != nil {
		if err = p.recognize(ctx, operation, data, missing, entries, &remaining, &stats); err != nil {
			return document.RenditionResult{}, err
		}
	}
	evidence, ocrPages, failedPages, err := buildPageEvidence(entries, int64(authorization.MaxTotalResultBytes))
	if err != nil {
		return document.RenditionResult{}, err
	}
	outputBytes := int64(authorization.MaxTotalResultBytes-remaining) + placeholderBytes(entries)
	warnings := ocrWarnings(ocrPages, failedPages)
	newReceipt := func(outputBytes int64) (document.RenditionReceipt, error) {
		return providerutil.NewReceipt(provider, providerutil.Receipt{
			Descriptor: p.descriptor, Authorization: authorization, SourceSHA256: metadata.SHA256, UploadSHA256: uploadSHA256,
			OperationID: "pdftext-" + authorization.RenditionRequestFingerprint, StartedAt: started, CompletedAt: recordtime.Now().UTC(), Warnings: warnings,
			Usage: document.RenditionUsage{Requests: 1 + stats.requests, Retries: stats.retries, InputBytes: int64(len(data)), OutputBytes: outputBytes, Units: pages},
		})
	}
	receipt, err := newReceipt(outputBytes)
	if err != nil {
		return document.RenditionResult{}, err
	}
	result := document.RenditionResult{Evidence: evidence, Receipt: receipt}
	if p.profile.OCR != nil && (ocrPages > 0 || failedPages > 0) && providerutil.AllowsStructured(authorization) {
		result, err = p.attachProvenanceArtifact(result, entries, authorization, outputBytes, newReceipt)
		if err != nil {
			return document.RenditionResult{}, err
		}
	}
	if err := operation.Check(); err != nil {
		return document.RenditionResult{}, err
	}
	return result, nil
}

func (p *Provider) readPages(
	ctx context.Context, operation *providerutil.Operation, data []byte, pages int64, remaining *int,
) ([]pageEntry, []int, error) {
	entries := make([]pageEntry, pages)
	var missing []int
	reader := pdfpage.Reader{
		Provider: provider, Read: p.readPage, Subject: "PDF",
		OutputLimitMessage: "PDF text exceeds output limit", Pages: pages, MaxPages: p.profile.MaxPages,
	}
	for index := range int(pages) {
		page, err := reader.ReadPage(ctx, operation, data, index, remaining)
		if err != nil {
			return nil, nil, err
		}
		if page.Omission != "" {
			entries[index] = pageEntry{state: stateMissing, reason: page.Omission}
			missing = append(missing, index+1)
			continue
		}
		entries[index] = pageEntry{text: page.Text}
	}
	return entries, missing, nil
}

// placeholderBytes is the text written for pages whose OCR failed; readPages
// and recognize charge the other text to the remaining budget.
func placeholderBytes(entries []pageEntry) int64 {
	var total int64
	for index, entry := range entries {
		if entry.state == stateFailed {
			total += int64(len(placeholder(index + 1)))
		}
	}
	return total
}

func buildPageEvidence(entries []pageEntry, resultBudget int64) (document.SourceEvidenceV1, int, int, error) {
	evidence := document.SourceEvidenceV1{
		ContractVersion: document.SourceEvidenceContractV1, Family: "pdf",
		UnitKind: document.EvidenceUnitPage, Completeness: document.EvidenceComplete,
	}
	var ocrPages, failedPages int
	for index, entry := range entries {
		locator := document.SourceEvidenceLocatorV1{
			Kind: document.EvidenceLocatorPage, IndexOrigin: document.EvidenceIndexOriginOne,
			Start: int64(index + 1), End: int64(index + 1),
		}
		var observation any
		if entry.state == stateMissing {
			evidence.Completeness = document.EvidencePartial
			evidence.Omissions = append(evidence.Omissions, document.SourceEvidenceOmissionV1{
				Kind: document.EvidenceOmissionUnit, Reason: entry.reason, Locator: &locator,
			})
			observation = evidence.Omissions[len(evidence.Omissions)-1]
		} else {
			unit := document.SourceEvidenceUnitV1{Order: len(evidence.Units), Text: entry.text, Locator: locator}
			switch entry.state {
			case stateOCR:
				ocrPages++
			case stateFailed:
				failedPages++
				unit.Text = placeholder(index + 1)
				unit.Omissions = []document.SourceEvidenceOmissionV1{{Kind: document.EvidenceOmissionField, Field: "text", Reason: "ocr_failed"}}
				evidence.Completeness = document.EvidencePartial
			}
			evidence.Units = append(evidence.Units, unit)
			observation = unit
		}
		size, exceeded, err := canonical.BoundedSize(observation, resultBudget)
		if err != nil || exceeded {
			return document.SourceEvidenceV1{}, 0, 0, rejected("PDF evidence exceeds output limit")
		}
		resultBudget -= size
	}
	return evidence, ocrPages, failedPages, nil
}

func ocrWarnings(ocrPages, failedPages int) []string {
	var warnings []string
	if ocrPages > 0 {
		warnings = append(warnings, WarningMachineOCR)
	}
	if failedPages > 0 {
		warnings = append(warnings, WarningPartialOCRFailure, WarningDegradedProvenance)
	}
	return warnings
}

func (p *Provider) attachProvenanceArtifact(
	result document.RenditionResult, entries []pageEntry, authorization document.RenditionAuthorization,
	outputBytes int64, newReceipt func(int64) (document.RenditionReceipt, error),
) (document.RenditionResult, error) {
	artifact, reference, err := p.provenanceArtifact(entries)
	if err != nil {
		return document.RenditionResult{}, provider.Malformed("PDF text provenance cannot be encoded", err)
	}
	candidate := result
	candidate.Evidence.Artifacts = append(slices.Clone(result.Evidence.Artifacts), reference)
	candidate.Artifacts = []document.RenditionArtifact{artifact}
	if candidate.Receipt, err = newReceipt(outputBytes + int64(len(artifact.Payload))); err != nil {
		return document.RenditionResult{}, err
	}
	encoded, err := json.Marshal(candidate)
	if err == nil && len(artifact.Payload) <= authorization.MaxArtifactBytes && len(encoded) <= authorization.MaxTotalResultBytes {
		return candidate, nil
	}
	return result, nil
}

func rejected(message string) error {
	return provider.Classified(document.RenditionErrorPolicyRejected, message, nil)
}

var _ document.RenditionProvider = (*Provider)(nil)

func (p *Provider) pageCount(ctx context.Context, data []byte) (int64, error) {
	measurements, err := formatdetect.InspectPDF(ctx, data, formatdetect.PDFLimits{TextOnly: true, MaxExpandedBytes: p.profile.MaxDocumentBytes, MaxEntryBytes: p.profile.MaxDocumentBytes, MaxEntries: 100_000})
	if err != nil {
		return 0, err
	}
	return measurements.Pages, nil
}
