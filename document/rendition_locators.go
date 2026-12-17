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
// BuildRenditionV1 sanitizes the raw text and then cuts the result at its
// headings, so the stored pieces are not substrings of the raw text: the
// sanitizer can drop a heading or an HTML block, strip a comment, promote a
// blockquoted or HTML heading, and a limit can truncate the unit or keep only
// the start of it. Titles and counts that happen to agree prove nothing, so this
// proves where the headings came from. The raw text is sanitized once, by the
// same parse that built the rendition, and that parse reports the source line
// and level of every top-level Markdown heading and of every heading block it
// rendered. The cut is accepted only when
//
//  1. the rendered headings are exactly the source headings, one each, in order,
//     at the same level: none was dropped, and none was made out of other text;
//  2. the sanitized text, cut at its headings, has the same headings and the
//     same text before the first one as the raw text does, and
//  3. the stored pieces are those cuts, one each, or the whole unit as one piece
//     (a unit without headings, or one a split limit kept whole), and each
//     reproduces the checksum of the sanitized text it stands for.
//
// Titles are not compared: a rendered title is the sanitizer's own rendering of
// the source one (emphasis, entities, links), and the stored anchors derive from
// it. The raw text between two headings is the text rendered between them
// because rendering keeps source order. Anything else, including a unit longer
// than the sanitizer's byte bound or one with too many headings to navigate,
// returns nil, and a chunk of that unit names no section. The work is one parse
// of the raw text and one heading scan of the result, once per unit per search.
func VerifiedUnitCuts(rawText string, pieces []RenditionPiece) []UnitCut {
	if len(pieces) == 0 || rawText == "" {
		return nil
	}
	sanitized, sourceTruncated, _, proof, err := sanitizeRenditionMarkdownProved(rawText, renditionMaxLinkChars, renditionMaxSourceUnitBytes, math.MaxInt32)
	if err != nil || sourceTruncated || !proof.aligned() {
		// A truncated unit stores only the bytes that fit, but its embeddings
		// cover all of it.
		return nil
	}
	cleanCuts, err := headingCuts(sanitized)
	if err != nil {
		return nil
	}
	rawPreamble := len(proof.source) > 0 && proof.source[0].offset > 0 && strings.TrimSpace(rawText[:proof.source[0].offset]) != ""
	cleanPreamble := len(cleanCuts) > 0 && cleanCuts[0].heading == nil
	if rawPreamble != cleanPreamble || len(cleanCuts) != len(proof.source)+boolToInt(cleanPreamble) {
		return nil
	}
	for i, cut := range cleanCuts {
		if cut.heading != nil && cut.heading.Level != proof.rendered[i-boolToInt(cleanPreamble)].level {
			return nil
		}
	}
	checksum := func(piece RenditionPiece, text string) bool {
		return renditionUnitChecksum(piece.EvidenceUnitID, piece.Order, text, piece.HeadingPath, piece.Locator) == piece.Checksum
	}
	if len(pieces) == 1 {
		if !checksum(pieces[0], sanitized) {
			return nil
		}
		return []UnitCut{{RuneStart: 0, RuneEnd: utf8.RuneCountInString(rawText)}}
	}
	if len(pieces) != len(cleanCuts) {
		return nil
	}
	starts := make([]int, len(cleanCuts))
	for i, cut := range cleanCuts {
		end := len(sanitized)
		if i+1 < len(cleanCuts) {
			end = cleanCuts[i+1].start
		}
		if !checksum(pieces[i], sanitized[cut.start:end]) {
			return nil
		}
		// Source heading k opens piece k, or k+1 after a preamble; the first
		// piece starts at the top of the text.
		if k := i - boolToInt(cleanPreamble); k >= 0 && i > 0 {
			starts[i] = proof.source[k].offset
		}
	}
	return runeCuts(rawText, starts)
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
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
