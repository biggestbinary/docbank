// Package layout reads PDFs and images through a local document layout engine.
//
// The engine finds each page's text, tables and reading order, running OCR on
// pages that have no text layer. This package owns everything docbank needs
// from the result: page locators checked against the source's own page count,
// OCR provenance warnings, and the rendition receipt. An engine adapter, such
// as the Docling Serve one in document/docling, only translates its service's
// output into Analysis, so engines can change without touching docbank's
// evidence rules.
//
// Only an engine that proves every request stays on this host can be used,
// so the provider runs at the local_process trust boundary and needs no
// consent beyond the vault's own.
package layout

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/internal/formatdetect"
	"go.kenn.io/docbank/document/internal/providerutil"
	"go.kenn.io/docbank/internal/canonical"
	"go.kenn.io/docbank/internal/recordtime"
)

const (
	// ProviderID identifies the local layout provider.
	ProviderID = "layout.local-v1"
	// AdapterContract selects this provider in a rendition profile.
	AdapterContract = "docbank-local-layout/v1"
	// EvidenceContractV1 identifies the per-page provenance artifact.
	EvidenceContractV1 = "layout-evidence/v1"

	// MaxDocumentBytes bounds one source.
	MaxDocumentBytes = int64(200 << 20)
	// MaxPages bounds one PDF.
	MaxPages = int64(2_000)

	policyVersion   = "layout/v1:pdf+png+jpeg;page-units;ocr-provenance"
	evidencePointer = "layout-evidence.json"
	provider        = providerutil.Provider("layout")
)

// Source is one verified document handed to an engine. Filename is empty
// unless the authorization discloses it.
type Source struct {
	Content   []byte
	MediaType string
	Filename  string
	// Pages is the page count docbank measured; an image has one page.
	Pages int64
}

// Page is the engine's reading of one one-based page.
type Page struct {
	Number int64
	// Text is the page's Markdown, including tables, in reading order.
	Text string
	// OCR reports that the text was recognized from pixels.
	OCR bool
	// Failed reports that the engine reported an error on the page. Any
	// text it still returned is kept and marked incomplete; with no text the
	// page becomes an OCR-failure placeholder.
	Failed bool
}

// Analysis is an engine's result for a whole document.
type Analysis struct {
	Pages []Page
	// Unmapped names structured content the engine found but did not place
	// on a page, such as form fields.
	Unmapped []string
}

// Engine is a document layout service on this host.
type Engine interface {
	// Identity names the engine and the output-affecting settings it pins,
	// but not its deployment address, so the descriptor stays portable.
	Identity() string
	// LocalOnly reports whether every request provably stays on this host.
	LocalOnly() bool
	Analyze(ctx context.Context, source Source) (Analysis, error)
}

// Profile configures a provider.
type Profile struct {
	Engine Engine
}

// Provider renders PDFs and images through one local engine.
type Provider struct {
	engine     Engine
	descriptor document.RenditionDescriptor
}

var _ document.RenditionProvider = (*Provider)(nil)

// Descriptor returns the identity New would produce for engineIdentity.
func Descriptor(engineIdentity string) (document.RenditionDescriptor, error) {
	if engineIdentity == "" || strings.ContainsAny(engineIdentity, "\x00\r\n") {
		return document.RenditionDescriptor{}, errors.New("layout: engine identity is required")
	}
	policy := strings.Join([]string{policyVersion, engineIdentity,
		strconv.FormatInt(MaxDocumentBytes, 10), strconv.FormatInt(MaxPages, 10)}, "\x00")
	return document.NewRenditionDescriptor(document.RenditionDescriptor{
		ID: ProviderID, ContractVersion: document.RenditionProviderContractVersion,
		PolicyFingerprint: providerutil.SHA256Hex([]byte(policy)), TrustBoundary: document.RenditionTrustLocalProcess,
		SupportedFormats: []document.RenditionFormatCapability{
			{MediaFamily: "pdf", MediaType: "application/pdf", InputKind: document.RenditionInputOriginalFile},
			{MediaFamily: "image", MediaType: "image/png", InputKind: document.RenditionInputOriginalFile},
			{MediaFamily: "image", MediaType: "image/jpeg", InputKind: document.RenditionInputOriginalFile},
		},
		ReturnsStructured: true,
		ArtifactRoles:     []document.EvidenceArtifactRole{document.EvidenceArtifactStructured},
	})
}

