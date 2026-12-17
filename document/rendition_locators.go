package document

import (
	"bytes"
	"math"
	"sort"
	"strings"
	"unicode/utf8"
)

// annotateSectionLocators gives each rendition unit the heading section its
// text sits in, read from the finished Markdown exactly as the retained-text
// outline reads it (see AssignSectionAnchors): the unit's locator gains the
// section's anchor, hash, 1-based line span and half-open rune span. starts[i]
// is the byte offset of unit i in markdown, or negative when it has no text.
//
// A unit outside every heading, or one that spans several sibling sections,
// keeps its plain locator, so a section locator always reads back through the
// outline. A rendition too large to navigate keeps plain locators. The rune
// spans do not
// count the Docbank frontmatter envelope yet; EnvelopeRenditionV1 adds it.
func annotateSectionLocators(units []NormalizedUnitV1, starts []int, markdown []byte) {
	if len(markdown) == 0 || len(markdown) > MaxTextNavigationBytes ||
		bytes.Count(markdown, []byte{'\n'}) > MaxTextNavigationLineBreaks {
		return
	}
	headings, err := ScanMarkdownHeadings(markdown, NewMarkdownSectionParser(), MaxTextNavigationHeadings)
	if err != nil {
		return
	}
	spans := newSectionSpans(markdown, headings)
	for i := range units {
		if starts[i] < 0 || units[i].Text == "" {
			continue
		}
		offset := starts[i] + len(units[i].Text) - len(strings.TrimLeft(units[i].Text, " \t\r\n"))
		end := starts[i] + len(strings.TrimRight(units[i].Text, " \t\r\n"))
		// A unit names a section only when one section holds all of its text.
		// Text before the first heading, and a unit that runs across sibling
		// headings, names none: no outline entry could be read back for it.
		if section := spans.innermost(offset); section != nil && end <= section.byteEnd {
			units[i].Locator.setSection(*section)
		}
	}
}

type sectionSpan struct {
	anchorID, headingSlug, contentSHA256 string
	lineStart, lineEnd                   int
	runeStart, runeEnd                   int
	byteStart, byteEnd                   int
}

func (l *EvidenceLocatorV1) setSection(s sectionSpan) {
	l.AnchorID, l.HeadingSlug, l.ContentSHA256 = s.anchorID, s.headingSlug, s.contentSHA256
	l.LineStart, l.LineEnd, l.RuneStart, l.RuneEnd = s.lineStart, s.lineEnd, s.runeStart, s.runeEnd
}

type sectionSpans []sectionSpan

// newSectionSpans lists the heading sections of markdown in heading order. A
// section runs to the next heading of the same or a shallower level, so it
// holds its subsections, as an outline entry does.
func newSectionSpans(markdown []byte, headings []MarkdownHeading) sectionSpans {
	if len(headings) == 0 {
		return nil
	}
	inputs := make([]SectionHeading, len(headings))
	for i, heading := range headings {
		inputs[i] = heading.SectionHeading()
	}
	anchors := AssignSectionAnchors(inputs)
	spans := make(sectionSpans, len(headings))
	var stack []int
	for i, heading := range headings {
		for len(stack) > 0 && headings[stack[len(stack)-1]].Level >= heading.Level {
			spans[stack[len(stack)-1]].byteEnd = heading.Offset
			stack = stack[:len(stack)-1]
		}
		stack = append(stack, i)
		spans[i].byteStart = heading.Offset
		spans[i].anchorID, spans[i].headingSlug = anchors[i].ID, anchors[i].Alias
	}
	for _, i := range stack {
		spans[i].byteEnd = len(markdown)
	}
	line, runes, prev := 1, 0, 0
	for i := range spans {
		start := spans[i].byteStart
		line += bytes.Count(markdown[prev:start], []byte{'\n'})
		runes += utf8.RuneCount(markdown[prev:start])
		prev = start
		text := markdown[start:spans[i].byteEnd]
		spans[i].contentSHA256 = SectionContentSHA256(text)
		spans[i].lineStart = line
		spans[i].lineEnd = line + bytes.Count(TrimSectionText(text), []byte{'\n'})
		spans[i].runeStart = runes
		spans[i].runeEnd = runes + utf8.RuneCount(text)
	}
	return spans
}

// innermost returns the deepest section holding the byte offset, or nil when
// the offset lies before the first heading.
func (spans sectionSpans) innermost(offset int) *sectionSpan {
	last := sort.Search(len(spans), func(i int) bool { return spans[i].byteStart > offset }) - 1
	for i := last; i >= 0; i-- {
		if offset < spans[i].byteEnd {
			return &spans[i]
		}
	}
	return nil
}

// UnitCut is one heading-scoped piece of a unit's text, in runes.
type UnitCut struct {
	RuneStart, RuneEnd int
}

