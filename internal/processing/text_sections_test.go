package processing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
	"go.kenn.io/docbank/document"
)

func sectionIndex(t *testing.T, source string) textSectionIndex {
	t.Helper()
	index, err := buildTextSectionIndex(t.Context(), []byte(source), newTextSectionParser())
	require.NoError(t, err)
	return index
}

// bounds drops the anchor and verification fields so a test can compare the
// literal boundaries on their own; the identity fields have their own tests.
func bounds(sections []document.TextOutlineEntry) []document.TextOutlineEntry {
	result := make([]document.TextOutlineEntry, len(sections))
	for i, section := range sections {
		result[i] = document.TextOutlineEntry{Start: section.Start, End: section.End, Level: section.Level,
			TitleMarkdown: section.TitleMarkdown, TitleTruncated: section.TitleTruncated}
	}
	return result
}

func TestTextSectionsLiteralBoundaries(t *testing.T) {
	t.Parallel()
	source := "intro\n\n# Parent\nbody\n\n## Child\nmore\n\n# Next\nend"
	index := sectionIndex(t, source)
	require.Equal(t, 47, index.chars)
	require.Equal(t, []document.TextOutlineEntry{
		{Start: 0, End: 47}, {Start: 7, End: 37, Level: 1, TitleMarkdown: "Parent"},
		{Start: 22, End: 37, Level: 2, TitleMarkdown: "Child"},
		{Start: 37, End: 47, Level: 1, TitleMarkdown: "Next"},
	}, bounds(index.sections))
	for _, tc := range []struct{ start, end, wantStart, wantEnd int }{
		{18, 26, 7, 37}, {30, 34, 22, 37}, {34, 40, 0, 47},
	} {
		page, err := index.outline(document.TextOutlineRequest{
			Citation: document.TextCitation{Start: tc.start, End: tc.end}})
		require.NoError(t, err)
		require.Equal(t, document.TextSectionRange{Start: tc.wantStart, End: tc.wantEnd},
			page.EnclosingSection)
	}
}

func TestTextSectionsMarkdown(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source string
		want         []document.TextOutlineEntry
	}{
		{"setext", "First\nsecond\n===\nbody", []document.TextOutlineEntry{
			{Start: 0, End: 21}, {Start: 0, End: 21, Level: 1, TitleMarkdown: "First second"}}},
		{"empty repeated skipped", "#\n\n### Same\nx\n\n### Same\ny", []document.TextOutlineEntry{
			{Start: 0, End: 25}, {Start: 0, End: 25, Level: 1},
			{Start: 3, End: 15, Level: 3, TitleMarkdown: "Same"},
			{Start: 15, End: 25, Level: 3, TitleMarkdown: "Same"}}},
		{"unicode CRLF indentation", "é界e\u0301\r\n\r\n   # **Hi** \\*x\\*\r\nz",
			[]document.TextOutlineEntry{
				{Start: 0, End: 28}, {Start: 8, End: 28, Level: 1, TitleMarkdown: "**Hi** \\*x\\*"}}},
		{"containers and code",
			"> # quote\n\n- # list\n\n```\n# fence\n```\n\n    # code\n\n\\# escaped\n\n# Real\nx",
			[]document.TextOutlineEntry{{Start: 0, End: 70},
				{Start: 62, End: 70, Level: 1, TitleMarkdown: "Real"}}},
		{"GFM table", "| A | B |\n| - | - |\n| # nope | ok |\n\n# End\nx",
			[]document.TextOutlineEntry{{Start: 0, End: 44},
				{Start: 37, End: 44, Level: 1, TitleMarkdown: "End"}}},
		{"table before setext marker", "A | B\n- | -\nx | y\n---\n\n# End\nz",
			[]document.TextOutlineEntry{{Start: 0, End: 30},
				{Start: 23, End: 30, Level: 1, TitleMarkdown: "End"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, bounds(sectionIndex(t, tc.source).sections))
		})
	}
}

