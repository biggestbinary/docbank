package document_test

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.kenn.io/docbank/document"
)

func indexSections(t *testing.T, markdown string) document.MarkdownSections {
	t.Helper()
	headings, err := document.ScanMarkdownHeadings([]byte(markdown), document.NewMarkdownSectionParser(),
		document.MaxTextNavigationHeadings)
	require.NoError(t, err)
	return document.IndexMarkdownSections([]byte(markdown), headings)
}

func TestIndexMarkdownSectionsNestsRepeatedHeadings(t *testing.T) {
	t.Parallel()
	markdown := "intro\n\n# Guide\n\ntext\n\n## Step\n\none\n\n## Step\n\ntwo\n\n---\n\n# Guide\n\nlast é\n"
	sections := indexSections(t, markdown)
	require.Len(t, sections, 5)

	var anchors []string
	for _, section := range sections {
		anchors = append(anchors, section.AnchorID)
	}
	assert.Equal(t, []string{"", "guide", "guide/step", "guide/step-2", "guide-2"}, anchors)

	root, guide, second := sections[0], sections[1], sections[3]
	assert.Equal(t, 0, root.ByteStart)
	assert.Equal(t, len(markdown), root.ByteEnd)
	assert.Equal(t, []string{}, root.HeadingPath)
	assert.Equal(t, []string{"Guide", "Step"}, second.HeadingPath)
	assert.Equal(t, 3, guide.LineStart)
	assert.Equal(t, 13, guide.LineEnd, "a parent section holds its subsections and ends at the last text line")
	assert.Equal(t, document.SectionContentSHA256([]byte(markdown[guide.ByteStart:guide.ByteEnd])), guide.ContentSHA256)
	assert.Equal(t, second.ByteStart+len("## Step\n\ntwo\n\n---\n\n"), sections[4].ByteStart)
	assert.Equal(t, sections[4].ByteStart, second.ByteEnd, "a section runs to the next heading of the same or a shallower level")
}

func TestMarkdownSectionsInnermostNamesNoSectionBeforeTheFirstHeading(t *testing.T) {
	t.Parallel()
	markdown := "intro\n\n# A\n\none\n\n## B\n\ntwo\n\n# C\n"
	sections := indexSections(t, markdown)
	assert.Zero(t, sections.Innermost(0))
	assert.Equal(t, "a", sections[sections.Innermost(len("intro\n\n# A\n"))].AnchorID)
	assert.Equal(t, "a/b", sections[sections.Innermost(len("intro\n\n# A\n\none\n\n## B\n\nt"))].AnchorID)
	assert.Equal(t, "c", sections[sections.Innermost(len(markdown)-1)].AnchorID)
}

func unheadedBody(paragraphs int) string {
	var body strings.Builder
	for i := range paragraphs {
		fmt.Fprintf(&body, "Paragraph %d of an unheaded synthetic record with filler words.\n\n", i)
	}
	return body.String()
}

func TestIndexMarkdownSectionsPartsLargeUnheadedText(t *testing.T) {
	t.Parallel()
	markdown := unheadedBody(400)
	require.Greater(t, len(markdown), document.MaxUnheadedPartBytes)
	sections := indexSections(t, markdown)
	require.Greater(t, len(sections), 2, "a long unheaded document is more than one section")
	assert.Empty(t, sections[0].AnchorID, "the document itself keeps the empty anchor")
	assert.Equal(t, len(markdown), sections[0].ByteEnd)
	next := 0
	for i, part := range sections[1:] {
		assert.Equal(t, fmt.Sprintf("part-%d", i+1), part.AnchorID)
		assert.Equal(t, []string{}, part.HeadingPath)
		assert.Equal(t, next, part.ByteStart, "parts follow one another without a gap")
		assert.LessOrEqual(t, part.ByteEnd-part.ByteStart, document.MaxUnheadedPartBytes)
		assert.Equal(t, document.SectionContentSHA256([]byte(markdown[part.ByteStart:part.ByteEnd])), part.ContentSHA256)
		assert.True(t, part.ByteStart == 0 || strings.HasSuffix(markdown[:part.ByteStart], "\n\n"), "a part starts on a paragraph")
		next = part.ByteEnd
	}
	assert.Equal(t, len(markdown), next)
	assert.Equal(t, 1, sections[1].LineStart)
	assert.Equal(t, fmt.Sprintf("part-%d", len(sections)-1), sections[sections.Innermost(len(markdown)-1)].AnchorID)
}

func TestIndexMarkdownSectionsKeepsSmallAndHeadedTextWhole(t *testing.T) {
	t.Parallel()
	assert.Len(t, indexSections(t, unheadedBody(20)), 1, "a short unheaded document is one section")
	headed := "# Title\n\n" + unheadedBody(400)
	assert.Len(t, indexSections(t, headed), 2, "a document with a heading keeps its heading sections")
}

func TestIndexMarkdownSectionsPartsCutBetweenUnitsFirst(t *testing.T) {
	t.Parallel()
	var markdown strings.Builder
	for i := range 6 {
		if i > 0 {
			markdown.WriteString("\n\n---\n\n")
		}
		fmt.Fprintf(&markdown, "Page %d\n\n%s", i, strings.Repeat("filler words on a page. ", 150))
	}
	sections := indexSections(t, markdown.String())
	require.Greater(t, len(sections), 2)
	for _, part := range sections[2:] {
		assert.True(t, strings.HasPrefix(markdown.String()[part.ByteStart:], "Page "), "a cut falls on a unit separator when one is near")
	}
}

func TestIndexMarkdownSectionsPartsSplitOneLongLineOnRuneBoundaries(t *testing.T) {
	t.Parallel()
	markdown := strings.Repeat("界", document.MaxUnheadedPartBytes)
	sections := indexSections(t, markdown)
	require.Greater(t, len(sections), 2)
	for _, part := range sections[1:] {
		assert.True(t, utf8.ValidString(markdown[part.ByteStart:part.ByteEnd]), "no part cuts a character in two")
	}
}

func TestIndexMarkdownSectionsPartsNeverExceedThePartSizeWithTrailingNewline(t *testing.T) {
	t.Parallel()
	markdown := strings.Repeat("a", 2*document.MaxUnheadedPartBytes) + "\n"
	sections := indexSections(t, markdown)
	require.Len(t, sections, 4, "the trailing newline needs a third part")
	for _, part := range sections[1:] {
		assert.LessOrEqual(t, part.ByteEnd-part.ByteStart, document.MaxUnheadedPartBytes)
	}
	assert.Len(t, indexSections(t, strings.Repeat("a", document.MaxUnheadedPartBytes)), 1, "exactly one part stays whole")
}