// RenditionPiece is the stored identity of one rendition unit cut from an
// evidence unit: what a search holds to prove which piece of the evidence text
// a chunk sits in.
type RenditionPiece struct {
	EvidenceUnitID string
	Order          int
	HeadingPath    []string
	Locator        EvidenceLocatorV1
	Checksum       string
}

// unitCuts lists the pieces BuildRenditionV1 cuts raw unit text into at its
// top-level headings, or one piece for text without headings, in runes.
func unitCuts(text string) []UnitCut {
	cuts := headingCuts(text)
	if len(cuts) == 0 {
		return []UnitCut{{RuneStart: 0, RuneEnd: utf8.RuneCountInString(text)}}
	}
	// Cuts ascend, so each rune boundary is counted from the previous one
	// instead of from the start of the text.
	result := make([]UnitCut, len(cuts))
	offset, runes := 0, 0
	advance := func(to int) int {
		runes += utf8.RuneCountInString(text[offset:to])
		offset = to
		return runes
	}
	for i, cut := range cuts {
		end := len(text)
		if i+1 < len(cuts) {
			end = cuts[i+1].start
		}
		result[i].RuneStart = advance(cut.start)
		result[i].RuneEnd = advance(end)
	}
	return result
}

// VerifiedUnitCuts returns the rune range in an evidence unit's raw text of each
// stored piece, or nil when the correspondence cannot be proven.
//
// BuildRenditionV1 sanitizes the raw text and then cuts the result at its
// headings, so the stored pieces are not substrings of the raw text, and the
// raw text's own headings need not match them: the sanitizer can drop or
// rewrite a heading, a blockquote or HTML, and a limit can truncate the unit or
// keep only the start of it. This repeats the sanitization with the
// rendition's fixed limits and accepts the stored pieces in one of two shapes:
//
//   - the whole unit, as one stored piece whose checksum is that of the whole
//     sanitized text (a unit with no headings, or one kept whole), and
//   - a unit cut at headings, where the raw text has as many heading pieces as
//     the sanitized text and as were stored, each with the same heading title,
//     and each stored piece reproduces the checksum of its sanitized piece.
//
// The checksum covers a piece's exact text, so a lone stored piece that is only
// the first section of a unit whose later text a budget dropped is never
// mistaken for the whole unit: it fails the first shape, and a lone piece never
// has the several cuts the second shape needs. Anything else returns nil, and a
// chunk of that unit names no section. A unit longer than the sanitizer's byte
// bound is never placed: its stored pieces cover only the bytes that fit.
func VerifiedUnitCuts(rawText string, pieces []RenditionPiece) []UnitCut {
	if len(pieces) == 0 || rawText == "" {
		return nil
	}
	sanitized, sourceTruncated, _, err := sanitizeRenditionMarkdown(rawText, renditionMaxLinkChars, renditionMaxSourceUnitBytes, math.MaxInt32)
	if err != nil || sourceTruncated {
		// The rendition keeps the first renditionMaxSourceUnitBytes of the unit,
		// but its embeddings cover all of it. The stored pieces then describe
		// only the start of the raw text, so a chunk past the bound would be
		// placed in the last stored piece, or in the first when it holds a later
		// heading nobody rendered.
		return nil
	}
	if len(pieces) == 1 {
		if renditionUnitChecksum(pieces[0].EvidenceUnitID, pieces[0].Order, sanitized,
			pieces[0].HeadingPath, pieces[0].Locator) != pieces[0].Checksum {
			return nil
		}
		return []UnitCut{{RuneStart: 0, RuneEnd: utf8.RuneCountInString(rawText)}}
	}
	cleanCuts, rawCuts := headingCuts(sanitized), headingCuts(rawText)
	if len(cleanCuts) != len(pieces) || len(rawCuts) != len(pieces) {
		return nil
	}
	for i, piece := range pieces {
		clean, raw := cleanCuts[i], rawCuts[i]
		if (clean.heading == nil) != (raw.heading == nil) ||
			clean.heading != nil && clean.heading.PlainTitle != raw.heading.PlainTitle {
			return nil
		}
		end := len(sanitized)
		if i+1 < len(cleanCuts) {
			end = cleanCuts[i+1].start
		}
		if renditionUnitChecksum(piece.EvidenceUnitID, piece.Order, sanitized[clean.start:end], piece.HeadingPath, piece.Locator) != piece.Checksum {
			return nil
		}
	}
	return unitCuts(rawText)
}

// PieceOfChunk picks the piece that holds more than half of the rune range
// [start, end), or -1 when no piece does: a chunk that straddles pieces evenly
// names none of them.
func PieceOfChunk(cuts []UnitCut, start, end int) int {
	best, bestOverlap := -1, 0
	for i, cut := range cuts {
		overlap := min(end, cut.RuneEnd) - max(start, cut.RuneStart)
		if overlap > bestOverlap {
			best, bestOverlap = i, overlap
		}
	}
	if best < 0 || 2*bestOverlap <= end-start {
		return -1
	}
	return best
}
