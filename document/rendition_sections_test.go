package document

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func sectionRendition(t *testing.T, units ...SourceEvidenceUnitV1) RenditionV1 {
	t.Helper()
	evidence := normalizeRenditionEvidence(t, SourceEvidenceV1{
		ContractVersion: SourceEvidenceContractV1, Completeness: EvidenceComplete,
		Family: "text", UnitKind: EvidenceUnitSection, Units: units})
	policy, err := NewRenditionPolicy(testRenditionLimits(100_000))
	require.NoError(t, err)
	rendition, err := BuildRenditionV1(evidence, policy)
	require.NoError(t, err)
	return rendition
}

func sectionUnit(order int, text string, headings ...string) SourceEvidenceUnitV1 {
	return SourceEvidenceUnitV1{Order: order, Text: text, HeadingPath: headings,
		Locator: SourceEvidenceLocatorV1{Kind: EvidenceLocatorSection, IndexOrigin: EvidenceIndexOriginNone}}
}

func TestBuildRenditionSplitsUnitsAtHeadings(t *testing.T) {
	t.Parallel()
	rendition := sectionRendition(t,
		sectionUnit(0, "Preamble line.\n\n# Guide\n\nIntro.\n\n## Setup\n\nSetup text.\n\n## Usage\n\nUse it.\n\n# Appendix\n\nExtra."),
		sectionUnit(1, "No headings in this unit."))
	var paths [][]string
	for _, unit := range rendition.Units {
		paths = append(paths, unit.HeadingPath)
	}
	assert.Equal(t, [][]string{nil, {"Guide"}, {"Guide", "Setup"}, {"Guide", "Usage"}, {"Appendix"}, {"Appendix"}}, paths)
	require.Len(t, rendition.LexicalSegments, 6, "each section has its own lexical segment")
	for index, segment := range rendition.LexicalSegments {
		assert.Equal(t, rendition.Units[index].ID, segment.UnitID)
		assert.Equal(t, rendition.Units[index].Text, segment.Text)
	}
	assert.Contains(t, rendition.LexicalSegments[2].Text, "Setup text")
	assert.NotContains(t, rendition.LexicalSegments[2].Text, "Intro")
	assert.Equal(t, string(rendition.Markdown), strings.Join([]string{
		rendition.Units[0].Text + rendition.Units[1].Text + rendition.Units[2].Text + rendition.Units[3].Text + rendition.Units[4].Text,
		rendition.Units[5].Text}, "\n\n---\n\n")+"\n", "pieces concatenate to the unit text")
	assert.Equal(t, rendition.Units[0].EvidenceUnitID, rendition.Units[4].EvidenceUnitID)
	assert.NotEqual(t, rendition.Units[0].EvidenceUnitID, rendition.Units[5].EvidenceUnitID)
	for index, unit := range rendition.Units {
		assert.Equal(t, index, unit.Order)
	}
}

func TestBuildRenditionKeepsProviderHeadingPath(t *testing.T) {
	t.Parallel()
	rendition := sectionRendition(t, sectionUnit(0, "# Inner\n\ntext", "Provider", "Path"))
	require.Len(t, rendition.Units, 1)
	assert.Equal(t, []string{"Provider", "Path"}, rendition.Units[0].HeadingPath)
}

func TestRenditionNavigationOneEntryPerEvidenceUnit(t *testing.T) {
	t.Parallel()
	rendition := sectionRendition(t, sectionUnit(0, "# A\n\none\n\n## B\n\ntwo"), sectionUnit(1, "plain"))
	require.Len(t, rendition.Units, 3)
	navigation, err := renditionNavigation(rendition)
	require.NoError(t, err)
	require.Len(t, navigation.Entries, 2)
	assert.Equal(t, rendition.Units[0].EvidenceUnitID, navigation.Entries[0].Key)
	assert.Equal(t, rendition.Units[2].EvidenceUnitID, navigation.Entries[1].Key)
}

func TestBuildRenditionHeadingPathCrossesUnits(t *testing.T) {
	t.Parallel()
	rendition := sectionRendition(t,
		sectionUnit(0, "# Guide\n\nintro"),
		sectionUnit(1, "## Setup\n\nsetup text\n\nstill setup"),
		sectionUnit(2, "continuation with no heading"),
		sectionUnit(3, "# Appendix\n\nextra"),
		sectionUnit(4, "tail"),
		sectionUnit(5, "provider text", "Provider"))
	var paths [][]string
	for _, unit := range rendition.Units {
		paths = append(paths, unit.HeadingPath)
	}
	assert.Equal(t, [][]string{{"Guide"}, {"Guide", "Setup"}, {"Guide", "Setup"}, {"Appendix"}, {"Appendix"}, {"Provider"}}, paths)
}

func TestRenditionNavigationLimitCountsEvidenceUnits(t *testing.T) {
	t.Parallel()
	// The first evidence unit is cut into four pieces; a limit of two entries
	// must still reach the second and third evidence units.
	rendition := sectionRendition(t,
		sectionUnit(0, "# A\n\none\n\n# B\n\ntwo\n\n# C\n\nthree\n\n# D\n\nfour"),
		sectionUnit(1, "second"), sectionUnit(2, "third"))
	require.Len(t, rendition.Units, 6)
	navigation, err := renditionNavigationLimit(rendition, 2)
	require.NoError(t, err)
	require.Len(t, navigation.Entries, 2)
	assert.False(t, navigation.Complete)
	assert.Equal(t, rendition.Units[4].EvidenceUnitID, navigation.Entries[1].Key)
	all, err := renditionNavigationLimit(rendition, 3)
	require.NoError(t, err)
	require.Len(t, all.Entries, 3)
	assert.True(t, all.Complete)
}

