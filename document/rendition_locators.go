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

// runeCuts turns ascending byte offsets, each the start of a piece that runs to
// the next offset or to the end of text, into rune ranges. Each boundary is
// counted from the previous one instead of from the start of the text.
func runeCuts(text string, starts []int) []UnitCut {
	result := make([]UnitCut, len(starts))
	offset, runes := 0, 0
	advance := func(to int) int {
		runes += utf8.RuneCountInString(text[offset:to])
		offset = to
		return runes
	}
	for i, start := range starts {
		end := len(text)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		result[i].RuneStart = advance(start)
		result[i].RuneEnd = advance(end)
	}
	return result
}

// VerifiedUnitCuts returns the rune range in an evidence unit's raw text of each
// stored piece, or nil when the correspondence cannot be proven.
//
// BuildRenditionV1 sanitizes the raw text and cuts the result at its headings,
// so a stored piece is rendered text, not a substring of the raw text. The raw
// text is cut at its own top-level headings and each raw piece is sanitized by
// itself; the cut is accepted only when there are as many raw pieces as stored
// ones and every sanitized raw piece reproduces the checksum of the stored piece
// at its position. A single stored piece is the whole unit, however many
// headings it has, and is proved by sanitizing the whole raw text. The checksum covers the piece's exact text, so a chunk in
// raw piece i lies in stored piece i, and nothing is inferred from titles or
// counts alone.
//
// Whatever cannot be proven this way places no chunk: a heading the sanitizer
// dropped, promoted or made out of HTML changes the piece count or a piece's
// text, and so does text that renders differently alone than in context, such as
// a reference-style link defined in another section. A unit longer than the
// sanitizer's byte bound, or with more headings than can be navigated, is never
// placed. A missing locator is the cost; a wrong one is not accepted. The work is
// one heading scan of the raw text and one sanitizing pass over its pieces.
func VerifiedUnitCuts(rawText string, pieces []RenditionPiece) []UnitCut {
	if len(pieces) == 0 || rawText == "" || len(rawText) > renditionMaxSourceUnitBytes {
		// The rendition keeps only the bytes within the bound, but its
		// embeddings cover all of the unit.
		return nil
	}
	// One stored piece is the whole unit; several are cut at its headings.
	starts := []int{0}
	if len(pieces) > 1 {
		cuts, err := headingCuts(rawText)
		if err != nil || len(cuts) != len(pieces) {
			return nil
		}
		starts = make([]int, len(cuts))
		for i, cut := range cuts {
			starts[i] = cut.start
		}
	}
	for i, piece := range pieces {
		end := len(rawText)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		text, _, _, err := sanitizeRenditionMarkdown(rawText[starts[i]:end], renditionMaxLinkChars, renditionMaxSourceUnitBytes, math.MaxInt32)
		if err != nil {
			return nil
		}
		if i+1 < len(starts) {
			// Cut out of the whole unit, a piece keeps the newline that separates
			// it from the heading after it; sanitized alone it has none.
			text += "\n"
		}
		if renditionUnitChecksum(piece.EvidenceUnitID, piece.Order, text, piece.HeadingPath, piece.Locator) != piece.Checksum {
			return nil
		}
	}
	return runeCuts(rawText, starts)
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
