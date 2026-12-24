// Package ooxml implements the bounded local text reader for Word, Excel and
// PowerPoint packages (DOCX, XLSX and PPTX).
//
// It reads each package in memory with the standard library: no converter, no
// subprocess and no network. A document either reads completely within its
// bounds or is rejected; nothing is truncated.
package ooxml

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/internal/formatdetect"
	"go.kenn.io/docbank/document/internal/providerutil"
	"go.kenn.io/docbank/internal/recordtime"
	"golang.org/x/text/unicode/norm"
)

const (
	providerID = "ooxml.in-process-v1"
	provider   = providerutil.Provider("ooxml")
	// Changes to admission, reading, budgets or counting need a new version.
	policyVersion = "ooxml/v2:docx=markdown-degraded;xlsx=sheet-tables;pptx=slide-markdown;" +
		"cached-values-only;no-formulas;no-comments-notes-headers;external-hyperlinks-dropped;other-external-rejected;" +
		"doctype-rejected;complete-or-reject;work=256MiB;part=64MiB;depth=256;cell=128KiB;LF-NFC"
	// policyVersionBeforeHyperlinks is the identity before hyperlink-only
	// packages were admitted. It exists so the daemon can find the consent an
	// earlier release recorded, and it refuses what that release refused.
	policyVersionBeforeHyperlinks = "ooxml/v1:docx=markdown-degraded;xlsx=sheet-tables;pptx=slide-markdown;" +
		"cached-values-only;no-formulas;no-comments-notes-headers;external-targets-rejected;" +
		"doctype-rejected;complete-or-reject;work=256MiB;part=64MiB;depth=256;cell=128KiB;LF-NFC"

	docxMediaType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	xlsxMediaType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	pptxMediaType = "application/vnd.openxmlformats-officedocument.presentationml.presentation"
)

// Profile fixes the source size and the virtual units a rendering may take.
// Zero is invalid.
type Profile struct {
	MaxDocumentBytes int64
	MaxUnits         int64
	// BeforeHyperlinkDrop reproduces the identity and the behavior this reader
	// had when any external relationship refused the package.
	BeforeHyperlinkDrop bool
}

// Provider reads verified DOCX, XLSX and PPTX bytes without network access.
type Provider struct {
	descriptor document.RenditionDescriptor
	profile    Profile
}

// formats lists what the reader handles, with each format's catalog identity.
var formats = []struct{ id, family, mediaType string }{
	{"docx", "word", docxMediaType},
	{"xlsx", "spreadsheet", xlsxMediaType},
	{"pptx", "presentation", pptxMediaType},
}

// New snapshots validated limits into an immutable provider identity.
func New(profile Profile) (*Provider, error) {
	if profile.MaxDocumentBytes < 1 || profile.MaxDocumentBytes > formatdetect.MaxDocumentBytes {
		return nil, fmt.Errorf("ooxml: max document bytes must be between 1 and %d", formatdetect.MaxDocumentBytes)
	}
	if profile.MaxUnits < 1 || profile.MaxUnits > 1_000_000 {
		return nil, errors.New("ooxml: max units must be between 1 and 1000000")
	}
	capabilities := make([]document.RenditionFormatCapability, 0, len(formats))
	for _, format := range formats {
		capabilities = append(capabilities, document.RenditionFormatCapability{
			MediaFamily: format.family, MediaType: format.mediaType, InputKind: document.RenditionInputOriginalFile})
	}
	version := policyVersion
	if profile.BeforeHyperlinkDrop {
		version = policyVersionBeforeHyperlinks
	}
	identity := version + "\x00" + formatdetect.DetectionImplementationID + "\x00" +
		strconv.FormatInt(profile.MaxDocumentBytes, 10) + "\x00" + strconv.FormatInt(profile.MaxUnits, 10)
	descriptor, err := document.NewRenditionDescriptor(document.RenditionDescriptor{
		ID: providerID, ContractVersion: document.RenditionProviderContractVersion,
		PolicyFingerprint: providerutil.SHA256Hex([]byte(identity)), TrustBoundary: document.RenditionTrustLocalProcess,
		SupportedFormats: capabilities, ReturnsStructured: true,
		ArtifactRoles: []document.EvidenceArtifactRole{document.EvidenceArtifactStructured},
	})
	if err != nil {
		return nil, fmt.Errorf("ooxml: descriptor: %w", err)
	}
	return &Provider{descriptor: descriptor, profile: profile}, nil
}

