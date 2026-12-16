package document

import (
	"errors"
	"unicode/utf8"

	"go.kenn.io/docbank/internal/canonical"
)

var (
	ErrInvalidTextNavigation = errors.New("text navigation is invalid")
	ErrTextNavigationLimit   = errors.New("retained text exceeds the navigation limit")
	// ErrTextSectionMissing means no single section has the requested anchor.
	ErrTextSectionMissing = errors.New("no section has the requested anchor")
	// ErrTextSectionStale means the section exists but its text no longer
	// matches the expected content hash.
	ErrTextSectionStale = errors.New("section text differs from the expected content hash")
)

const (
	MaxTextNavigationBytes      = 4 << 20
	MaxTextNavigationLineBreaks = 65_536
	MaxTextNavigationHeadings   = 4096
	TextOutlinePageSize         = 50
	MaxTextOutlineTitleChars    = 160
	MaxTextSectionChars         = 16_000
)

// TextSectionRange identifies a whole section in retained Markdown code points.
type TextSectionRange struct {
	Start int `json:"start" minimum:"0" maximum:"2147483647"`
	End   int `json:"end" minimum:"1" maximum:"2147483647"`
}

// TextOutlineRequest uses a saved citation to locate an exact rendition's outline.
type TextOutlineRequest struct {
	Citation TextCitation `json:"citation"`
	Offset   int          `json:"offset" minimum:"0" maximum:"4097"`
}

// TextOutlineEntry includes all subsections up to the next equal or lesser level.
//
// AnchorID, HeadingSlug and HeadingPath follow SectionAnchorGrammarV1 and
// depend only on the headings, so they survive edits to other sections and a
// different rendition engine. ContentSHA256 hashes the section's Markdown
// (see SectionContentSHA256) and says whether its text changed. LineStart and
// LineEnd are 1-based inclusive lines of that Markdown, counted after the
// Docbank frontmatter envelope. The document entry (level 0) has an empty
// AnchorID and heading path.
type TextOutlineEntry struct {
	Start          int      `json:"start" minimum:"0" maximum:"2147483647"`
	End            int      `json:"end" minimum:"1" maximum:"2147483647"`
	Level          int      `json:"level" minimum:"0" maximum:"6"`
	TitleMarkdown  string   `json:"title_markdown" maxLength:"160"`
	TitleTruncated bool     `json:"title_truncated"`
	AnchorID       string   `json:"anchor_id" maxLength:"1100"`
	HeadingSlug    string   `json:"heading_slug,omitempty" maxLength:"1100"`
	HeadingPath    []string `json:"heading_path" maxItems:"6"`
	ContentSHA256  string   `json:"content_sha256" pattern:"^[0-9a-f]{64}$"`
	LineStart      int      `json:"line_start" minimum:"1" maximum:"2147483647"`
	LineEnd        int      `json:"line_end" minimum:"1" maximum:"2147483647"`
}

// TextOutlinePage reports complete-document bounds even for a partial outline.
type TextOutlinePage struct {
	Citation         TextCitation       `json:"citation"`
	DocumentChars    int                `json:"document_chars" minimum:"1" maximum:"2147483647"`
	EnclosingSection TextSectionRange   `json:"enclosing_section"`
	Offset           int                `json:"offset" minimum:"0" maximum:"4097"`
	Total            int                `json:"total" minimum:"1" maximum:"4097"`
	Sections         []TextOutlineEntry `json:"sections" maxItems:"50"`
	NextOffset       *int               `json:"next_offset,omitempty" minimum:"1" maximum:"4096"`
}

