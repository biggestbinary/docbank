package daemonconn

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"unicode/utf8"

	"github.com/doordash-oss/oapi-codegen-dd/v3/pkg/runtime"
	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/internal/apiclient"
	"go.kenn.io/docbank/internal/canonical"
)

// GetTextOutline checks bounds and pagination of an exact retained-text outline.
func (c *Connection) GetTextOutline(
	ctx context.Context, request document.TextOutlineRequest,
) (document.TextOutlinePage, error) {
	if err := document.ValidateTextOutlineRequest(request); err != nil {
		return document.TextOutlinePage{}, err
	}
	var response *http.Response
	_, err := c.apiWithResponse(&response).GetTextOutline(runtime.WithStreamingResponse(ctx),
		&apiclient.GetTextOutlineRequestOptions{Body: &request})
	if err != nil {
		return document.TextOutlinePage{}, err
	}
	defer func() { _ = response.Body.Close() }()
	var transport struct {
		document.TextOutlinePage

		Schema string `json:"$schema,omitzero"`
	}
	if err := decodeCitationResponse(response, &transport, 256<<10); err != nil {
		return document.TextOutlinePage{}, err
	}
	if err := validateTextOutlinePage(request, transport.TextOutlinePage); err != nil {
		return document.TextOutlinePage{}, err
	}
	return transport.TextOutlinePage, nil
}

// ReadTextSection checks the exact page range and its independently verified quote bytes.
func (c *Connection) ReadTextSection(
	ctx context.Context, request document.TextSectionRequest,
) (document.TextSectionPage, error) {
	if err := document.ValidateTextSectionRequest(request); err != nil {
		return document.TextSectionPage{}, err
	}
	var response *http.Response
	_, err := c.apiWithResponse(&response).ReadTextSection(runtime.WithStreamingResponse(ctx),
		&apiclient.ReadTextSectionRequestOptions{Body: &request})
	if err != nil {
		return document.TextSectionPage{}, err
	}
	defer func() { _ = response.Body.Close() }()
	var transport struct {
		document.TextSectionPage

		Schema string `json:"$schema,omitzero"`
	}
	if err := decodeCitationResponse(response, &transport, 256<<10); err != nil {
		return document.TextSectionPage{}, err
	}
	if err := validateTextSectionPage(request, transport.TextSectionPage); err != nil {
		return document.TextSectionPage{}, err
	}
	return transport.TextSectionPage, nil
}

func validateTextOutlinePage(
	request document.TextOutlineRequest, page document.TextOutlinePage,
) error {
	invalid := errors.New("text outline response does not match its request or bounds")
	if page.Citation != request.Citation || page.Offset != request.Offset ||
		page.DocumentChars < request.Citation.End || page.DocumentChars > 2147483647 ||
		page.Total < 1 || page.Total > document.MaxTextNavigationHeadings+1 || page.Offset > page.Total ||
		len(page.Sections) != min(document.TextOutlinePageSize, page.Total-page.Offset) ||
		page.EnclosingSection.Start < 0 || page.EnclosingSection.Start > request.Citation.Start ||
		page.EnclosingSection.End < request.Citation.End ||
		page.EnclosingSection.End > page.DocumentChars {
		return invalid
	}
	end := page.Offset + len(page.Sections)
	if end < page.Total {
		if page.NextOffset == nil || *page.NextOffset != end {
			return invalid
		}
	} else if page.NextOffset != nil {
		return invalid
	}
	for i, section := range page.Sections {
		titleChars := utf8.RuneCountInString(section.TitleMarkdown)
		if section.Start < 0 || section.End <= section.Start || section.End > page.DocumentChars ||
			!utf8.ValidString(section.TitleMarkdown) || titleChars > document.MaxTextOutlineTitleChars ||
			(section.TitleTruncated && titleChars != document.MaxTextOutlineTitleChars) {
			return invalid
		}
		if !validSectionIdentity(section.AnchorID, section.HeadingSlug, section.HeadingPath,
			section.ContentSHA256, section.LineStart, section.LineEnd) {
			return invalid
		}
		if page.Offset+i == 0 {
			if section.Start != 0 || section.End != page.DocumentChars || section.Level != 0 ||
				section.TitleMarkdown != "" || section.TitleTruncated ||
				section.AnchorID != "" || len(section.HeadingPath) != 0 {
				return invalid
			}
			continue
		}
		if section.Level > 6 || section.AnchorID == "" ||
			section.Level < 1 && !document.IsUnheadedPartAnchor(section.AnchorID) {
			return invalid
		}
		if i > 0 && page.Offset+i > 1 && section.Start <= page.Sections[i-1].Start {
			return invalid
		}
	}
	return nil
}

func validateTextSectionPage(
	request document.TextSectionRequest, page document.TextSectionPage,
) error {
	section := request.Section
	if request.AnchorID != "" {
		section = page.Section
	}
	if request.Offset > section.End-section.Start {
		return errors.New("text section response does not match its request or quotation")
	}
	start := section.Start + request.Offset
	end := start + min(request.MaxChars, section.End-start)
	digest := sha256.Sum256([]byte(page.Text))
	if page.Citation != request.Citation || page.Offset != request.Offset ||
		(request.ExpectedContentSHA256 != "" && page.ContentSHA256 != request.ExpectedContentSHA256) ||
		!validResolvedBy(request, page) ||
		(request.AnchorID == "" && page.Section != request.Section) ||
		(request.AnchorID != "" && (page.Section.End <= page.Section.Start ||
			page.AnchorID != request.AnchorID && page.HeadingSlug != request.AnchorID)) ||
		!validSectionIdentity(page.AnchorID, page.HeadingSlug, page.HeadingPath,
			page.ContentSHA256, page.LineStart, page.LineEnd) ||
		page.ActualStart != start || page.ActualEnd != end ||
		page.NextOffset != end-section.Start ||
		page.Complete != (end == section.End) || !utf8.ValidString(page.Text) ||
		utf8.RuneCountInString(page.Text) != end-start || page.TextBytes != len(page.Text) ||
		page.TextSHA256 != hex.EncodeToString(digest[:]) {
		return errors.New("text section response does not match its request or quotation")
	}
	return nil
}

// validResolvedBy checks that the daemon says how it found the section in a
// way the request allows: a range request resolves by range, an anchor request
// by the full anchor or by the alias.
func validResolvedBy(request document.TextSectionRequest, page document.TextSectionPage) bool {
	switch {
	case request.AnchorID == "":
		return page.ResolvedBy == document.SectionResolvedByRange
	case page.ResolvedBy == document.SectionResolvedByAnchor:
		return page.AnchorID == request.AnchorID
	case page.ResolvedBy == document.SectionResolvedByAlias:
		return page.HeadingSlug == request.AnchorID
	}
	return false
}

// validSectionIdentity checks the anchor fields a section carries on the wire.
func validSectionIdentity(
	anchorID, slug string, path []string, contentSHA256 string, lineStart, lineEnd int,
) bool {
	if !utf8.ValidString(anchorID) || utf8.RuneCountInString(anchorID) > document.MaxTextAnchorChars ||
		!utf8.ValidString(slug) || utf8.RuneCountInString(slug) > document.MaxTextAnchorChars ||
		len(path) > document.MaxTextHeadingDepth || !canonical.IsSHA256Hex(contentSHA256) ||
		lineStart < 1 || lineEnd < lineStart {
		return false
	}
	for _, title := range path {
		if !utf8.ValidString(title) || utf8.RuneCountInString(title) > document.MaxTextOutlineTitleChars {
			return false
		}
	}
	return true
}
