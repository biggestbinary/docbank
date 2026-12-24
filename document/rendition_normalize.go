package document

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// BuildRenditionV1 derives sanitized Markdown, normalized units, and lexical
// spans from exactly one validated normalized-evidence/v1 authority.
func BuildRenditionV1(evidence NormalizedEvidenceV1, policy RenditionPolicy) (RenditionV1, error) {
	return buildRenditionV1(evidence, policy, maxEvidenceUnits)
}

// buildRenditionV1 builds a rendition of at most unitCap units. Cutting a unit
// at its headings never takes the room the units after it need.
func buildRenditionV1(evidence NormalizedEvidenceV1, policy RenditionPolicy, unitCap int) (RenditionV1, error) {
	if err := policy.validate(); err != nil {
		return RenditionV1{}, err
	}
	_, evidenceChecksum, err := MarshalNormalizedEvidenceV1(evidence)
	if err != nil {
		return RenditionV1{}, fmt.Errorf("validate rendition evidence: %w", err)
	}

	result := RenditionV1{
		Completeness:     evidence.Completeness,
		ContractVersion:  RenditionContractV1,
		EvidenceChecksum: evidenceChecksum,
		Units:            make([]NormalizedUnitV1, 0, len(evidence.Units)),

		imageUnderstanding: policy.imageUnderstanding,
	}
	if evidence.Completeness == EvidenceDegradedProvenance {
		result.Warnings = []RenditionWarningV1{{Code: "degraded_provenance"}}
	}

	var context headingContext
	markdownUnits := make([]string, 0, len(evidence.Units))
	// unitMarkdown and pieceOffset place each unit in its Markdown block: the
	// block's index in markdownUnits and the unit's byte offset inside it.
	var unitMarkdown, pieceOffset []int
	remaining := policy.maxDocumentChars
	truncated := false
	for position, evidenceUnit := range evidence.Units {
		presentation := renditionPresentation(evidenceUnit, policy.imageUnderstanding, len(markdownUnits) == 0)
		overhead := utf8.RuneCountInString(presentation + strings.Repeat(unitSeparator, min(len(markdownUnits), 1)))
		unitBudget := min(policy.maxUnitRunes, max(remaining-overhead, 0))
		text, sourceTruncated, renditionTruncated, err := sanitizeRenditionUnit(
			evidenceUnit, policy.imageUnderstanding, policy.maxLinkChars, policy.maxSourceUnitBytes, unitBudget,
		)
		if err != nil {
			return RenditionV1{}, fmt.Errorf("render evidence unit %d: %w", evidenceUnit.Order, err)
		}
		if policy.imageUnderstanding && isImageUnderstandingUnit(evidenceUnit.HeadingPath) {
			prefix := imageRenditionPrefix(text, max(remaining-overhead-1, 0))
			renditionTruncated = renditionTruncated || len(prefix) != len(text)
			text = prefix
		}
		truncated = truncated || sourceTruncated || renditionTruncated
		pieces := []renditionSection{{text: text, headingPath: evidenceUnit.HeadingPath}}
		// Text without a provider heading path takes the heading path of the
		// Markdown it sits in: it is cut at its own headings, and a unit with
		// none continues the heading still open from the units before it.
		if !policy.imageUnderstanding && len(evidenceUnit.HeadingPath) == 0 && text != "" {
			// Every unit after this one keeps one slot of its own.
			room := unitCap - len(result.Units) - (len(evidence.Units) - position - 1)
			if sections := context.split(text, room); sections != nil {
				pieces = sections
			} else {
				pieces[0].headingPath = context.continues()
			}
		}
		consumed := 0
		for _, piece := range pieces {
			unitMarkdown = append(unitMarkdown, len(markdownUnits))
			pieceOffset = append(pieceOffset, consumed)
			consumed += len(piece.text)
			unit := normalizedRenditionUnit(evidenceUnit, piece.text)
			unit.HeadingPath = append([]string(nil), piece.headingPath...)
			unit.Order = len(result.Units)
			unit.refreshIdentity()
			result.Units = append(result.Units, unit)
			if piece.text != "" {
				result.LexicalSegments = append(result.LexicalSegments,
					lexicalSegments(unit, len(result.LexicalSegments), policy.maxSegmentRunes)...)
			}
		}
		if text != "" {
			projected := text
			if policy.imageUnderstanding && isImageUnderstandingUnit(evidenceUnit.HeadingPath) {
				projected, _ = imageRenditionBlock(text)
			}
			remaining = max(0, remaining-overhead-utf8.RuneCountInString(projected))
			markdownUnits = append(markdownUnits, presentation+projected)
		}
	}
	if truncated {
		result.Warnings = append(result.Warnings, RenditionWarningV1{Code: "truncated"})
	}

	if len(markdownUnits) == 0 && len(evidence.Units) != 0 {
		return RenditionV1{}, invalidRenditionError("evidence produced no readable text")
	}
	if len(markdownUnits) > 0 {
		result.Markdown = []byte(strings.Join(markdownUnits, unitSeparator) + "\n")
	}
	if !policy.imageUnderstanding && len(markdownUnits) > 0 {
		blockStart := make([]int, len(markdownUnits))
		for index := 1; index < len(markdownUnits); index++ {
			blockStart[index] = blockStart[index-1] + len(markdownUnits[index-1]) + len(unitSeparator)
		}
		starts := make([]int, len(result.Units))
		for index, unit := range result.Units {
			starts[index] = -1
			if unit.Text != "" {
				starts[index] = blockStart[unitMarkdown[index]] + pieceOffset[index]
			}
		}
		starts = cutUnheadedParts(&result, starts, unitCap, policy.maxSegmentRunes)
		annotateSectionLocators(result.Units, starts, result.Markdown)
	}
	result.MarkdownChecksum = checksumBytes(result.Markdown)
	result.Checksum = renditionChecksum(result)
	return result, nil
}