// New builds a provider around an engine that stays on this host.
func New(profile Profile) (*Provider, error) {
	if providerutil.IsNil(profile.Engine) {
		return nil, errors.New("layout: engine is required")
	}
	if !profile.Engine.LocalOnly() {
		return nil, errors.New("layout: engine must keep every request on this host")
	}
	descriptor, err := Descriptor(profile.Engine.Identity())
	if err != nil {
		return nil, err
	}
	return &Provider{engine: profile.Engine, descriptor: descriptor}, nil
}

// Descriptor returns a defensive copy of the provider identity.
func (p *Provider) Descriptor() document.RenditionDescriptor {
	if p == nil {
		return document.RenditionDescriptor{}
	}
	return providerutil.CloneDescriptor(p.descriptor)
}

// PDFPasswords lets the daemon open encrypted PDFs before analysis.
func (p *Provider) PDFPasswords() ([]string, bool, error) { return []string{}, true, nil }

// Render verifies the source, asks the engine for its layout, and maps the
// result onto the source's own pages.
func (p *Provider) Render(
	ctx context.Context, upload document.AuthorizedUpload, authorization document.RenditionAuthorization,
) (document.RenditionResult, error) {
	if p == nil {
		return document.RenditionResult{}, errors.New("layout: provider is required")
	}
	metadata := upload.Metadata()
	if metadata.ByteLength < 1 || metadata.ByteLength > MaxDocumentBytes {
		return document.RenditionResult{}, rejected("source exceeds the layout byte limit")
	}
	operation, err := providerutil.NewOperation(ctx, provider, authorization.ExpiresAt, 0)
	if err != nil {
		return document.RenditionResult{}, err
	}
	defer operation.Cancel()
	started := recordtime.Now().UTC()
	data, err := operation.ReadUpload(upload)
	if err != nil {
		return document.RenditionResult{}, err
	}
	data, uploadSHA256, err := providerutil.DecryptUpload(operation.Context(), provider, upload, data, MaxDocumentBytes)
	if err != nil {
		return document.RenditionResult{}, err
	}
	pages, err := p.pageCount(operation.Context(), metadata, data)
	if err != nil {
		return document.RenditionResult{}, err
	}
	source := Source{Content: data, MediaType: metadata.MediaType, Pages: pages}
	if authorization.DiscloseFilename {
		source.Filename = metadata.Filename
	}
	analysis, err := p.engine.Analyze(operation.Context(), source)
	if err != nil {
		if checkErr := operation.Check(); checkErr != nil {
			return document.RenditionResult{}, checkErr
		}
		return document.RenditionResult{}, classify(err)
	}
	if metadata.MediaFamily == "image" {
		for index := range analysis.Pages {
			analysis.Pages[index].OCR = true
		}
	}
	evidence, provenance, err := buildEvidence(metadata.MediaFamily, pages, analysis, int64(authorization.MaxTotalResultBytes))
	if err != nil {
		return document.RenditionResult{}, err
	}
	newReceipt := func(outputBytes int64) (document.RenditionReceipt, error) {
		return providerutil.NewReceipt(provider, providerutil.Receipt{
			Descriptor: p.descriptor, Authorization: authorization, SourceSHA256: metadata.SHA256, UploadSHA256: uploadSHA256,
			OperationID: "layout-" + authorization.RenditionRequestFingerprint, StartedAt: started, CompletedAt: recordtime.Now().UTC(),
			Warnings: provenance.warnings(),
			Usage:    document.RenditionUsage{Requests: 1, InputBytes: int64(len(data)), OutputBytes: outputBytes, Units: pages},
		})
	}
	result := document.RenditionResult{Evidence: evidence}
	if result.Receipt, err = newReceipt(evidenceBytes(result)); err != nil {
		return document.RenditionResult{}, err
	}
	if providerutil.AllowsStructured(authorization) {
		if result, err = attachProvenance(result, provenance, authorization, newReceipt); err != nil {
			return document.RenditionResult{}, err
		}
	}
	if err := operation.Check(); err != nil {
		return document.RenditionResult{}, err
	}
	return result, nil
}

