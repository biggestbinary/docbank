package mhtml

import (
	"fmt"

	"go.kenn.io/docbank/document/internal/formatdetect"
	"go.kenn.io/docbank/document/internal/mhtmlparse"
)

// htmlPage is one HTML part of an archive, already converted to UTF-8 by the
// archive reader, the same bytes that preflight inspection counts.
type htmlPage struct {
	// partIndex is the part's position among all leaf parts.
	partIndex int
	html      []byte
}

// analyze reads an RFC 2557 archive entirely in memory and returns its HTML
// pages, the declared root first. It reports whether any page names a resource
// outside the archive, without resolving or fetching any of them. Errors wrap
// mhtmlparse.ErrLimit for a bound and mhtmlparse.ErrNotArchive otherwise.
func analyze(data []byte) (pages []htmlPage, externalReferences bool, err error) {
	archive, err := mhtmlparse.Parse(data, formatdetect.MHTMLLimits(), mhtmlparse.IsHTML)
	if err != nil {
		return nil, false, err
	}
	// The declared root leads, so a unit order never depends on part position.
	root, _ := archive.Root()
	order := []int{root.Index}
	for index, part := range archive.Parts {
		if index != root.Index && mhtmlparse.IsHTML(part.MediaType) {
			order = append(order, index)
		}
	}
	for _, index := range order {
		part := archive.Parts[index]
		// An HTML part that failed to decode rejects the archive rather than
		// extracting from a subset of its pages.
		if part.Undecodable || part.Body == nil {
			return nil, false, fmt.Errorf("%w: HTML part %d cannot be decoded", mhtmlparse.ErrNotArchive, index)
		}
		externalReferences = externalReferences || archive.HasExternalReference(part.Body)
		pages = append(pages, htmlPage{partIndex: index, html: part.Body})
	}
	return pages, externalReferences, nil
}
