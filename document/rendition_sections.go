package document

import "strings"

// renditionSection is one heading-scoped piece of a sanitized unit.
type renditionSection struct {
	text        string
	headingPath []string
}

// headingContext follows the headings open across a document's units, in the
// order the units are assembled into Markdown.
type headingContext struct {
	trail headingTrail
}

// split cuts sanitized unit Markdown at its top-level headings so each piece
// carries the heading path of its own text. The pieces concatenate to text, and
// a heading's ancestors may come from an earlier unit: a child heading in a
// later page keeps its parent, and text before the unit's first heading stays
// under the heading still open. It returns nil, leaving the unit whole and the
// open headings unchanged, when the unit has no headings or has more than the
// navigation limit of them. When its pieces would not fit in room units it
// returns the unit whole under the heading open before it and advances the open
// headings through it, so the next unit continues the heading its text follows.
func (c *headingContext) split(text string, room int) []renditionSection {
	scanned, err := ScanMarkdownHeadings([]byte(text), NewMarkdownSectionParser(), MaxTextNavigationHeadings)
	if err != nil || len(scanned) == 0 {
		return nil
	}
	count := len(scanned)
	if first := scanned[0].Offset; first > 0 && strings.TrimSpace(text[:first]) != "" {
		count++
	}
	if count > room {
		before := c.trail.path()
		for _, heading := range scanned {
			c.trail.enter(heading.Level, heading.PlainTitle)
		}
		return []renditionSection{{text: text, headingPath: before}}
	}
	var sections []renditionSection
	// Text before the first heading belongs to the heading already open, or to
	// no heading when none is.
	if first := scanned[0].Offset; first > 0 && strings.TrimSpace(text[:first]) != "" {
		sections = append(sections, renditionSection{text: text[:first], headingPath: c.trail.path()})
	}
	for i, heading := range scanned {
		start, end := heading.Offset, len(text)
		if i == 0 && len(sections) == 0 {
			start = 0
		}
		if i+1 < len(scanned) {
			end = scanned[i+1].Offset
		}
		anchor, _ := c.trail.enter(heading.Level, heading.PlainTitle)
		sections = append(sections, renditionSection{text: text[start:end], headingPath: anchor.HeadingPath})
	}
	return sections
}

// continues returns the open heading path for a unit that has no headings.
func (c *headingContext) continues() []string { return c.trail.path() }
