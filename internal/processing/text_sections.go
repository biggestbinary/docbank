package processing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"unicode/utf8"

	"github.com/yuin/goldmark/v2/parser"
	"go.kenn.io/docbank/document"
)

type textSectionIndex struct {
	sections []document.TextOutlineEntry
	chars    int
	// frontMatter is the byte length of the Docbank envelope before the body.
	frontMatter int
}

func newTextSectionParser() parser.Parser { return document.NewMarkdownSectionParser() }

func buildTextSectionIndex(
	ctx context.Context, data []byte, markdown parser.Parser,
) (textSectionIndex, error) {
	if err := ctx.Err(); err != nil {
		return textSectionIndex{}, err
	}
	if bytes.Count(data, []byte{'\n'}) > document.MaxTextNavigationLineBreaks {
		return textSectionIndex{}, document.ErrTextNavigationLimit
	}
	// The envelope is metadata, not text: parsing it would read its closing
	// delimiter as a heading underline. Rune offsets still count it.
	frontMatter := document.RenditionFrontMatterLength(data)
	body := data[frontMatter:]
	headings, err := document.ScanMarkdownHeadings(body, markdown, document.MaxTextNavigationHeadings)
	if err != nil {
		return textSectionIndex{}, err
	}
	if err := ctx.Err(); err != nil {
		return textSectionIndex{}, err
	}
	described := document.IndexMarkdownSections(body, headings)
	// Only advance through the source; never recount each heading's entire
	// prefix. A section's character range ends where its byte range does, at
	// the start of a later heading or the end of the document.
	charsAt := make(map[int]int, len(described))
	index := textSectionIndex{sections: make([]document.TextOutlineEntry, len(described)), frontMatter: frontMatter}
	byteOffset, chars := 0, 0
	for i, section := range described {
		// The root starts the document, envelope included; a heading starts
		// in the body.
		pos := 0
		if i > 0 {
			pos = frontMatter + section.ByteStart
		}
		added, err := countSectionChars(ctx, data[byteOffset:pos])
		if err != nil {
			return textSectionIndex{}, err
		}
		chars += added
		byteOffset = pos
		if i > 0 {
			charsAt[section.ByteStart] = chars
		}
		index.sections[i] = document.TextOutlineEntry{Start: chars,
			AnchorID: section.AnchorID, HeadingSlug: section.HeadingSlug, HeadingPath: section.HeadingPath,
			ContentSHA256: section.ContentSHA256, LineStart: section.LineStart, LineEnd: section.LineEnd}
		if i > 0 && !section.Part {
			heading := headings[i-1]
			index.sections[i].Level, index.sections[i].TitleMarkdown = heading.Level, heading.TitleMarkdown
			index.sections[i].TitleTruncated = heading.TitleTruncated
		}
	}
	remaining, err := countSectionChars(ctx, data[byteOffset:])
	if err != nil {
		return textSectionIndex{}, err
	}
	index.chars = chars + remaining
	charsAt[len(body)] = index.chars
	for i, section := range described {
		index.sections[i].End = charsAt[section.ByteEnd]
	}
	return index, nil
}

// find returns the section a request names, by range or by anchor, and how it
// was found. An anchor that names no single section is missing, never a guess.
func (index *textSectionIndex) find(
	request document.TextSectionRequest,
) (document.TextOutlineEntry, string, error) {
	for _, entry := range index.sections {
		switch {
		case request.AnchorID == "":
			if entry.Start == request.Section.Start && entry.End == request.Section.End {
				return entry, document.SectionResolvedByRange, nil
			}
		case (entry.Level > 0 || document.IsUnheadedPartAnchor(entry.AnchorID)) && entry.AnchorID == request.AnchorID:
			return entry, document.SectionResolvedByAnchor, nil
		case entry.HeadingSlug == request.AnchorID:
			return entry, document.SectionResolvedByAlias, nil
		}
	}
	if request.AnchorID != "" {
		return document.TextOutlineEntry{}, "", document.ErrTextSectionMissing
	}
	return document.TextOutlineEntry{}, "", document.ErrInvalidTextNavigation
}

func countSectionChars(ctx context.Context, data []byte) (int, error) {
	chars, checked := 0, 0
	for offset := range string(data) {
		if offset >= checked {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			checked = offset + 4096
		}
		chars++
	}
	return chars, ctx.Err()
}

func (index *textSectionIndex) enclosingSectionIndex(start, end int) int {
	enclosing := 0
	for i := 1; i < len(index.sections); i++ {
		if section := index.sections[i]; section.Start <= start && section.End >= end {
			enclosing = i
		}
	}
	return enclosing
}

func (index *textSectionIndex) outline(
	request document.TextOutlineRequest,
) (document.TextOutlinePage, error) {
	if request.Citation.End > index.chars {
		return document.TextOutlinePage{}, document.ErrInvalidCitationRange
	}
	total := len(index.sections)
	if request.Offset < 0 || request.Offset > total {
		return document.TextOutlinePage{}, document.ErrInvalidTextNavigation
	}
	chosen := index.sections[index.enclosingSectionIndex(request.Citation.Start, request.Citation.End)]
	enclosing := document.TextSectionRange{Start: chosen.Start, End: chosen.End}
	end := min(request.Offset+document.TextOutlinePageSize, total)
	result := document.TextOutlinePage{Citation: request.Citation, DocumentChars: index.chars,
		EnclosingSection: enclosing, Offset: request.Offset, Total: total,
		Sections: append([]document.TextOutlineEntry{}, index.sections[request.Offset:end]...)}
	if end < total {
		result.NextOffset = new(end)
	}
	return result, nil
}