// Descriptor returns a defensive copy of the provider identity.
func (p *Provider) Descriptor() document.RenditionDescriptor {
	if p == nil {
		return document.RenditionDescriptor{}
	}
	return providerutil.CloneDescriptor(p.descriptor)
}

// unit is one piece of evidence before it is charged to the budget.
type unit struct {
	name string
	text string
}

// Render reads one authorized package and returns its text as evidence: one
// unit per sheet for XLSX, one per slide for PPTX and one unit for DOCX.
func (p *Provider) Render(
	ctx context.Context, upload document.AuthorizedUpload, authorization document.RenditionAuthorization,
) (document.RenditionResult, error) {
	if p == nil {
		return document.RenditionResult{}, errors.New("ooxml: provider is required")
	}
	metadata := upload.Metadata()
	if metadata.ByteLength < 1 || metadata.ByteLength > p.profile.MaxDocumentBytes {
		return document.RenditionResult{}, rejected("input exceeds the Office byte limit")
	}
	if err := ctx.Err(); err != nil {
		return document.RenditionResult{}, provider.Canceled(err)
	}
	started := recordtime.Now().UTC()
	data, err := providerutil.ReadAuthorizedUpload(ctx, upload, metadata, string(provider))
	if err != nil {
		return document.RenditionResult{}, err
	}
	format, err := p.detect(ctx, data, metadata)
	if err != nil {
		return document.RenditionResult{}, err
	}
	reader, err := formatdetect.NewReaderContext(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return document.RenditionResult{}, classify(ctx, err)
	}
	budget := providerutil.NewBudget(p.profile.MaxUnits, int64(authorization.MaxTotalResultBytes))
	files := newArchive(ctx, reader.File)
	dropped, err := files.hyperlinkTargets()
	if err == nil && dropped > 0 && p.profile.BeforeHyperlinkDrop {
		err = errMalformed
	}
	if err != nil {
		return document.RenditionResult{}, classify(ctx, err)
	}
	units, err := readUnits(ctx, format, files, &budget)
	if err != nil {
		return document.RenditionResult{}, classify(ctx, err)
	}
	evidence, err := buildEvidence(format, units)
	if err != nil {
		return document.RenditionResult{}, classify(ctx, err)
	}
	var warnings []string
	if evidence.Completeness == document.EvidenceDegradedProvenance {
		warnings = []string{document.RenditionWarningDegradedProvenance}
	}
	if dropped > 0 {
		warnings = append(warnings, document.HyperlinkTargetsDroppedWarning(int64(dropped)))
	}
	receipt, err := providerutil.NewReceipt(provider, providerutil.Receipt{
		Descriptor: p.descriptor, Authorization: authorization, SourceSHA256: metadata.SHA256,
		OperationID: "ooxml-" + authorization.RenditionRequestFingerprint, StartedAt: started,
		CompletedAt: recordtime.Now().UTC(), Warnings: warnings,
		Usage: document.RenditionUsage{Requests: 1, InputBytes: int64(len(data)),
			OutputBytes: budget.OutputBytes(), Units: budget.Units()},
	})
	if err != nil {
		return document.RenditionResult{}, err
	}
	result := document.RenditionResult{Evidence: evidence, Receipt: receipt}
	if err := document.ValidateRenditionResult(p.descriptor, authorization, result); err != nil {
		return document.RenditionResult{}, classify(ctx, errLimit)
	}
	if err := ctx.Err(); err != nil {
		return document.RenditionResult{}, provider.Canceled(err)
	}
	return result, nil
}

// detect proves the bytes are the format the upload declares, so a package of
// another family never reaches a reader that would misread it.
func (p *Provider) detect(ctx context.Context, data []byte, metadata document.AuthorizedUploadMetadata) (string, error) {
	var id string
	for _, format := range formats {
		if format.family == metadata.MediaFamily && format.mediaType == metadata.MediaType {
			id = format.id
		}
	}
	if id == "" {
		return "", unsupported()
	}
	detected, err := formatdetect.DetectFormatContext(ctx, bytes.NewReader(data), int64(len(data)), metadata.MediaType)
	if err != nil {
		return "", classify(ctx, errMalformed)
	}
	if detected.ID != id {
		return "", unsupported()
	}
	return id, nil
}