func (p *Provider) pageCount(ctx context.Context, metadata document.AuthorizedUploadMetadata, data []byte) (int64, error) {
	if metadata.MediaFamily == "image" {
		return 1, nil
	}
	measurements, err := formatdetect.InspectPDF(ctx, data, formatdetect.PDFLimits{
		TextOnly: true, MaxExpandedBytes: MaxDocumentBytes, MaxEntryBytes: MaxDocumentBytes, MaxEntries: 100_000,
	})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return 0, provider.Canceled(ctxErr)
		}
		return 0, provider.Classified(document.RenditionErrorUnsupportedInput, "PDF is malformed or unsupported", err)
	}
	if measurements.Pages < 1 || measurements.Pages > MaxPages {
		return 0, rejected("PDF exceeds the layout page limit")
	}
	return measurements.Pages, nil
}

// classify keeps an engine's own classification and treats any other failure
// as a local service that may come back.
func classify(err error) error {
	if _, ok := errors.AsType[*document.RenditionProviderError](err); ok {
		return err
	}
	return provider.Classified(document.RenditionErrorTransient, "the local layout engine failed", err)
}

// PageProvenanceV1 records where one page's text came from.
type PageProvenanceV1 struct {
	Page       int64  `json:"page"`
	Provenance string `json:"provenance"`
	// Incomplete reports that the engine flagged an error on a page whose
	// text it still returned.
	Incomplete bool `json:"incomplete,omitempty"`
}

const (
	provenanceNative = "native_text"
	provenanceOCR    = "ocr"
	provenanceFailed = "ocr_failed_placeholder"
)

// EvidenceV1 is the structured provenance artifact.
type EvidenceV1 struct {
	ContractVersion string             `json:"contract_version"`
	Pages           []PageProvenanceV1 `json:"pages"`
}

func (value EvidenceV1) warnings() []string {
	var ocr, failed, degraded bool
	for _, page := range value.Pages {
		ocr = ocr || page.Provenance == provenanceOCR
		failed = failed || page.Provenance == provenanceFailed
		degraded = degraded || page.Provenance == provenanceFailed || page.Incomplete
	}
	var warnings []string
	if ocr {
		warnings = append(warnings, document.RenditionWarningMachineOCR)
	}
	if failed {
		warnings = append(warnings, document.RenditionWarningPartialOCRFailure)
	}
	if degraded {
		warnings = append(warnings, document.RenditionWarningDegradedProvenance)
	}
	return warnings
}

