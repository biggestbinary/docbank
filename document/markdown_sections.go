package document

import (
	"bytes"
	"sort"
)

// MarkdownSection is one heading section of a Markdown body, or the whole body
// for the root. Offsets are byte offsets in the body that was indexed, and line
// numbers are 1-based within it. Rune and character counts are left to callers,
// which count them for different ranges and under different cancellation rules.
type MarkdownSection struct {
	AnchorID, HeadingSlug string
	// HeadingPath is the plain titles from the top heading to this one. It is
	// never nil, and empty for the root.
	HeadingPath   []string
	ContentSHA256 string
	LineStart     int
	LineEnd       int
	ByteStart     int
	ByteEnd       int
}

// MarkdownSections lists the sections of a Markdown body: the root first, then
// one per heading in heading order.
type MarkdownSections []MarkdownSection

// IndexMarkdownSections describes the heading sections of body, which
// ScanMarkdownHeadings found the headings of. A section runs to the next
// heading of the same or a shallower level, so it holds its subsections. Its
// anchor, heading path, content hash and line span are the ones the retained
// text outline reports, so a search locator and an outline entry agree.
func IndexMarkdownSections(body []byte, headings []MarkdownHeading) MarkdownSections {
	sections := make(MarkdownSections, len(headings)+1)
	sections[0] = MarkdownSection{ByteEnd: len(body)}
	inputs := make([]SectionHeading, len(headings))
	for i, heading := range headings {
		inputs[i] = heading.SectionHeading()
	}
	anchors := AssignSectionAnchors(inputs)
	var open []int
	for i, heading := range headings {
		for len(open) > 0 && headings[open[len(open)-1]].Level >= heading.Level {
			sections[open[len(open)-1]+1].ByteEnd = heading.Offset
			open = open[:len(open)-1]
		}
		open = append(open, i)
		sections[i+1] = MarkdownSection{ByteStart: heading.Offset, AnchorID: anchors[i].ID,
			HeadingSlug: anchors[i].Alias, HeadingPath: anchors[i].HeadingPath}
	}
	for _, i := range open {
		sections[i+1].ByteEnd = len(body)
	}
	sections[0].HeadingPath = []string{}
	// Count lines by advancing through the body; headings are in order.
	line, prev := 1, 0
	for i := range sections {
		section := &sections[i]
		line += bytes.Count(body[prev:section.ByteStart], []byte{'\n'})
		prev = section.ByteStart
		text := body[section.ByteStart:section.ByteEnd]
		section.ContentSHA256 = SectionContentSHA256(text)
		section.LineStart = line
		section.LineEnd = line + bytes.Count(TrimSectionText(text), []byte{'\n'})
	}
	return sections
}

// Innermost returns the index of the deepest heading section holding the byte
// offset, or 0, the root, when the offset lies before the first heading.
func (sections MarkdownSections) Innermost(offset int) int {
	headed := sections[1:]
	last := sort.Search(len(headed), func(i int) bool { return headed[i].ByteStart > offset }) - 1
	for i := last; i >= 0; i-- {
		if offset < headed[i].ByteEnd {
			return i + 1
		}
	}
	return 0
}
