package document_test

import (
	"bytes"
	"encoding/json/v2"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.kenn.io/docbank/document"
)

var updateAnchorGolden = flag.Bool("update-anchor-golden", false, "rewrite document/testdata/anchors/golden-v1/*.json")

// goldenSection is one expected section of a golden rendition.
type goldenSection struct {
	Level         int      `json:"level"`
	Title         string   `json:"title"`
	AnchorID      string   `json:"anchor_id"`
	HeadingSlug   string   `json:"heading_slug,omitempty"`
	HeadingPath   []string `json:"heading_path"`
	ContentSHA256 string   `json:"content_sha256"`
	LineStart     int      `json:"line_start"`
	LineEnd       int      `json:"line_end"`
}

// goldenAnchors derives the sections of one rendition by the same steps the
// navigation service takes: step over the envelope, find the headings, assign
// anchors, and hash and place each section's text.
func goldenAnchors(t *testing.T, data []byte) []goldenSection {
	t.Helper()
	front := document.RenditionFrontMatterLength(data)
	body := data[front:]
	headings, err := document.ScanMarkdownHeadings(body, document.NewMarkdownSectionParser(),
		document.MaxTextNavigationHeadings)
	require.NoError(t, err)
	inputs := make([]document.SectionHeading, len(headings))
	for i, heading := range headings {
		inputs[i] = heading.SectionHeading()
	}
	anchors := document.AssignSectionAnchors(inputs)
	sections := make([]goldenSection, 0, len(headings)+1)
	ends := make([]int, len(headings))
	for i := range headings {
		ends[i] = len(body)
		for j := i + 1; j < len(headings); j++ {
			if headings[j].Level <= headings[i].Level {
				ends[i] = headings[j].Offset
				break
			}
		}
	}
	describe := func(start, end int) (string, int, int) {
		text := body[start:end]
		line := 1 + bytes.Count(body[:start], []byte{'\n'})
		return document.SectionContentSHA256(text), line, line + bytes.Count(document.TrimSectionText(text), []byte{'\n'})
	}
	sum, first, last := describe(0, len(body))
	sections = append(sections, goldenSection{HeadingPath: []string{}, ContentSHA256: sum, LineStart: first, LineEnd: last})
	for i, heading := range headings {
		sum, first, last := describe(heading.Offset, ends[i])
		sections = append(sections, goldenSection{Level: heading.Level, Title: heading.TitleMarkdown,
			AnchorID: anchors[i].ID, HeadingSlug: anchors[i].Alias, HeadingPath: anchors[i].HeadingPath,
			ContentSHA256: sum, LineStart: first, LineEnd: last})
	}
	return sections
}

// TestSectionAnchorGoldenV1 pins SectionAnchorGrammarV1 against synthetic
// renditions under testdata/anchors/golden-v1. Another implementation of the
// grammar can run the same inputs and compare with the expected files.
func TestSectionAnchorGoldenV1(t *testing.T) {
	t.Parallel()
	inputs, err := filepath.Glob("testdata/anchors/golden-v1/*.md")
	require.NoError(t, err)
	require.NotEmpty(t, inputs)
	for _, input := range inputs {
		name := strings.TrimSuffix(filepath.Base(input), ".md")
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data, err := os.ReadFile(input)
			require.NoError(t, err)
			got, err := json.Marshal(map[string]any{"grammar": document.SectionAnchorGrammarV1, "sections": goldenAnchors(t, data)},
				json.Deterministic(true))
			require.NoError(t, err)
			want := strings.TrimSuffix(input, ".md") + ".expected.json"
			if *updateAnchorGolden {
				require.NoError(t, os.WriteFile(want, append(got, '\n'), 0o644))
			}
			expected, err := os.ReadFile(want)
			require.NoError(t, err)
			require.JSONEq(t, string(expected), string(got))
		})
	}
}

func TestSectionAnchorGrammar(t *testing.T) {
	t.Parallel()
	anchors := document.AssignSectionAnchors([]document.SectionHeading{
		{Level: 1, PlainTitle: "Guide"},
		{Level: 2, PlainTitle: "Setup"},
		{Level: 3, PlainTitle: "Notes"},
		{Level: 2, PlainTitle: "Usage"},
		{Level: 3, PlainTitle: "Notes"},
		{Level: 3, PlainTitle: "Notes"},
		{Level: 2, PlainTitle: "Setup"},
	})
	var ids, aliases []string
	for _, anchor := range anchors {
		ids, aliases = append(ids, anchor.ID), append(aliases, anchor.Alias)
	}
	require.Equal(t, []string{"guide", "guide/setup", "guide/setup/notes", "guide/usage",
		"guide/usage/notes", "guide/usage/notes-2", "guide/setup-2"}, ids)
	// "notes" ends two sections, so only unique leaves get an alias.
	require.Equal(t, []string{"", "setup", "", "usage", "", "notes-2", "setup-2"}, aliases)
	require.Equal(t, []string{"Guide", "Usage"}, anchors[3].HeadingPath)
	require.Equal(t, []string{"Guide", "Usage", "Notes"}, anchors[5].HeadingPath)
}

