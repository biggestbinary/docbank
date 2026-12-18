package document_test

import (
	"testing"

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