func (index *textSectionIndex) page(
	ctx context.Context, data []byte, request document.TextSectionRequest,
) (document.TextSectionPage, error) {
	if request.Citation.End > index.chars {
		return document.TextSectionPage{}, document.ErrInvalidCitationRange
	}
	entry, resolvedBy, err := index.find(request)
	if err != nil {
		return document.TextSectionPage{}, err
	}
	if request.ExpectedContentSHA256 != "" && entry.ContentSHA256 != request.ExpectedContentSHA256 {
		return document.TextSectionPage{}, document.ErrTextSectionStale
	}
	section := document.TextSectionRange{Start: entry.Start, End: entry.End}
	if request.Offset < 0 || request.Offset > section.End-section.Start ||
		request.MaxChars < 1 || request.MaxChars > document.MaxTextSectionChars {
		return document.TextSectionPage{}, document.ErrInvalidTextNavigation
	}
	start := section.Start + request.Offset
	end := start + min(request.MaxChars, section.End-start)
	quote, err := sectionText(ctx, data, start, end)
	if err != nil {
		return document.TextSectionPage{}, err
	}
	digest := sha256.Sum256([]byte(quote))
	return document.TextSectionPage{Citation: request.Citation,
		Section: section, Offset: request.Offset,
		ActualStart: start, ActualEnd: end, NextOffset: end - section.Start, Complete: end == section.End,
		AnchorID: entry.AnchorID, HeadingSlug: entry.HeadingSlug, HeadingPath: entry.HeadingPath,
		ContentSHA256: entry.ContentSHA256, LineStart: entry.LineStart, LineEnd: entry.LineEnd,
		ResolvedBy: resolvedBy, Text: quote, TextBytes: len(quote), TextSHA256: hex.EncodeToString(digest[:])}, nil
}

func sectionText(ctx context.Context, data []byte, start, end int) (string, error) {
	chars, offset, begin := 0, 0, 0
	for chars < end {
		if chars%4096 == 0 {
			if err := ctx.Err(); err != nil {
				return "", err
			}
		}
		if chars == start {
			begin = offset
		}
		_, width := utf8.DecodeRune(data[offset:])
		offset += width
		chars++
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if start == end {
		return "", nil
	}
	return string(data[begin:offset]), nil
}

// place records where a quotation sits: the innermost section holding it, and
// the lines it spans in the Markdown after the Docbank envelope. A quotation
// wholly inside the envelope is metadata and is left unplaced; one that starts
// in the envelope is placed from the first character of the body.
func (index *textSectionIndex) place(data []byte, result *document.ResolvedTextCitation) {
	citation := result.Citation
	if citation.End > index.chars {
		return
	}
	envelopeChars := utf8.RuneCount(data[:index.frontMatter])
	if citation.End <= envelopeChars {
		return
	}
	start := max(citation.Start, envelopeChars)
	enclosing := index.enclosingSectionIndex(start, citation.End)
	first, last := runeByteOffset(data, start), runeByteOffset(data, citation.End-1)
	if enclosing > 0 && index.sections[enclosing].Level == 0 && index.pageAt(data, first) > 0 {
		// A part (level 0) of a paged rendition with no headings keeps citing
		// its pages; a real heading, even one titled "Part 1", keeps its anchor.
		enclosing = 0
	}
	section := index.sections[enclosing]
	result.ContentSHA256 = section.ContentSHA256
	result.AnchorID, result.HeadingSlug = section.AnchorID, section.HeadingSlug
	if len(section.HeadingPath) != 0 {
		result.HeadingPath = section.HeadingPath
	}
	result.LineStart = 1 + bytes.Count(data[index.frontMatter:first], []byte{'\n'})
	result.LineEnd = result.LineStart + bytes.Count(data[first:last], []byte{'\n'})
	if enclosing == 0 {
		// Before the first heading the page, or else the line, is the only
		// handle the text offers.
		result.AnchorID = document.FallbackAnchorID(index.pageAt(data, first), result.LineStart)
	}
}

// pageAt returns the 1-based number of the page holding the byte at offset, or
// 0 when the rendition is not paged or its navigation does not name the page.
func (index *textSectionIndex) pageAt(data []byte, offset int) int {
	if index.frontMatter == 0 {
		return 0
	}
	frontmatter, _, err := document.ParseRenditionFrontMatterV1(data)
	if err != nil {
		return 0
	}
	return frontmatter.PageAt(offset - index.frontMatter)
}

func runeByteOffset(data []byte, n int) int {
	offset := 0
	for ; n > 0 && offset < len(data); n-- {
		_, width := utf8.DecodeRune(data[offset:])
		offset += width
	}
	return offset
}
