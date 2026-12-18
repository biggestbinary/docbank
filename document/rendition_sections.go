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

// headingCut is where one heading-scoped piece of a unit's text starts. The
// heading is nil for text before the unit's first heading.
type headingCut struct {
	start   int
	heading *MarkdownHeading
}

// headingCuts lists the pieces a unit's Markdown is cut into at its top-level
// headings: leading text that is not blank, then one piece per heading. It
// returns no cuts for text without headings, and the scan's error for text with
// too many, which a caller must not take for text without headings.
func headingCuts(text string) ([]headingCut, error) {
	scanned, err := ScanMarkdownHeadings([]byte(text), NewMarkdownSectionParser(), MaxTextNavigationHeadings)
	if err != nil || len(scanned) == 0 {
		return nil, err
	}
	var cuts []headingCut
	// Text before the first heading belongs to the heading already open, or to
	// no heading when none is.
	if first := scanned[0].Offset; first > 0 && strings.TrimSpace(text[:first]) != "" {
		cuts = append(cuts, headingCut{start: 0})
	}
	for i := range scanned {
		start := scanned[i].Offset
		if i == 0 && len(cuts) == 0 {
			start = 0
		}
		cuts = append(cuts, headingCut{start: start, heading: &scanned[i]})
	}
	return cuts, nil
}

// split cuts sanitized unit Markdown at its top-level headings so each piece
// carries the heading path of its own text. The pieces concatenate to text, and
// a heading's ancestors may come from an earlier unit: a child heading in a
// later page keeps its parent, and text before the unit's first heading stays
// under the heading still open. It returns nil, leaving the unit whole and the
// open headings unchanged, when the unit has no headings or when its pieces
// would not fit in room units; nothing is entered until the pieces fit.
func (c *headingContext) split(text string, room int) []renditionSection {
	cuts, err := headingCuts(text)
	if err != nil || len(cuts) == 0 || len(cuts) > room {
		return nil
	}
	sections := make([]renditionSection, len(cuts))
	for i, cut := range cuts {
		end := len(text)
		if i+1 < len(cuts) {
			end = cuts[i+1].start
		}
		path := c.trail.path()
		if cut.heading != nil {
			anchor, _ := c.trail.enter(cut.heading.Level, cut.heading.PlainTitle)
			path = anchor.HeadingPath
		}
		sections[i] = renditionSection{text: text[cut.start:end], headingPath: path}
	}
	return sections
}

// continues returns the open heading path for a unit that has no headings.
func (c *headingContext) continues() []string { return c.trail.path() }
