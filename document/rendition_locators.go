package document

import (
	"bytes"
	"slices"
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
// Text outside every heading takes the fallback anchor of FallbackAnchorID and
// the span of the unit's own text, since no heading section holds it. A
// rendition too large to navigate keeps plain locators. The rune spans do not
// count the Docbank frontmatter envelope yet; EnvelopeRenditionV1 adds it.
func annotateSectionLocators(units []NormalizedUnitV1, starts []int, markdown []byte, pagedEvidence bool) {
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
		if section := spans.innermost(offset); section != nil {
			units[i].Locator.setSection(*section)
			continue
		}
		page := 0
		if pagedEvidence && units[i].Locator.Kind == EvidenceLocatorPage {
			switch units[i].Locator.IndexOrigin {
			case EvidenceIndexOriginOne:
				page = int(units[i].Locator.Start)
			case EvidenceIndexOriginZero:
				page = int(units[i].Locator.Start) + 1
			}
		}
		text := []byte(units[i].Text)
		line := 1 + bytes.Count(markdown[:starts[i]], []byte{'\n'})
		first := 1 + bytes.Count(markdown[:offset], []byte{'\n'})
		runeStart := utf8.RuneCount(markdown[:starts[i]])
		units[i].Locator.setSection(sectionSpan{
			anchorID: FallbackAnchorID(page, first), contentSHA256: SectionContentSHA256(text),
			lineStart: line, lineEnd: line + bytes.Count(TrimSectionText(text), []byte{'\n'}),
			runeStart: runeStart, runeEnd: runeStart + utf8.RuneCount(text),
		})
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
	// Title is the plain title of the piece's heading; the text before a
	// unit's first heading has none.
	Title string
}

// UnitCuts lists the pieces BuildRenditionV1 cuts a unit's text into at its
// top-level headings, or one piece for text without headings. It reads the
// text a provider reported, so it is exact for text the rendition keeps as
// written and approximate for text the sanitizer rewrote; a caller that maps a
// chunk to a rendition unit should check the piece count and titles.
func UnitCuts(text string) []UnitCut {
	whole := []UnitCut{{RuneStart: 0, RuneEnd: utf8.RuneCountInString(text)}}
	scanned, err := ScanMarkdownHeadings([]byte(text), NewMarkdownSectionParser(), MaxTextNavigationHeadings)
	if err != nil || len(scanned) == 0 {
		return whole
	}
	var byteCuts []int
	var titles []string
	if first := scanned[0].Offset; first > 0 && strings.TrimSpace(text[:first]) != "" {
		byteCuts, titles = append(byteCuts, 0), append(titles, "")
	}
	for i, heading := range scanned {
		start := heading.Offset
		if i == 0 && len(byteCuts) == 0 {
			start = 0
		}
		byteCuts, titles = append(byteCuts, start), append(titles, heading.PlainTitle)
	}
	cuts := make([]UnitCut, len(byteCuts))
	for i, start := range byteCuts {
		end := len(text)
		if i+1 < len(byteCuts) {
			end = byteCuts[i+1]
		}
		cuts[i] = UnitCut{RuneStart: utf8.RuneCountInString(text[:start]),
			RuneEnd: utf8.RuneCountInString(text[:end]), Title: titles[i]}
	}
	return cuts
}

// PieceOfChunk picks the piece of a cut unit that holds most of the rune range
// [start, end). Ties go to the earlier piece. It returns -1 for an empty range.
func PieceOfChunk(cuts []UnitCut, start, end int) int {
	best, bestOverlap := -1, 0
	for i, cut := range cuts {
		overlap := min(end, cut.RuneEnd) - max(start, cut.RuneStart)
		if overlap > bestOverlap {
			best, bestOverlap = i, overlap
		}
	}
	return best
}

// SectionOfChunk resolves the rendition unit that holds a chunk of an evidence
// unit. pieces are the locators and heading paths of the rendition units cut
// from that evidence unit, in order. It reports false when the unit's cuts do
// not line up with its rendition units, so the chunk has no certain section.
func SectionOfChunk(cuts []UnitCut, headingPaths [][]string, start, end int) (int, bool) {
	if len(headingPaths) == 1 {
		return 0, true
	}
	if len(cuts) != len(headingPaths) {
		return 0, false
	}
	for i, cut := range cuts {
		if cut.Title == "" || len(headingPaths[i]) == 0 {
			continue
		}
		if !slices.Equal([]string{cut.Title}, headingPaths[i][len(headingPaths[i])-1:]) {
			return 0, false
		}
	}
	piece := PieceOfChunk(cuts, start, end)
	return piece, piece >= 0
}
