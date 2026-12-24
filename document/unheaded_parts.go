package document

import (
	"bytes"
	"strings"
	"unicode/utf8"
)

// MaxUnheadedPartBytes bounds one part of Markdown that has no headings. A
// part is a section the document gives itself so that a long file without
// headings is not one section: it is the size of the largest text a
// read_text_section page returns, so a part read back fits one page of ASCII text.
const MaxUnheadedPartBytes = MaxTextSectionChars

// unheadedPartAnchorPrefix starts the anchor of every part: "part-1", "part-2".
// Headings never produce one, because parts exist only where there are none.
const unheadedPartAnchorPrefix = "part-"

// IsUnheadedPartAnchor reports whether anchor is the anchor of a part of a
// document with no headings.
func IsUnheadedPartAnchor(anchor string) bool {
	return strings.HasPrefix(anchor, unheadedPartAnchorPrefix)
}

// unheadedPartStarts returns the byte offset where each part of text starts, or
// nil when text fits one part or is too large to navigate (see
// MaxTextNavigationBytes), as the outline reads no more than that. Trailing whitespace does not count toward the
// size, so the text of one rendition unit and the Markdown that ends it with a
// newline are cut at the same places. The last part runs to the end of text.
//
// A part ends at the last unit separator ("---" between blank lines) in its
// window, so the pages of a document are not split across parts; failing that,
// at the last blank line, then the last line break, and only then at a
// character boundary. A cut never leaves less than a quarter of a part behind.
func unheadedPartStarts(text []byte) []int {
	size := len(bytes.TrimRight(text, " \t\r\n"))
	if size <= MaxUnheadedPartBytes || len(text) > MaxTextNavigationBytes {
		return nil
	}
	starts := []int{0}
	for start := 0; size-start > MaxUnheadedPartBytes; {
		window := text[start : start+MaxUnheadedPartBytes]
		cut := lastCut(window, []byte(unitSeparator))
		if cut < 0 {
			cut = lastCut(window, []byte("\n\n"))
		}
		if cut < 0 {
			cut = lastCut(window, []byte("\n"))
		}
		if cut < 0 {
			cut = len(window)
			for cut > 0 && !utf8.RuneStart(text[start+cut]) {
				cut--
			}
			if cut == 0 { // not UTF-8 at all: cut where the window ends
				cut = len(window)
			}
		}
		start += cut
		starts = append(starts, start)
	}
	return starts
}

// lastCut returns the offset just after the last separator in window that
// leaves at least a quarter of the window behind it, or -1.
func lastCut(window, separator []byte) int {
	at := bytes.LastIndex(window, separator)
	if at < 0 || at+len(separator) <= len(window)/4 {
		return -1
	}
	return at + len(separator)
}

// cutUnheadedParts cuts rendition units where the Markdown they make up is cut
// into parts (see IndexMarkdownSections), so that each part has its own unit
// and lexical segments and a search hit in a long document without headings
// can name the part it matched. starts[i] is the byte offset of unit i in the
// Markdown, or negative when it has no text; the result is the same for the
// cut units. Nothing is cut when the Markdown has a heading, fits one part, is
// too large to navigate, or the cut units would not fit in unitCap units.
func cutUnheadedParts(rendition *RenditionV1, starts []int, unitCap, maxSegmentRunes int) []int {
	markdown := rendition.Markdown
	if len(markdown) <= MaxUnheadedPartBytes || bytes.Count(markdown, []byte{'\n'}) > MaxTextNavigationLineBreaks {
		return starts
	}
	headings, err := ScanMarkdownHeadings(markdown, NewMarkdownSectionParser(), 1)
	if err != nil || len(headings) != 0 {
		// One heading is enough to keep every unit's heading section.
		return starts
	}
	partStarts := unheadedPartStarts(markdown)
	if partStarts == nil {
		return starts
	}
	var units []NormalizedUnitV1
	var cutStarts []int
	for i, unit := range rendition.Units {
		begin, end := starts[i], starts[i]+len(unit.Text)
		if begin < 0 || unit.Text == "" {
			units, cutStarts = append(units, unit), append(cutStarts, begin)
			continue
		}
		piece := begin
		for _, at := range partStarts {
			if at <= begin || at >= end {
				continue
			}
			units, cutStarts = append(units, pieceOf(unit, markdown[piece:at])), append(cutStarts, piece)
			piece = at
		}
		units, cutStarts = append(units, pieceOf(unit, markdown[piece:end])), append(cutStarts, piece)
	}
	if len(units) > unitCap {
		return starts
	}
	var segments []LexicalSegmentV1
	for i := range units {
		units[i].Order = i
		units[i].refreshIdentity()
		if units[i].Text != "" {
			segments = append(segments, lexicalSegments(units[i], len(segments), maxSegmentRunes)...)
		}
	}
	rendition.Units, rendition.LexicalSegments = units, segments
	return cutStarts
}

// pieceOf is unit with only the given part of its text.
func pieceOf(unit NormalizedUnitV1, text []byte) NormalizedUnitV1 {
	unit.Text = string(text)
	return unit
}