// readUnits reads the package's text, charging each unit to the budget before
// the next is read.
func readUnits(ctx context.Context, format string, files *archive, budget *providerutil.Budget) ([]unit, error) {
	next := func(read func(maxRunes int64) (string, error)) (string, error) {
		maxRunes, ok := budget.MaxRunes()
		if !ok {
			return "", errLimit
		}
		text, err := read(maxRunes)
		if err != nil {
			return "", err
		}
		text = norm.NFC.String(strings.ReplaceAll(text, "\r", "\n"))
		if !utf8.ValidString(text) || !budget.Take(text) {
			return "", errLimit
		}
		return text, nil
	}
	switch format {
	case "docx":
		text, err := next(func(maxRunes int64) (string, error) { return readDocx(ctx, files, maxRunes) })
		return []unit{{text: text}}, err
	case "xlsx":
		sheets, shared, err := readWorkbook(ctx, files)
		if err != nil {
			return nil, err
		}
		units := make([]unit, 0, len(sheets))
		for _, sheet := range sheets {
			text, err := next(func(maxRunes int64) (string, error) { return readSheet(ctx, files, sheet.part, shared, maxRunes) })
			if err != nil {
				return nil, err
			}
			units = append(units, unit{name: sheet.name, text: text})
		}
		return units, nil
	default:
		parts, err := slideOrder(ctx, files)
		if err != nil {
			return nil, err
		}
		units := make([]unit, 0, len(parts))
		for _, part := range parts {
			text, err := next(func(maxRunes int64) (string, error) { return readSlide(ctx, files, part, maxRunes) })
			if err != nil {
				return nil, err
			}
			units = append(units, unit{text: text})
		}
		return units, nil
	}
}

// buildEvidence binds the read text to the family's natural locators. A Word
// document has no page boundaries in its XML, so it is one generic unit that
// carries the degraded-provenance warning, as plain text does.
func buildEvidence(format string, units []unit) (document.SourceEvidenceV1, error) {
	readable := false
	for _, unit := range units {
		readable = readable || strings.TrimSpace(unit.text) != ""
	}
	if !readable {
		return document.SourceEvidenceV1{}, errMalformed
	}
	if format == "docx" {
		return providerutil.DegradedEvidence("word", units[0].text, "Word documents have no page boundaries"), nil
	}
	family, kind, locator := "spreadsheet", document.EvidenceUnitSheet, document.EvidenceLocatorSheet
	if format == "pptx" {
		family, kind, locator = "presentation", document.EvidenceUnitSlide, document.EvidenceLocatorSlide
	}
	evidence := document.SourceEvidenceV1{ContractVersion: document.SourceEvidenceContractV1,
		Family: family, UnitKind: kind, Completeness: document.EvidenceComplete}
	for index, unit := range units {
		position := int64(index + 1)
		evidence.Units = append(evidence.Units, document.SourceEvidenceUnitV1{Order: index, Text: unit.text,
			Locator: document.SourceEvidenceLocatorV1{Kind: locator, IndexOrigin: document.EvidenceIndexOriginOne,
				Start: position, End: position, Name: norm.NFC.String(unit.name)}})
	}
	if err := document.ValidateSourceEvidenceV1(evidence); err != nil {
		return document.SourceEvidenceV1{}, errMalformed
	}
	return evidence, nil
}

// classify maps a reader failure to the provider error classes: canceled work
// stops quietly, an exceeded bound is rejected for good, and anything else
// means the package is not readable text.
func classify(ctx context.Context, err error) error {
	switch {
	case ctx.Err() != nil:
		return provider.Canceled(ctx.Err())
	case errors.Is(err, errLimit):
		return rejected("Office document exceeds its bounds")
	default:
		return unsupported()
	}
}

func rejected(message string) error {
	return provider.Classified(document.RenditionErrorPolicyRejected, message, nil)
}

func unsupported() error {
	return provider.Classified(document.RenditionErrorUnsupportedInput,
		"Office document is malformed, empty or unsupported", nil)
}

var _ document.RenditionProvider = (*Provider)(nil)