// unitSeparator joins the Markdown blocks of consecutive evidence units.
const unitSeparator = "\n\n---\n\n"

func normalizedRenditionUnit(evidenceUnit NormalizedEvidenceUnitV1, text string) NormalizedUnitV1 {
	unit := NormalizedUnitV1{
		EvidenceUnitID: evidenceUnit.ID,
		HeadingPath:    append([]string(nil), evidenceUnit.HeadingPath...),
		Locator:        evidenceUnit.Locator,
		Order:          evidenceUnit.Order,
		Text:           text,
	}
	unit.refreshIdentity()
	return unit
}

// refreshIdentity derives the checksum and ID from the unit's other fields.
func (unit *NormalizedUnitV1) refreshIdentity() {
	unit.Checksum = renditionUnitChecksum(unit.EvidenceUnitID, unit.Order, unit.Text, unit.HeadingPath, unit.Locator)
	unit.ID = "rendition_unit_" + unit.Checksum
}

// renditionUnitChecksum is the identity of a rendition unit. Section anchors,
// hashes and spans are derived from the finished Markdown and stay outside it.
func renditionUnitChecksum(evidenceUnitID string, order int, text string, headingPath []string, locator EvidenceLocatorV1) string {
	return checksumStrings(
		RenditionContractV1, evidenceUnitID, strconv.Itoa(order), text,
		strings.Join(headingPath, "\x00"),
		string(locator.Kind), string(locator.IndexOrigin),
		strconv.FormatInt(locator.Start, 10), strconv.FormatInt(locator.End, 10), locator.Name,
	)
}

func lexicalSegments(unit NormalizedUnitV1, firstOrder, maxRunes int) []LexicalSegmentV1 {
	runes := []rune(unit.Text)
	segments := make([]LexicalSegmentV1, 0, (len(runes)+maxRunes-1)/maxRunes)
	for start := 0; start < len(runes); start += maxRunes {
		end := min(start+maxRunes, len(runes))
		segment := LexicalSegmentV1{
			CharStart: start, CharEnd: end, Order: firstOrder + len(segments),
			Text: string(runes[start:end]), UnitID: unit.ID,
		}
		segment.Checksum = checksumStrings(
			RenditionContractV1, unit.ID, strconv.Itoa(segment.Order),
			strconv.Itoa(segment.CharStart), strconv.Itoa(segment.CharEnd), segment.Text,
		)
		segment.ID = "lexical_segment_" + segment.Checksum
		segments = append(segments, segment)
	}
	return segments
}

func renditionChecksum(rendition RenditionV1) string {
	parts := []string{
		RenditionContractV1, rendition.EvidenceChecksum, string(rendition.Completeness), rendition.MarkdownChecksum,
	}
	for _, unit := range rendition.Units {
		parts = append(parts, unit.Checksum)
	}
	for _, segment := range rendition.LexicalSegments {
		parts = append(parts, segment.Checksum)
	}
	for _, warning := range rendition.Warnings {
		parts = append(parts, warning.Code)
	}
	return checksumStrings(parts...)
}

func checksumBytes(value []byte) string {
	digest := sha256.Sum256(value)
	return hex.EncodeToString(digest[:])
}
