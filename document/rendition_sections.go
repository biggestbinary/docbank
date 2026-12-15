package document

import "strings"

// renditionSection is one heading-scoped piece of a sanitized unit.
type renditionSection struct {
	text        string
	headingPath []string
}

// splitRenditionSections cuts sanitized unit Markdown at its top-level
// headings so each piece can carry the exact heading path of its text. The
// pieces concatenate to text. It returns nil when the unit should stay whole:
// it has no headings, or too many to navigate.
func splitRenditionSections(text string) []renditionSection {
	scanned, err := ScanMarkdownHeadings([]byte(text), NewMarkdownSectionParser(), MaxTextNavigationHeadings)
	if err != nil || len(scanned) == 0 {
		return nil
	}
	headings := make([]SectionHeading, len(scanned))
	for i, heading := range scanned {
		headings[i] = SectionHeading{Level: heading.Level, TitleMarkdown: heading.TitleMarkdown}
	}
	anchors := AssignSectionAnchors(headings)
	var sections []renditionSection
	// Blank text before the first heading belongs to that heading's section.
	if first := scanned[0].Offset; first > 0 && strings.TrimSpace(text[:first]) != "" {
		sections = append(sections, renditionSection{text: text[:first], headingPath: []string{}})
	}
	for i, heading := range scanned {
		start, end := heading.Offset, len(text)
		if i == 0 && len(sections) == 0 {
			start = 0
		}
		if i+1 < len(scanned) {
			end = scanned[i+1].Offset
		}
		sections = append(sections, renditionSection{text: text[start:end], headingPath: anchors[i].HeadingPath})
	}
	return sections
}
