package mhtml

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"golang.org/x/net/html/charset"

	"go.kenn.io/docbank/document/internal/formatdetect"
	"go.kenn.io/docbank/document/internal/mhtmlparse"
)

// Analysis is what a bounded read of one archive found. It holds no bytes of
// the archive other than the decoded HTML text of its HTML parts.
type Analysis struct {
	// Pages holds each text/html part, converted to UTF-8, in archive order.
	Pages []Page
	// Parts counts every leaf part, including images and stylesheets.
	Parts int
	// ExpandedBytes counts the decoded bytes of every leaf part.
	ExpandedBytes int64
	// ExternalReferences reports that some page names a resource outside the
	// archive. A browser would fetch it; the extractor never does.
	ExternalReferences bool
}

// Page is one HTML part of an archive.
type Page struct {
	// PartIndex is the part's position among all leaf parts.
	PartIndex int
	HTML      []byte
}

// Errors returned by Analyze. Callers classify them with errors.Is.
var (
	// ErrMalformed marks bytes that are not a well-formed archive with HTML.
	ErrMalformed = mhtmlparse.ErrNotArchive
	// ErrLimit marks an archive that exceeds a part, depth or byte bound.
	ErrLimit = errors.New("MHTML archive exceeds a bound")
)

// Analyze reads an RFC 2557 archive entirely in memory. It decodes transfer
// encodings and character sets, keeps only the HTML parts, and checks every
// page for external resource references without resolving or fetching any of them.
func Analyze(data []byte) (Analysis, error) {
	archive, err := mhtmlparse.Parse(data, formatdetect.MHTMLLimits(), func(mediaType string) bool {
		return mediaType == "text/html" || mediaType == "application/xhtml+xml"
	})
	if err != nil {
		if errors.Is(err, mhtmlparse.ErrPartLimit) || errors.Is(err, mhtmlparse.ErrDepthLimit) ||
			errors.Is(err, mhtmlparse.ErrByteLimit) || errors.Is(err, mhtmlparse.ErrExpandedLimit) {
			return Analysis{}, fmt.Errorf("%w: %w", ErrLimit, err)
		}
		return Analysis{}, err
	}
	analysis := Analysis{Parts: len(archive.Parts), ExpandedBytes: archive.ExpandedBytes}
	// The declared root leads, so a unit order never depends on part position.
	root, _ := archive.Root()
	order := []int{root.Index}
	for index, part := range archive.Parts {
		if index != root.Index && isHTMLPart(part) {
			order = append(order, index)
		}
	}
	for _, index := range order {
		part := archive.Parts[index]
		if part.Undecodable || part.Body == nil {
			return Analysis{}, fmt.Errorf("%w: HTML part %d cannot be decoded", ErrMalformed, index)
		}
		utf8, err := toUTF8(part.Body, part.Params["charset"])
		if err != nil {
			return Analysis{}, fmt.Errorf("%w: HTML part %d has an unsupported character set", ErrMalformed, index)
		}
		analysis.ExternalReferences = analysis.ExternalReferences || archive.HasExternalReference(utf8)
		analysis.Pages = append(analysis.Pages, Page{PartIndex: index, HTML: utf8})
	}
	if len(analysis.Pages) == 0 {
		return Analysis{}, fmt.Errorf("%w: no readable HTML part", ErrMalformed)
	}
	return analysis, nil
}

// isHTMLPart includes an HTML part that failed to decode, so the archive is
// rejected rather than extracted from a subset of its pages.
func isHTMLPart(part mhtmlparse.Part) bool {
	return part.MediaType == "text/html" || part.MediaType == "application/xhtml+xml"
}

func toUTF8(body []byte, label string) ([]byte, error) {
	if label == "" {
		return body, nil
	}
	reader, err := charset.NewReaderLabel(label, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(reader)
}