// TestRenditionUnitPathsMatchRetainedOutline checks that each heading-led unit
// carries the path the retained Markdown's own outline gives that heading, so
// search segments and the section outline agree across units.
func TestRenditionUnitPathsMatchRetainedOutline(t *testing.T) {
	t.Parallel()
	rendition := sectionRendition(t,
		sectionUnit(0, "# Guide\n\nintro\n\n## Setup\n\nsetup"),
		sectionUnit(1, "### Notes\n\nfirst"),
		sectionUnit(2, "carried on"),
		sectionUnit(3, "## Usage\n\nuse"))
	headings, err := ScanMarkdownHeadings(rendition.Markdown, NewMarkdownSectionParser(), MaxTextNavigationHeadings)
	require.NoError(t, err)
	inputs := make([]SectionHeading, len(headings))
	for i, heading := range headings {
		inputs[i] = heading.SectionHeading()
	}
	outline := AssignSectionAnchors(inputs)
	byTitle := map[string][]string{}
	for i, heading := range headings {
		byTitle[heading.TitleMarkdown] = outline[i].HeadingPath
	}
	checked := 0
	for _, unit := range rendition.Units {
		first, _, _ := strings.Cut(unit.Text, "\n")
		title := strings.TrimLeft(first, "# ")
		if want, ok := byTitle[title]; ok && strings.HasPrefix(first, "#") {
			assert.Equal(t, want, unit.HeadingPath, title)
			checked++
		}
	}
	assert.Equal(t, 4, checked)
	require.Len(t, rendition.Units, 5)
	assert.Equal(t, []string{"Guide", "Setup", "Notes"}, rendition.Units[2].HeadingPath)
	assert.Equal(t, rendition.Units[2].HeadingPath, rendition.Units[3].HeadingPath, "a headingless unit continues the open path")
	assert.Equal(t, []string{"Guide", "Usage"}, rendition.Units[4].HeadingPath)
}

func buildSectionRenditionCapped(t *testing.T, unitCap int, units ...SourceEvidenceUnitV1) RenditionV1 {
	t.Helper()
	evidence := normalizeRenditionEvidence(t, SourceEvidenceV1{
		ContractVersion: SourceEvidenceContractV1, Completeness: EvidenceComplete,
		Family: "text", UnitKind: EvidenceUnitSection, Units: units})
	policy, err := NewRenditionPolicy(testRenditionLimits(100_000))
	require.NoError(t, err)
	rendition, err := buildRenditionV1(evidence, policy, unitCap)
	require.NoError(t, err)
	return rendition
}

func TestBuildRenditionSplitKeepsRoomForLaterUnits(t *testing.T) {
	t.Parallel()
	units := []SourceEvidenceUnitV1{
		sectionUnit(0, "# A\n\none"),
		sectionUnit(1, "# B\n\ntwo\n\n# C\n\nthree\n\n# D\n\nfour"),
		sectionUnit(2, "after"), sectionUnit(3, "last")}
	// Four evidence units, cap 5: the second unit may become two pieces at most.
	// Cutting it into three would leave no slot for the two units after it.
	rendition := buildSectionRenditionCapped(t, 5, units...)
	require.LessOrEqual(t, len(rendition.Units), 5)
	for index, unit := range rendition.Units {
		require.Equal(t, index, unit.Order)
	}
	seen := map[string]bool{}
	for _, unit := range rendition.Units {
		seen[unit.EvidenceUnitID] = true
	}
	require.Len(t, seen, 4, "every evidence unit keeps at least one rendition unit")
	// With room, the same units are cut at every heading.
	require.Len(t, buildSectionRenditionCapped(t, 100, units...).Units, 6)
	// Cap exactly the unit count: nothing may be cut.
	require.Len(t, buildSectionRenditionCapped(t, 4, units...).Units, 4)
}

func TestBuildRenditionRejectedSplitAdvancesOpenHeadings(t *testing.T) {
	t.Parallel()
	units := []SourceEvidenceUnitV1{
		sectionUnit(0, "# Guide\n\nintro"),
		sectionUnit(1, "## Setup\n\nsetup\n\n## Usage\n\nuse\n\n## More\n\nmore"),
		sectionUnit(2, "continues")}
	// Unit 1 cannot be cut (3 pieces + 1 later slot > cap 3), so it stays whole
	// under the heading open before it, and the next unit continues under the
	// last heading inside the rejected unit, where its text really sits.
	rendition := buildSectionRenditionCapped(t, 3, units...)
	require.Len(t, rendition.Units, 3)
	require.Equal(t, []string{"Guide"}, rendition.Units[1].HeadingPath)
	require.Equal(t, []string{"Guide", "More"}, rendition.Units[2].HeadingPath)
}

func TestRenditionFrontMatterCountsEvidenceUnitsNotHeadingPieces(t *testing.T) {
	t.Parallel()
	rendition := sectionRendition(t, sectionUnit(0, "# A\n\none\n\n# B\n\ntwo"))
	require.Len(t, rendition.Units, 2, "one evidence unit is cut at its headings")
	_, frontmatter, err := EnvelopeRenditionV1(rendition, RenditionEnvelopeV1{
		BuildID: frontmatterHash("build"), SourceSHA256: frontmatterHash("source"),
		SourceFormat: "txt", SourceMediaType: "text/plain",
		RenditionRequestFingerprint: frontmatterHash("request"),
		EvidenceLexicalFingerprint:  frontmatterHash("lexical"),
		NormalizedEvidenceContract:  NormalizedEvidenceContractV1, UnitKind: EvidenceUnitSection,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, frontmatter.Document.UnitCount)
}