func buildEvidence(family string, pages int64, analysis Analysis, budget int64) (document.SourceEvidenceV1, EvidenceV1, error) {
	byNumber := make(map[int64]Page, len(analysis.Pages))
	for _, page := range analysis.Pages {
		if page.Number < 1 || page.Number > pages {
			return document.SourceEvidenceV1{}, EvidenceV1{}, provider.Malformed("layout engine named a page outside the source", nil)
		}
		if _, duplicate := byNumber[page.Number]; duplicate {
			return document.SourceEvidenceV1{}, EvidenceV1{}, provider.Malformed("layout engine repeated a page", nil)
		}
		byNumber[page.Number] = page
	}
	if int64(len(byNumber)) != pages {
		return document.SourceEvidenceV1{}, EvidenceV1{}, provider.Malformed("layout engine did not return every page", nil)
	}
	evidence := document.SourceEvidenceV1{
		ContractVersion: document.SourceEvidenceContractV1, Family: family,
		UnitKind: document.EvidenceUnitPage, Completeness: document.EvidenceComplete,
	}
	provenance := EvidenceV1{ContractVersion: EvidenceContractV1, Pages: make([]PageProvenanceV1, 0, pages)}
	for number := int64(1); number <= pages; number++ {
		page := byNumber[number]
		locator := document.SourceEvidenceLocatorV1{
			Kind: document.EvidenceLocatorPage, IndexOrigin: document.EvidenceIndexOriginOne, Start: number, End: number,
		}
		record := PageProvenanceV1{Page: number, Provenance: provenanceNative}
		if page.OCR || family == "image" {
			record.Provenance = provenanceOCR
		}
		readable := strings.TrimSpace(page.Text) != ""
		unit := document.SourceEvidenceUnitV1{Order: len(evidence.Units), Text: page.Text, Locator: locator}
		switch {
		case page.Failed && !readable:
			record.Provenance = provenanceFailed
			unit.Text = "[OCR failed for page " + strconv.FormatInt(number, 10) + "]"
			unit.Omissions = []document.SourceEvidenceOmissionV1{{Kind: document.EvidenceOmissionField, Field: "text", Reason: "ocr_failed"}}
		case page.Failed:
			record.Incomplete = true
			unit.Omissions = []document.SourceEvidenceOmissionV1{{Kind: document.EvidenceOmissionField, Field: "text", Reason: "layout_engine_page_error"}}
		case !readable && family == "image":
			// Image evidence needs a unit, so a blank scan keeps a marked placeholder.
			unit.Text = "[No readable text on page " + strconv.FormatInt(number, 10) + "]"
			unit.Omissions = []document.SourceEvidenceOmissionV1{{Kind: document.EvidenceOmissionField, Field: "text", Reason: "no_readable_text"}}
		case !readable:
			unit = document.SourceEvidenceUnitV1{}
		}
		var observation any
		if unit.Text == "" {
			evidence.Completeness = document.EvidencePartial
			evidence.Omissions = append(evidence.Omissions, document.SourceEvidenceOmissionV1{
				Kind: document.EvidenceOmissionUnit, Reason: "no_readable_text", Locator: &locator,
			})
			observation = evidence.Omissions[len(evidence.Omissions)-1]
		} else {
			if len(unit.Omissions) != 0 {
				evidence.Completeness = document.EvidencePartial
			}
			evidence.Units = append(evidence.Units, unit)
			observation = unit
		}
		provenance.Pages = append(provenance.Pages, record)
		size, exceeded, err := canonical.BoundedSize(observation, budget)
		if err != nil || exceeded {
			return document.SourceEvidenceV1{}, EvidenceV1{}, rejected("layout evidence exceeds the output limit")
		}
		budget -= size
	}
	unmapped := slices.Clone(analysis.Unmapped)
	slices.Sort(unmapped)
	for _, field := range slices.Compact(unmapped) {
		evidence.Completeness = document.EvidencePartial
		evidence.Omissions = append(evidence.Omissions, document.SourceEvidenceOmissionV1{
			Kind: document.EvidenceOmissionField, Field: field, Reason: "layout content is not mapped to a page",
		})
	}
	if err := document.ValidateSourceEvidenceV1(evidence); err != nil {
		return document.SourceEvidenceV1{}, EvidenceV1{}, provider.Malformed("layout evidence is invalid", err)
	}
	return evidence, provenance, nil
}

// attachProvenance adds the per-page provenance artifact only when the whole
// result still fits; otherwise the page evidence is kept without it.
func attachProvenance(
	result document.RenditionResult, provenance EvidenceV1, authorization document.RenditionAuthorization,
	newReceipt func(int64) (document.RenditionReceipt, error),
) (document.RenditionResult, error) {
	payload, err := canonical.Marshal(provenance)
	if err != nil {
		return document.RenditionResult{}, provider.Malformed("layout provenance cannot be encoded", err)
	}
	if len(payload) > authorization.MaxArtifactBytes || authorization.MaxArtifacts < 1 {
		return result, nil
	}
	checksum := providerutil.SHA256Hex(payload)
	candidate := result
	candidate.Artifacts = []document.RenditionArtifact{{
		Role: document.EvidenceArtifactStructured, MediaType: "application/json", Payload: payload, SHA256: checksum,
	}}
	candidate.Evidence.Artifacts = []document.SourceEvidenceArtifactV1{{
		Pointer: evidencePointer, ProviderID: "layout", Role: document.EvidenceArtifactStructured, SHA256: checksum,
	}}
	if candidate.Receipt, err = newReceipt(evidenceBytes(candidate)); err != nil {
		return document.RenditionResult{}, err
	}
	encoded, err := json.Marshal(candidate)
	if err != nil {
		return document.RenditionResult{}, provider.Malformed("layout result cannot be encoded", err)
	}
	if len(encoded) > authorization.MaxTotalResultBytes {
		return result, nil
	}
	return candidate, nil
}

func evidenceBytes(result document.RenditionResult) int64 {
	var total int64
	for _, unit := range result.Evidence.Units {
		total += int64(len(unit.Text))
	}
	for _, artifact := range result.Artifacts {
		total += int64(len(artifact.Payload))
	}
	return total
}

func rejected(message string) error {
	return provider.Classified(document.RenditionErrorPolicyRejected, message, nil)
}

// String keeps fmt from printing source bytes.
func (source Source) String() string {
	return fmt.Sprintf("layout.Source{%s, %d bytes, %d pages}", source.MediaType, len(source.Content), source.Pages)
}