// TextSectionRequest reads a relative offset within one exact whole section,
// chosen by its code-point range or by its anchor. AnchorID takes an anchor_id
// or an unambiguous heading_slug from the outline and replaces Section.
//
// ExpectedContentSHA256 is the content_sha256 saved when the section was cited.
// When present, the read fails with ErrTextSectionStale instead of returning
// text that hashes differently, so a citation that outlives a re-render never
// reads the wrong words. An anchor that names no single section fails with
// ErrTextSectionMissing; neither failure falls back to another section.
type TextSectionRequest struct {
	Citation              TextCitation     `json:"citation"`
	Section               TextSectionRange `json:"section,omitzero"`
	AnchorID              string           `json:"anchor_id,omitempty" maxLength:"1100"`
	ExpectedContentSHA256 string           `json:"expected_content_sha256,omitempty" pattern:"^[0-9a-f]{64}$"`
	Offset                int              `json:"offset" minimum:"0" maximum:"2147483647"`
	MaxChars              int              `json:"max_chars" minimum:"1" maximum:"16000"`
}

// How a section request found its section, reported as TextSectionPage.ResolvedBy.
const (
	SectionResolvedByRange  = "range"
	SectionResolvedByAnchor = "anchor"
	SectionResolvedByAlias  = "alias"
)

// TextSectionPage preserves exact bytes and distinguishes a page from a whole section.
type TextSectionPage struct {
	Citation    TextCitation     `json:"citation"`
	Section     TextSectionRange `json:"section"`
	Offset      int              `json:"offset" minimum:"0" maximum:"2147483647"`
	ActualStart int              `json:"actual_start" minimum:"0" maximum:"2147483647"`
	ActualEnd   int              `json:"actual_end" minimum:"0" maximum:"2147483647"`
	NextOffset  int              `json:"next_offset" minimum:"0" maximum:"2147483647"`
	Complete    bool             `json:"complete"`
	// The section's identity and verification metadata, as in TextOutlineEntry.
	AnchorID      string   `json:"anchor_id" maxLength:"1100"`
	HeadingSlug   string   `json:"heading_slug,omitempty" maxLength:"1100"`
	HeadingPath   []string `json:"heading_path" maxItems:"6"`
	ContentSHA256 string   `json:"content_sha256" pattern:"^[0-9a-f]{64}$"`
	LineStart     int      `json:"line_start" minimum:"1" maximum:"2147483647"`
	LineEnd       int      `json:"line_end" minimum:"1" maximum:"2147483647"`
	// ResolvedBy says whether the request named the section by its range, its
	// full anchor_id, or an unambiguous heading_slug alias. AnchorID is the
	// full anchor of the section either way.
	ResolvedBy string `json:"resolved_by" enum:"range,anchor,alias"`
	Text       string `json:"text" maxLength:"16000"`
	TextSHA256 string `json:"text_sha256" pattern:"^[0-9a-f]{64}$"`
	TextBytes  int    `json:"text_bytes" minimum:"0" maximum:"64000"`
}

// ValidateTextOutlineRequest checks shape without assuming retained bytes exist.
func ValidateTextOutlineRequest(request TextOutlineRequest) error {
	if err := ValidateTextCitation(request.Citation); err != nil {
		return err
	}
	if request.Offset < 0 || request.Offset > MaxTextNavigationHeadings+1 {
		return ErrInvalidTextNavigation
	}
	return nil
}

// ValidateTextSectionRequest checks arithmetic before any content is opened.
func ValidateTextSectionRequest(request TextSectionRequest) error {
	if err := ValidateTextCitation(request.Citation); err != nil {
		return err
	}
	if request.ExpectedContentSHA256 != "" && !canonical.IsSHA256Hex(request.ExpectedContentSHA256) {
		return ErrInvalidTextNavigation
	}
	section := request.Section
	if request.AnchorID != "" {
		if section != (TextSectionRange{}) || !utf8.ValidString(request.AnchorID) ||
			utf8.RuneCountInString(request.AnchorID) > MaxTextAnchorChars ||
			request.Offset < 0 || request.MaxChars < 1 || request.MaxChars > MaxTextSectionChars {
			return ErrInvalidTextNavigation
		}
		return nil
	}
	if section.Start < 0 || section.End > 2147483647 || section.End <= section.Start ||
		request.Offset < 0 || request.Offset > section.End-section.Start ||
		request.MaxChars < 1 || request.MaxChars > MaxTextSectionChars {
		return ErrInvalidTextNavigation
	}
	return nil
}
