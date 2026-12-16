package document

import (
	"bytes"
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
}

// UnitCuts lists the pieces BuildRenditionV1 cuts a unit's text into at its
// top-level headings, or one piece for text without headings. It reads the
// text a provider reported, in the coordinates of the evidence unit, so a
// chunk span of that unit can be placed in a piece. The rendition cuts the
// sanitized text, which can lose a heading to truncation, so a caller checks
// that the piece count equals the number of rendition units cut from the
// evidence unit before trusting the order.
func UnitCuts(text string) []UnitCut {
	cuts := headingCuts(text)
	if len(cuts) == 0 {
		return []UnitCut{{RuneStart: 0, RuneEnd: utf8.RuneCountInString(text)}}
	}
	result := make([]UnitCut, len(cuts))
	for i, cut := range cuts {
		end := len(text)
		if i+1 < len(cuts) {
			end = cuts[i+1].start
		}
		result[i] = UnitCut{RuneStart: utf8.RuneCountInString(text[:cut.start]),
			RuneEnd: utf8.RuneCountInString(text[:end])}
	}
	return result
}

// PieceOfChunk picks the piece that holds most of the rune range [start, end).
// Ties go to the earlier piece. It returns -1 for an empty range.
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