func TestTextSectionsNormalizedText(t *testing.T) {
	t.Parallel()
	ep, err := document.NewEvidencePolicy(100_000)
	require.NoError(t, err)
	evidence, err := document.NormalizeEvidenceV1(document.SourceEvidenceV1{
		ContractVersion: document.SourceEvidenceContractV1, Completeness: document.EvidenceComplete,
		Family: "text", UnitKind: document.EvidenceUnitSection, Units: []document.SourceEvidenceUnitV1{
			{Order: 0, Locator: document.SourceEvidenceLocatorV1{Kind: document.EvidenceLocatorSection,
				IndexOrigin: document.EvidenceIndexOriginNone}, Text: "# comment\n\nvalue"},
			{Order: 1, Locator: document.SourceEvidenceLocatorV1{Kind: document.EvidenceLocatorSection,
				IndexOrigin: document.EvidenceIndexOriginNone}, Text: "tail"},
		}}, ep)
	require.NoError(t, err)
	rp, err := document.NewRenditionPolicy(document.RenditionLimits{
		MaxDocumentChars: 100_000, MaxUnitRunes: 100_000, MaxSegmentRunes: 4000})
	require.NoError(t, err)
	rendition, err := document.BuildRenditionV1(evidence, rp)
	require.NoError(t, err)
	require.Equal(t, "# comment\nvalue\n\n---\n\ntail\n", string(rendition.Markdown))
	index := sectionIndex(t, string(rendition.Markdown))
	require.Len(t, index.sections, 2)
	require.Equal(t, "comment", index.sections[1].TitleMarkdown)
}

func TestTextSectionsOutline(t *testing.T) {
	t.Parallel()
	var source strings.Builder
	for i := range 51 {
		fmt.Fprintf(&source, "# H%02d\nx\n", i)
	}
	index := sectionIndex(t, source.String())
	request := document.TextOutlineRequest{Citation: document.TextCitation{Start: 405, End: 406}}
	page, err := index.outline(request)
	require.NoError(t, err)
	require.Equal(t, 52, page.Total)
	require.Len(t, page.Sections, 50)
	require.Equal(t, 50, *page.NextOffset)
	require.Equal(t, document.TextSectionRange{Start: 400, End: 408}, page.EnclosingSection)
	require.Equal(t, document.TextOutlineEntry{Start: 0, End: 408}, bounds(page.Sections[:1])[0])
	request.Offset = 50
	page, err = index.outline(request)
	require.NoError(t, err)
	require.Equal(t, []document.TextOutlineEntry{
		{Start: 392, End: 400, Level: 1, TitleMarkdown: "H49"},
		{Start: 400, End: 408, Level: 1, TitleMarkdown: "H50"}}, bounds(page.Sections))
	require.Nil(t, page.NextOffset)
	request.Offset = 52
	page, err = index.outline(request)
	require.NoError(t, err)
	require.NotNil(t, page.Sections)
	require.Empty(t, page.Sections)
	require.Nil(t, page.NextOffset)
	request.Offset = 53
	_, err = index.outline(request)
	require.ErrorIs(t, err, document.ErrInvalidTextNavigation)
	for _, size := range []int{160, 161} {
		index = sectionIndex(t, "# "+strings.Repeat("界", size))
		require.Equal(t, 0, index.sections[1].Start)
		require.Equal(t, index.sections[0].End, index.sections[1].End)
		require.Equal(t, strings.Repeat("界", 160), index.sections[1].TitleMarkdown)
		require.Equal(t, size == 161, index.sections[1].TitleTruncated)
	}
}

func TestTextSectionsPages(t *testing.T) {
	t.Parallel()
	source := "# Long\r\n" + strings.Repeat("é界e\u0301\r\n", 6000) + "\n# Next\ntail"
	index := sectionIndex(t, source)
	request := document.TextSectionRequest{Citation: document.TextCitation{Start: 1, End: 2},
		Section: document.TextSectionRange{Start: 0, End: 36009}, MaxChars: 16000}
	var combined strings.Builder
	for i, size := range []int{16000, 9000, 16000} {
		request.MaxChars = size
		page, err := index.page(t.Context(), []byte(source), request)
		require.NoError(t, err)
		require.Equal(t, i == 2, page.Complete)
		require.Equal(t, request.Offset, page.ActualStart)
		require.Equal(t, utf8.RuneCountInString(page.Text), page.ActualEnd-page.ActualStart)
		require.Equal(t, len(page.Text), page.TextBytes)
		require.Equal(t, fmt.Sprintf("%x", sha256.Sum256([]byte(page.Text))), page.TextSHA256)
		require.Greater(t, page.NextOffset, request.Offset)
		combined.WriteString(page.Text)
		request.Offset = page.NextOffset
	}
	require.Equal(t, "# Long\r\n"+strings.Repeat("é界e\u0301\r\n", 6000)+"\n", combined.String())
	page, err := index.page(t.Context(), []byte(source), request)
	require.NoError(t, err)
	require.True(t, page.Complete)
	require.Empty(t, page.Text)
	require.Zero(t, page.TextBytes)
	require.Equal(t, request.Offset, page.NextOffset)
	require.Equal(t, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		page.TextSHA256)
	request.Offset = 0
	request.Section.End--
	_, err = index.page(t.Context(), []byte(source), request)
	require.ErrorIs(t, err, document.ErrInvalidTextNavigation)
	request.Section = document.TextSectionRange{Start: 36009, End: 36020}
	page, err = index.page(t.Context(), []byte(source), request)
	require.NoError(t, err)
	require.Equal(t, "# Next\ntail", page.Text)
}

