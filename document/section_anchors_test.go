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

// goldenFallback is the anchor of one line of text that no heading holds.
type goldenFallback struct {
	Line     int    `json:"line"`
	AnchorID string `json:"anchor_id"`
}

// goldenAnchors derives the sections of one rendition by the same steps the
// navigation service takes: step over the envelope, find the headings, assign
// anchors, and hash and place each section's text.
func goldenAnchors(t *testing.T, data []byte) ([]goldenSection, []goldenFallback) {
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
	// Each non-blank line before the first heading is cited by its page when the
	// envelope names the pages, otherwise by its line number.
	frontmatter, _, parseErr := document.ParseRenditionFrontMatterV1(data)
	rootEnd := len(body)
	if len(headings) > 0 {
		rootEnd = headings[0].Offset
	}
	var fallbacks []goldenFallback
	for offset, line := 0, 1; offset < rootEnd; line++ {
		end := bytes.IndexByte(body[offset:rootEnd], '\n')
		if end < 0 {
			end = rootEnd - offset
		}
		if len(bytes.TrimSpace(body[offset:offset+end])) != 0 {
			page := 0
			if parseErr == nil {
				page = frontmatter.PageAt(offset)
			}
			fallbacks = append(fallbacks, goldenFallback{Line: line, AnchorID: document.FallbackAnchorID(page, line)})
		}
		offset += end + 1
	}
	return sections, fallbacks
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
			sections, fallbacks := goldenAnchors(t, data)
			got, err := json.Marshal(map[string]any{"grammar": document.SectionAnchorGrammarV1,
				"sections": sections, "fallback_anchors": fallbacks}, json.Deterministic(true))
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

func TestSectionContentSHA256IgnoresLayout(t *testing.T) {
	t.Parallel()
	base := document.SectionContentSHA256([]byte("## A\nbody\n"))
	require.Equal(t, base, document.SectionContentSHA256([]byte("## A\r\nbody\r\n\r\n")))
	require.Equal(t, base, document.SectionContentSHA256([]byte("## A\nbody\n\n---\n\n")))
	require.Equal(t, base, document.SectionContentSHA256([]byte("## A\nbody\n\n---\n\n---\n")))
	require.NotEqual(t, base, document.SectionContentSHA256([]byte("## A\nbody2\n")))
	require.Equal(t, "## A\nbody", string(document.TrimSectionText([]byte("## A\nbody\n\n---\n"))))
	// Only a separator on a line of its own after a blank line is trimmed; a
	// Setext underline, even one with no body, belongs to its section.
	for source, want := range map[string]string{
		"Overview\n---\n\n":           "Overview\n---",
		"Empty\n---":                  "Empty\n---",
		"Empty\r\n---\r\n":            "Empty\r\n---",
		"Empty\n---\n\n---\n":         "Empty\n---",
		"Empty\r\n---\r\n\r\n---\r\n": "Empty\r\n---",
		"text\n\n---\n\n---":          "text",
		"---":                         "",
		"\n---\n":                     "",
		"a\n\n----":                   "a\n\n----",
	} {
		require.Equal(t, want, string(document.TrimSectionText([]byte(source))), "%q", source)
	}
	require.Equal(t, document.SectionContentSHA256([]byte("Empty\n---\n\n---\n")),
		document.SectionContentSHA256([]byte("Empty\n---")))
	require.NotEqual(t, document.SectionContentSHA256([]byte("Empty\n---")),
		document.SectionContentSHA256([]byte("Empty")))
	require.Equal(t, "page-3", document.FallbackAnchorID(3, 12))
	require.Equal(t, "line-12", document.FallbackAnchorID(0, 12))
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

func TestPlainHeadingTitleKeepsLinkLabelsAndDropsEmphasis(t *testing.T) {
	t.Parallel()
	for markdown, want := range map[string]string{
		"[Guide](https://x.test/a_(b)_c)":           "Guide",
		"See [the guide](https://x.test/a(b)c) now": "See the guide now",
		"![alt text](img/a(1).png)":                 "alt text",
		"_Guide_ and *Setup*":                       "Guide and Setup",
		"[Guide](https://x.test \"Guide (draft\")":  "Guide",
		"[Guide](https://x.test \"Guide) draft\")":  "Guide",
		"cafe\u0301_menu":                           "caf\u00e9_menu",
		"snake_case_name":                           "snake_case_name",
		"[open link](https://x.test/a":              "[open link](https://x.test/a",
	} {
		require.Equal(t, want, document.PlainHeadingTitle(markdown), markdown)
	}
}
