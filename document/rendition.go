package document

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// RenditionContractV1 identifies the durable, sanitized rendition contract.
const RenditionContractV1 = "rendition/v1"

// Rendition warning codes. They tell a consumer how far to trust retained text:
// a converted or machine-read rendition is weaker evidence than a native one.
const (
	// RenditionWarningDegradedProvenance marks text whose position in the
	// source is not identified, or one page replaced by an OCR placeholder.
	RenditionWarningDegradedProvenance = "degraded_provenance"
	// RenditionWarningConvertedFormat marks text read after a format conversion:
	// an Office, OpenDocument, RTF or Visio file turned into a PDF, or a
	// web archive saved under a Word name.
	RenditionWarningConvertedFormat = "converted_format"
	// RenditionWarningMachineOCR marks a rendition where one or more pages came
	// from local machine OCR instead of an embedded text layer.
	RenditionWarningMachineOCR = "machine_ocr"
	// RenditionWarningPartialOCRFailure marks a rendition where one or more
	// pages carry an "[OCR failed for page N]" placeholder.
	RenditionWarningPartialOCRFailure = "partial_ocr_failure"
	// renditionWarningHyperlinkTargetsDropped prefixes the warning for an
	// Office file whose external hyperlink targets were left out of the text.
	// It is followed by a dot and the number of targets dropped.
	renditionWarningHyperlinkTargetsDropped = "hyperlink_targets_dropped"
)

// HyperlinkTargetsDroppedWarning names how many external hyperlink targets a
// reader left out of a rendition. The anchor text stays; the target does not,
// so a consumer that follows links cannot be sent anywhere by the document.
func HyperlinkTargetsDroppedWarning(count int64) string {
	return renditionWarningHyperlinkTargetsDropped + "." + strconv.FormatInt(count, 10)
}

func isHyperlinkTargetsDroppedWarning(code string) bool {
	count, found := strings.CutPrefix(code, renditionWarningHyperlinkTargetsDropped+".")
	if !found || count == "" || len(count) > 18 {
		return false
	}
	for _, digit := range count {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return count == "0" || count[0] != '0'
}

// RenditionProvenanceWarnings returns, in order and without repeats, the
// receipt warnings that tell a consumer how much to trust the text. A build
// retains these beside its own warnings; other receipt codes stay in the receipt.
func RenditionProvenanceWarnings(receiptWarnings []string) []string {
	var kept []string
	for _, code := range receiptWarnings {
		if IsRenditionProvenanceWarning(code) && !slices.Contains(kept, code) {
			kept = append(kept, code)
		}
	}
	return kept
}

// IsRenditionProvenanceWarning reports whether code is a retained provenance
// or confidence warning.
func IsRenditionProvenanceWarning(code string) bool {
	switch code {
	case RenditionWarningConvertedFormat, RenditionWarningMachineOCR, RenditionWarningPartialOCRFailure:
		return true
	}
	return isHyperlinkTargetsDroppedWarning(code)
}

// PDFTextProviderID identifies the local PDF text extractor for safe crash recovery.
const PDFTextProviderID = "pdftext.in-process-v1"

// LocalTextProviderID identifies the composite local-text provider. It runs
// in process, so an interrupted call is safe to repeat.
const LocalTextProviderID = "localtext.in-process-v1"

// Sanitizer bounds fixed for rendition/v1. They are part of the policy
// identity so a future change splits shared builds instead of reusing them.
const (
	renditionMaxSourceUnitBytes = 4_000_000
	renditionMaxLinkChars       = 2_048
)

// RenditionLimits are the profile-owned bounds applied while building a
// rendition: the whole-document budget, the per-unit truncation point, and
// the lexical segment size.
type RenditionLimits struct {
	MaxDocumentChars int
	MaxUnitRunes     int
	MaxSegmentRunes  int
}

// RenditionPolicy binds rendition construction to one immutable set of
// limits. Renditions never chunk, so it carries no chunk bounds.
type RenditionPolicy struct {
	imageUnderstanding bool
	maxDocumentChars   int
	maxUnitRunes       int
	maxSegmentRunes    int
	maxSourceUnitBytes int
	maxLinkChars       int
}

// NewRenditionPolicy returns a policy that truncates every unit at the
// supplied profile limits and segments text at the lexical segment size.
func NewRenditionPolicy(limits RenditionLimits) (RenditionPolicy, error) {
	policy := RenditionPolicy{
		maxDocumentChars:   limits.MaxDocumentChars,
		maxUnitRunes:       limits.MaxUnitRunes,
		maxSegmentRunes:    limits.MaxSegmentRunes,
		maxSourceUnitBytes: renditionMaxSourceUnitBytes,
		maxLinkChars:       renditionMaxLinkChars,
	}
	if err := policy.validate(); err != nil {
		return RenditionPolicy{}, err
	}
	return policy, nil
}

func (p RenditionPolicy) validate() error {
	if p.maxDocumentChars <= 0 {
		return errors.New("rendition policy max document chars must be positive")
	}
	if p.maxUnitRunes <= 0 || p.maxUnitRunes > maxEvidenceUnitRunes {
		return fmt.Errorf("rendition policy max unit runes must be between 1 and %d", maxEvidenceUnitRunes)
	}
	if p.maxSegmentRunes <= 0 || p.maxSegmentRunes > maxEvidenceSegmentRunes {
		return fmt.Errorf("rendition policy max segment runes must be between 1 and %d", maxEvidenceSegmentRunes)
	}
	if p.maxSourceUnitBytes <= 0 || p.maxLinkChars <= 0 {
		return errors.New("rendition policy sanitizer bounds must be positive")
	}
	return nil
}

// Limits returns the profile-owned bounds carried by the policy.
func (p RenditionPolicy) Limits() RenditionLimits {
	return RenditionLimits{
		MaxDocumentChars: p.maxDocumentChars, MaxUnitRunes: p.maxUnitRunes, MaxSegmentRunes: p.maxSegmentRunes,
	}
}

// RenditionWarningV1 records a non-fatal loss of source provenance while
// retaining sanitized readable evidence.
type RenditionWarningV1 struct {
	Code string
}

// NormalizedUnitV1 is one sanitized text unit with a stable link to its
// canonical evidence unit.
type NormalizedUnitV1 struct {
	Checksum       string
	EvidenceUnitID string
	HeadingPath    []string
	ID             string
	Locator        EvidenceLocatorV1
	Order          int
	Text           string
}

// LexicalSegmentV1 is one model-independent, half-open rune span in a
// normalized rendition unit.
type LexicalSegmentV1 struct {
	CharEnd   int
	CharStart int
	Checksum  string
	ID        string
	Order     int
	Text      string
	UnitID    string
}

// RenditionV1 contains every durable output derived from the same normalized
// evidence walk. Checksum covers the complete rendition manifest; Markdown and
// its checksum are retained independently for blob storage.
type RenditionV1 struct {
	Checksum         string
	Completeness     EvidenceCompleteness
	ContractVersion  string
	EvidenceChecksum string
	LexicalSegments  []LexicalSegmentV1
	Markdown         []byte
	MarkdownChecksum string
	Units            []NormalizedUnitV1
	Warnings         []RenditionWarningV1

	imageUnderstanding bool
}

func invalidRenditionError(reason string) error {
	return errors.New("invalid rendition: " + reason)
}