func TestTextSectionsLimits(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source string
		ok           bool
	}{
		{"lines at cap", strings.Repeat("\n", 65536), true},
		{"lines over cap", strings.Repeat("\n", 65537), false},
		{"headings at cap", strings.Repeat("# x\n", 4096), true},
		{"headings over cap", strings.Repeat("# x\n", 4097), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := buildTextSectionIndex(t.Context(), []byte(tc.source), newTextSectionParser())
			if tc.ok {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, document.ErrTextNavigationLimit)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := buildTextSectionIndex(ctx, []byte("# x\n"), newTextSectionParser())
	require.ErrorIs(t, err, context.Canceled)
}

func TestTextSectionsInlineMarkers(t *testing.T) {
	t.Parallel()
	source := []byte("# Title\n" + strings.Repeat("[a](", 4096))
	index, err := buildTextSectionIndex(t.Context(), source, newTextSectionParser())
	require.NoError(t, err)
	require.Equal(t, []document.TextOutlineEntry{
		{Start: 0, End: 16392}, {Start: 0, End: 16392, Level: 1, TitleMarkdown: "Title"},
	}, bounds(index.sections))
}

func BenchmarkTextSectionsInlineMarkers(b *testing.B) {
	for _, marker := range []struct{ name, text string }{
		{"links", "[a]("}, {"emphasis", "*a"}, {"brackets", "["},
	} {
		for _, size := range []int{16 << 10, 128 << 10, 4 << 20} {
			b.Run(fmt.Sprintf("%s/%dKiB", marker.name, size>>10), func(b *testing.B) {
				data := []byte("# Title\n" + strings.Repeat(marker.text, (size-8)/len(marker.text)))
				b.SetBytes(int64(len(data)))
				b.ReportAllocs()
				b.ResetTimer()
				for b.Loop() {
					index, err := buildTextSectionIndex(b.Context(), data, newTextSectionParser())
					if err != nil || len(index.sections) != 2 || index.sections[1].TitleMarkdown != "Title" {
						b.Fatalf("unexpected outline: %#v, %v", index, err)
					}
				}
			})
		}
	}
}

func anchorsByID(index textSectionIndex) map[string]document.TextOutlineEntry {
	result := make(map[string]document.TextOutlineEntry)
	for _, section := range index.sections {
		result[section.AnchorID] = section
	}
	return result
}

func TestTextSectionsIdentityStaysStable(t *testing.T) {
	t.Parallel()
	base := "# Guide\n\n## A\nalpha\n\n## B\nbravo\n\n## C\ncharlie\n"
	before := anchorsByID(sectionIndex(t, base))
	// An edit to one sibling changes only that sibling's content hash.
	edited := anchorsByID(sectionIndex(t, strings.Replace(base, "bravo", "bravo edited", 1)))
	for id, section := range before {
		require.Contains(t, edited, id)
		if id == "guide/b" || id == "guide" || id == "" {
			require.NotEqual(t, section.ContentSHA256, edited[id].ContentSHA256, id)
			continue
		}
		require.Equal(t, section.ContentSHA256, edited[id].ContentSHA256, id)
	}
	// The same Markdown behind a different layout (another engine's envelope,
	// CRLF line ends, a trailing unit separator) keeps every anchor and hash.
	envelope, err := os.ReadFile("../../document/testdata/anchors/golden-v1/frontmatter-separators.md")
	require.NoError(t, err)
	front := envelope[:document.RenditionFrontMatterLength(envelope)]
	other := anchorsByID(sectionIndex(t, string(front)+strings.ReplaceAll(base, "\n", "\r\n")+"\n---\n"))
	for id, section := range before {
		if id == "" {
			continue
		}
		require.Equal(t, section.ContentSHA256, other[id].ContentSHA256, id)
		require.Equal(t, section.HeadingPath, other[id].HeadingPath, id)
	}
}

func TestTextSectionsSkipEnvelope(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("../../document/testdata/anchors/golden-v1/frontmatter-separators.md")
	require.NoError(t, err)
	index := sectionIndex(t, string(data))
	// Without the fix the envelope's closing "---" underlines a Setext heading
	// and each "---" unit separator would be another heading boundary.
	require.Len(t, index.sections, 3)
	require.Equal(t, "page-one", index.sections[1].AnchorID)
	require.Equal(t, "page-two", index.sections[2].AnchorID)
	require.Equal(t, 1, index.sections[1].LineStart)
	require.Equal(t, 3, index.sections[1].LineEnd)
	require.Equal(t, utf8.RuneCount(data), index.chars)
	require.Zero(t, index.sections[0].Start)
}

func TestTextSectionsPageByAnchor(t *testing.T) {
	t.Parallel()
	source := "# Guide\n\n## Setup\none\n\n## Usage\ntwo\n\n### Setup\nthree\n"
	index := sectionIndex(t, source)
	read := func(anchor string) (document.TextSectionPage, error) {
		return index.page(t.Context(), []byte(source), document.TextSectionRequest{
			Citation: document.TextCitation{Start: 0, End: 1}, AnchorID: anchor, MaxChars: 16000})
	}
	page, err := read("guide/usage/setup")
	require.NoError(t, err)
	require.Equal(t, "### Setup\nthree\n", page.Text)
	require.Equal(t, "guide/usage/setup", page.AnchorID)
	require.Equal(t, []string{"Guide", "Usage", "Setup"}, page.HeadingPath)
	require.Equal(t, 9, page.LineStart)
	require.Equal(t, 10, page.LineEnd)
	require.Equal(t, document.SectionContentSHA256([]byte(page.Text)), page.ContentSHA256)
	// An unambiguous leaf alias selects the same section; "setup" ends two
	// sections and so is no alias, and neither anchor nor alias guesses.
	byAlias, err := read("usage")
	require.NoError(t, err)
	require.Equal(t, "guide/usage", byAlias.AnchorID)
	_, err = read("setup")
	require.ErrorIs(t, err, document.ErrTextSectionMissing)
	_, err = read("guide/missing")
	require.ErrorIs(t, err, document.ErrTextSectionMissing)
	byRange, err := index.page(t.Context(), []byte(source), document.TextSectionRequest{
		Citation: document.TextCitation{Start: 0, End: 1}, Section: document.TextSectionRange{
			Start: byAlias.Section.Start, End: byAlias.Section.End}, MaxChars: 16000})
	require.NoError(t, err)
	require.Equal(t, document.SectionResolvedByRange, byRange.ResolvedBy)
	byRange.ResolvedBy = byAlias.ResolvedBy
	require.Equal(t, byAlias, byRange)
}

func TestTextSectionsFailClosedOnAnchorAndHash(t *testing.T) {
	t.Parallel()
	source := "# Guide\n\n## Setup\none\n\n## Usage\ntwo\n\n### Setup\nthree\n"
	index := sectionIndex(t, source)
	read := func(request document.TextSectionRequest) (document.TextSectionPage, error) {
		request.Citation = document.TextCitation{Start: 0, End: 1}
		request.MaxChars = 16000
		return index.page(t.Context(), []byte(source), request)
	}
	usage, err := read(document.TextSectionRequest{AnchorID: "guide/usage"})
	require.NoError(t, err)
	require.Equal(t, document.SectionResolvedByAnchor, usage.ResolvedBy)

	// The saved hash still matches: the section resolves, by anchor or by alias.
	page, err := read(document.TextSectionRequest{AnchorID: "guide/usage", ExpectedContentSHA256: usage.ContentSHA256})
	require.NoError(t, err)
	require.Equal(t, usage.Text, page.Text)
	page, err = read(document.TextSectionRequest{AnchorID: "usage", ExpectedContentSHA256: usage.ContentSHA256})
	require.NoError(t, err)
	require.Equal(t, "guide/usage", page.AnchorID)
	require.Equal(t, document.SectionResolvedByAlias, page.ResolvedBy)

	// A different hash is stale, and no text comes back for it.
	page, err = read(document.TextSectionRequest{AnchorID: "guide/usage", ExpectedContentSHA256: strings.Repeat("0", 64)})
	require.ErrorIs(t, err, document.ErrTextSectionStale)
	require.Empty(t, page.Text)

	// An absent or ambiguous anchor is missing; the whole document is never returned.
	for _, anchor := range []string{"guide/removed", "setup", "guide/usage/"} {
		page, err = read(document.TextSectionRequest{AnchorID: anchor, ExpectedContentSHA256: usage.ContentSHA256})
		require.ErrorIs(t, err, document.ErrTextSectionMissing, anchor)
		require.Empty(t, page.Text, anchor)
	}

	// The hash also guards a read by range, which carries no anchor to check.
	byRange := document.TextSectionRequest{Section: document.TextSectionRange{Start: usage.Section.Start, End: usage.Section.End}}
	byRange.ExpectedContentSHA256 = strings.Repeat("0", 64)
	_, err = read(byRange)
	require.ErrorIs(t, err, document.ErrTextSectionStale)
	byRange.ExpectedContentSHA256 = usage.ContentSHA256
	page, err = read(byRange)
	require.NoError(t, err)
	require.Equal(t, document.SectionResolvedByRange, page.ResolvedBy)
}

// A re-render that shifts lines and edits another section keeps an unchanged
// section resolvable by its saved anchor and hash; the edited one goes stale
// and a removed one goes missing.
func TestTextSectionsAcrossReRender(t *testing.T) {
	t.Parallel()
	old := "# Guide\n\n## A\nalpha\n\n## B\nbravo\n\n## C\ncharlie\n"
	saved := map[string]string{}
	for _, entry := range sectionIndex(t, old).sections[1:] {
		saved[entry.AnchorID] = entry.ContentSHA256
	}
	next := "preface line\n\n# Guide\n\n## A\nalpha\n\n## B\nbravo edited\n"
	index := sectionIndex(t, next)
	resolve := func(anchor string) error {
		_, err := index.page(t.Context(), []byte(next), document.TextSectionRequest{
			Citation: document.TextCitation{Start: 0, End: 1}, AnchorID: anchor,
			ExpectedContentSHA256: saved[anchor], MaxChars: 16000})
		return err
	}
	require.NoError(t, resolve("guide/a"))
	require.ErrorIs(t, resolve("guide/b"), document.ErrTextSectionStale)
	require.ErrorIs(t, resolve("guide/c"), document.ErrTextSectionMissing)
	require.ErrorIs(t, resolve("guide"), document.ErrTextSectionStale, "a parent holds its edited child")
}

func TestTextSectionsPartsOfLongUnheadedText(t *testing.T) {
	t.Parallel()
	var source strings.Builder
	for i := range 400 {
		fmt.Fprintf(&source, "Paragraph %d of an unheaded synthetic record.\n\n", i)
	}
	index := sectionIndex(t, source.String())
	require.Greater(t, len(index.sections), 2)
	for i, part := range index.sections[1:] {
		require.Equal(t, fmt.Sprintf("part-%d", i+1), part.AnchorID)
		require.Zero(t, part.Level, "a part is not a heading")
		require.Empty(t, part.TitleMarkdown)
		require.LessOrEqual(t, part.End-part.Start, document.MaxUnheadedPartBytes)
	}
	last := index.sections[len(index.sections)-1]
	require.Equal(t, index.chars, last.End)

	page, err := index.page(t.Context(), []byte(source.String()), document.TextSectionRequest{
		Citation: document.TextCitation{Start: 0, End: 1}, AnchorID: "part-2", MaxChars: document.MaxTextSectionChars})
	require.NoError(t, err)
	require.Equal(t, document.SectionResolvedByAnchor, page.ResolvedBy)
	require.True(t, page.Complete, "a part fits one page")
	require.Contains(t, page.Text, "Paragraph ")

	// A citation inside a part is cited to the part, and to its line.
	marker := "Paragraph 399 "
	offset := strings.Index(source.String(), marker)
	cited := document.ResolvedTextCitation{Citation: document.TextCitation{Start: offset, End: offset + len(marker)}}
	index.place([]byte(source.String()), &cited)
	require.Equal(t, last.AnchorID, cited.AnchorID)
	require.Equal(t, last.ContentSHA256, cited.ContentSHA256)
}

func TestPlaceTextCitationKeepsARealHeadingNamedPart(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("../../document/testdata/anchors/golden-v1/paged-preamble.md")
	require.NoError(t, err)
	// Insert a heading after the last navigation entry and keep the envelope valid.
	const marker = "Continues the chapter"
	source := strings.Replace(string(data), marker, "# Part 1\n\n"+marker, 1)
	closing := strings.Index(source[4:], "\n---\n") + 4 + len("\n---\n")
	oldSum := sha256.Sum256([]byte(string(data)[strings.Index(string(data)[4:], "\n---\n")+4+len("\n---\n"):]))
	newSum := sha256.Sum256([]byte(source[closing:]))
	source = strings.Replace(source, hex.EncodeToString(oldSum[:]), hex.EncodeToString(newSum[:]), 1)
	_, _, err = document.ParseRenditionFrontMatterV1([]byte(source))
	require.NoError(t, err, "the edited envelope stays a valid paged rendition")
	placed := placeAt(t, source, marker)
	require.Equal(t, "part-1", placed.AnchorID, "a heading titled Part 1 keeps its own anchor in a paged rendition")
}