func TestHeadingSlug(t *testing.T) {
	t.Parallel()
	for markdown, want := range map[string]string{
		"Plain Title":                   "plain-title",
		"Caf\u00e9 & Cr\u00e8me (v2.0)": "caf\u00e9--cr\u00e8me-v20",
		"`code` and **bold**":           "code-and-bold",
		"[Link text](https://x.test)":   "link-text",
		"A_B -- C":                      "a_b----c",
		"!!!":                           "section",
		"":                              "section",
		"<b>tag</b> \\*literal\\*":      "tag-literal",
		"e\u0301":                       "\u00e9",
	} {
		require.Equal(t, want, document.HeadingSlug(document.PlainHeadingTitle(markdown)), markdown)
	}
}

func TestSectionContentSHA256IgnoresLayout(t *testing.T) {
	t.Parallel()
	base := document.SectionContentSHA256([]byte("## A\nbody\n"))
	require.Equal(t, base, document.SectionContentSHA256([]byte("## A\r\nbody\r\n\r\n")))
	require.Equal(t, base, document.SectionContentSHA256([]byte("## A\nbody\n\n---\n\n")))
	require.Equal(t, base, document.SectionContentSHA256([]byte("## A\nbody\n\n---\n\n---\n")))
	require.NotEqual(t, base, document.SectionContentSHA256([]byte("## A\nbody2\n")))
	require.Equal(t, "## A\nbody", string(document.TrimSectionText([]byte("## A\nbody\n\n---\n"))))
}

func TestRenditionFrontMatterLength(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("testdata/anchors/golden-v1/frontmatter-separators.md")
	require.NoError(t, err)
	n := document.RenditionFrontMatterLength(data)
	require.Positive(t, n)
	require.True(t, bytes.HasPrefix(data[n:], []byte("# Page One")))
	require.Zero(t, document.RenditionFrontMatterLength([]byte("---\nnot: docbank\n---\n# T\n")))
	require.Zero(t, document.RenditionFrontMatterLength([]byte("# Title\n")))
	require.Zero(t, document.RenditionFrontMatterLength([]byte("---\ndocbank:\n  contract: \"docbank-sanitized-markdown/v1\"\nno closing")))
}

func TestSectionAliasNeverShadowsAnAnchorID(t *testing.T) {
	t.Parallel()
	anchors := document.AssignSectionAnchors([]document.SectionHeading{
		{Level: 1, PlainTitle: "Usage"}, {Level: 2, PlainTitle: "Setup"},
		{Level: 1, PlainTitle: "Other"}, {Level: 2, PlainTitle: "Usage"},
	})
	require.Equal(t, "usage", anchors[0].ID)
	require.Equal(t, "other/usage", anchors[3].ID)
	require.Empty(t, anchors[3].Alias, "alias \"usage\" would also be the id of the first section")
	require.Equal(t, "setup", anchors[1].Alias)
}

func TestHeadingAnchorIgnoresLongLinkDestination(t *testing.T) {
	t.Parallel()
	scan := func(destination string) document.MarkdownHeading {
		source := []byte("# [Guide](https://example.test/" + destination + ")\n\nbody\n")
		headings, err := document.ScanMarkdownHeadings(source, document.NewMarkdownSectionParser(),
			document.MaxTextNavigationHeadings)
		require.NoError(t, err)
		require.Len(t, headings, 1)
		return headings[0]
	}
	short, long := scan("a"), scan(strings.Repeat("longer/", 40))
	require.True(t, long.TitleTruncated, "the display label is cut")
	require.Equal(t, "Guide", long.PlainTitle)
	require.Equal(t, short.PlainTitle, long.PlainTitle)
	require.Equal(t, document.AssignSectionAnchors([]document.SectionHeading{short.SectionHeading()}),
		document.AssignSectionAnchors([]document.SectionHeading{long.SectionHeading()}))
}
