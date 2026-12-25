package processing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"unicode/utf8"

	"github.com/yuin/goldmark/v2/parser"
	"go.kenn.io/docbank/document"
)

type textSectionIndex struct {
	sections []document.TextOutlineEntry
	chars    int
	// starts and ends are each section's byte bounds in the retained Markdown.
	starts, ends []int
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
	headings, err := document.ScanMarkdownHeadings(data[frontMatter:], markdown, document.MaxTextNavigationHeadings)
	if err != nil {
		return textSectionIndex{}, err
	}
	if err := ctx.Err(); err != nil {
		return textSectionIndex{}, err
	}
	index := textSectionIndex{sections: make([]document.TextOutlineEntry, 1, len(headings)+1),
		starts: make([]int, 1, len(headings)+1), ends: make([]int, 1, len(headings)+1),
		frontMatter: frontMatter}
	// Only advance through the source; never recount each heading's entire prefix.
	byteOffset, chars := 0, 0
	for _, heading := range headings {
		pos := frontMatter + heading.Offset
		added, err := countSectionChars(ctx, data[byteOffset:pos])
		if err != nil {
			return textSectionIndex{}, err
		}
		chars += added
		byteOffset = pos
		index.sections = append(index.sections, document.TextOutlineEntry{
			Start: chars, Level: heading.Level, TitleMarkdown: heading.TitleMarkdown,
			TitleTruncated: heading.TitleTruncated})
		index.starts = append(index.starts, pos)
		index.ends = append(index.ends, 0)
	}
	remaining, err := countSectionChars(ctx, data[byteOffset:])
	if err != nil {
		return textSectionIndex{}, err
	}
	index.chars = chars + remaining
	index.sections[0].End, index.ends[0] = index.chars, len(data)
	// The stack contains heading indexes whose next equal-or-lesser heading is unknown.
	var stack []int
	for i := 1; i < len(index.sections); i++ {
		for len(stack) > 0 && index.sections[stack[len(stack)-1]].Level >= index.sections[i].Level {
			closed := stack[len(stack)-1]
			index.sections[closed].End, index.ends[closed] = index.sections[i].Start, index.starts[i]
			stack = stack[:len(stack)-1]
		}
		stack = append(stack, i)
	}
	for _, i := range stack {
		index.sections[i].End, index.ends[i] = index.chars, len(data)
	}
	index.describe(data, headings)
	return index, nil
}

// describe fills each section's anchor, heading path, content hash and lines.
func (index textSectionIndex) describe(data []byte, headings []document.MarkdownHeading) {
	anchored := make([]document.SectionHeading, len(headings))
	for i, heading := range headings {
		anchored[i] = heading.SectionHeading()
	}
	anchors := document.AssignSectionAnchors(anchored)
	line, prev := 1, index.frontMatter
	for i := range index.sections {
		entry := &index.sections[i]
		start := max(index.starts[i], index.frontMatter)
		line += bytes.Count(data[prev:start], []byte{'\n'})
		prev = start
		text := data[start:index.ends[i]]
		entry.ContentSHA256 = document.SectionContentSHA256(text)
		entry.LineStart = line
		entry.LineEnd = line + bytes.Count(document.TrimSectionText(text), []byte{'\n'})
		entry.HeadingPath = []string{}
		if i > 0 {
			entry.AnchorID, entry.HeadingSlug = anchors[i-1].ID, anchors[i-1].Alias
			entry.HeadingPath = anchors[i-1].HeadingPath
		}
	}
}

// find returns the section a request names, by range or by anchor, and how it
// was found. An anchor that names no single section is missing, never a guess.
func (index textSectionIndex) find(
	request document.TextSectionRequest,
) (document.TextOutlineEntry, string, error) {
	for _, entry := range index.sections {
		switch {
		case request.AnchorID == "":
			if entry.Start == request.Section.Start && entry.End == request.Section.End {
				return entry, document.SectionResolvedByRange, nil
			}
		case entry.Level > 0 && entry.AnchorID == request.AnchorID:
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

func (index textSectionIndex) outline(
	request document.TextOutlineRequest,
) (document.TextOutlinePage, error) {
	if request.Citation.End > index.chars {
		return document.TextOutlinePage{}, document.ErrInvalidCitationRange
	}
	total := len(index.sections)
	if request.Offset < 0 || request.Offset > total {
		return document.TextOutlinePage{}, document.ErrInvalidTextNavigation
	}
	enclosing := document.TextSectionRange{Start: 0, End: index.chars}
	for _, section := range index.sections[1:] {
		if section.Start <= request.Citation.Start && section.End >= request.Citation.End {
			enclosing = document.TextSectionRange{Start: section.Start, End: section.End}
		}
	}
	end := min(request.Offset+document.TextOutlinePageSize, total)
	result := document.TextOutlinePage{Citation: request.Citation, DocumentChars: index.chars,
		EnclosingSection: enclosing, Offset: request.Offset, Total: total,
		Sections: append([]document.TextOutlineEntry{}, index.sections[request.Offset:end]...)}
	if end < total {
		result.NextOffset = new(end)
	}
	return result, nil
}

func (index textSectionIndex) page(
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
func (index textSectionIndex) place(data []byte, result *document.ResolvedTextCitation) {
	citation := result.Citation
	if citation.End > index.chars {
		return
	}
	envelopeChars := utf8.RuneCount(data[:index.frontMatter])
	if citation.End <= envelopeChars {
		return
	}
	start := max(citation.Start, envelopeChars)
	enclosing := 0
	for i := 1; i < len(index.sections); i++ {
		if section := index.sections[i]; section.Start <= start && section.End >= citation.End {
			enclosing = i
		}
	}
	section := index.sections[enclosing]
	result.ContentSHA256 = section.ContentSHA256
	result.AnchorID, result.HeadingSlug = section.AnchorID, section.HeadingSlug
	if len(section.HeadingPath) != 0 {
		result.HeadingPath = section.HeadingPath
	}
	first, last := runeByteOffset(data, start), runeByteOffset(data, citation.End-1)
	result.LineStart = 1 + bytes.Count(data[index.frontMatter:first], []byte{'\n'})
	result.LineEnd = result.LineStart + bytes.Count(data[first:last], []byte{'\n'})
	if enclosing == 0 && !startsInHeadingSection(index.sections[1:], start) {
		// Before the first heading the page, or else the line, is the only
		// handle the text offers. A quotation that starts under a heading but
		// spans into the next one keeps the root's empty anchor.
		result.AnchorID = document.FallbackAnchorID(index.pageAt(data, first), result.LineStart)
	}
}

func startsInHeadingSection(sections []document.TextOutlineEntry, start int) bool {
	return slices.ContainsFunc(sections, func(section document.TextOutlineEntry) bool {
		return section.Start <= start && start < section.End
	})
}

// pageAt returns the 1-based number of the page holding the byte at offset, or
// 0 when the rendition is not paged or its navigation does not name the page.
func (index textSectionIndex) pageAt(data []byte, offset int) int {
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
