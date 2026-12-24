package document

import (
	"bytes"
	"strconv"
	"strings"
	"sync"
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

func TestBuildRenditionRejectedSplitKeepsOpenHeadings(t *testing.T) {
	t.Parallel()
	units := []SourceEvidenceUnitV1{
		sectionUnit(0, "# Guide\n\nintro"),
		sectionUnit(1, "## Setup\n\nsetup\n\n## Usage\n\nuse\n\n## More\n\nmore"),
		sectionUnit(2, "continues")}
	// Unit 1 cannot be cut (3 pieces + 1 later slot > cap 3), so it stays whole
	// under the heading open before it, and the next unit continues that same
	// path rather than the last heading inside the rejected unit.
	rendition := buildSectionRenditionCapped(t, 3, units...)
	require.Len(t, rendition.Units, 3)
	require.Equal(t, []string{"Guide"}, rendition.Units[1].HeadingPath)
	require.Equal(t, []string{"Guide"}, rendition.Units[2].HeadingPath)
}

func TestBuildRenditionUnitLocatorsNameTheirSection(t *testing.T) {
	t.Parallel()
	rendition := sectionRendition(t,
		sectionUnit(0, "Preamble line\n\n# Guide\n\nIntro\n\n## Setup\n\nSetup text\n\n## Usage\n\nUse it\n\n# Appendix\n\nExtra"),
		sectionUnit(1, "carried on with no heading"))
	body := string(rendition.Markdown)
	var anchors, slugs []string
	for _, unit := range rendition.Units {
		anchors = append(anchors, unit.Locator.AnchorID)
		slugs = append(slugs, unit.Locator.HeadingSlug)
	}
	assert.Equal(t, []string{"", "guide", "guide/setup", "guide/usage", "appendix", "appendix"}, anchors)
	assert.Equal(t, []string{"", "", "setup", "usage", "", ""}, slugs)

	// Every section locator reproduces the outline entry the retained text
	// exposes: its own Markdown, hash and line span.
	headings, err := ScanMarkdownHeadings(rendition.Markdown, NewMarkdownSectionParser(), MaxTextNavigationHeadings)
	require.NoError(t, err)
	setup := rendition.Units[2].Locator
	runes := []rune(body)
	assert.Equal(t, SectionContentSHA256([]byte(string(runes[setup.RuneStart:setup.RuneEnd]))), setup.ContentSHA256)
	assert.Equal(t, "## Setup\nSetup text", strings.TrimSpace(string(runes[setup.RuneStart:setup.RuneEnd])))
	lines := strings.Split(body, "\n")
	assert.Equal(t, "## Setup", lines[setup.LineStart-1])
	assert.Equal(t, "Setup text", lines[setup.LineEnd-1])
	require.Len(t, headings, 4)

	guide := rendition.Units[1].Locator
	assert.Contains(t, string(runes[guide.RuneStart:guide.RuneEnd]), "Use it", "a parent section spans its subsections")
	assert.Equal(t, rendition.Units[4].Locator, rendition.Units[5].Locator, "a continuation unit shares its open section")
	assert.Equal(t, int64(0), rendition.Units[1].Locator.Start, "the evidence locator fields are untouched")
	assert.Equal(t, EvidenceLocatorSection, rendition.Units[1].Locator.Kind)
}

func TestBuildRenditionHeadinglessUnitsKeepPlainLocators(t *testing.T) {
	t.Parallel()
	page := func(order int, text string) SourceEvidenceUnitV1 {
		return SourceEvidenceUnitV1{Order: order, Text: text, Locator: SourceEvidenceLocatorV1{
			Kind: EvidenceLocatorPage, IndexOrigin: EvidenceIndexOriginOne, Start: int64(order + 1), End: int64(order + 1)}}
	}
	evidence := normalizeRenditionEvidence(t, SourceEvidenceV1{ContractVersion: SourceEvidenceContractV1,
		Completeness: EvidenceComplete, Family: "pdf", UnitKind: EvidenceUnitPage,
		Units: []SourceEvidenceUnitV1{page(0, "first page text"), page(1, "second page text")}})
	policy, err := NewRenditionPolicy(testRenditionLimits(100_000))
	require.NoError(t, err)
	rendition, err := BuildRenditionV1(evidence, policy)
	require.NoError(t, err)
	require.Len(t, rendition.Units, 2)
	for _, unit := range rendition.Units {
		// The retained-text outline cannot read back a page or line anchor, so
		// text outside every heading names no section.
		assert.Empty(t, unit.Locator.AnchorID)
		assert.Empty(t, unit.Locator.ContentSHA256)
		assert.Zero(t, unit.Locator.LineStart)
	}
	assert.Equal(t, int64(1), rendition.Units[0].Locator.Start, "the page locator is kept")

	plain := sectionRendition(t, sectionUnit(0, "one\n\ntwo"))
	assert.Empty(t, plain.Units[0].Locator.AnchorID)
}

func TestSectionLocatorsSkipUnitsThatSpanSiblingSections(t *testing.T) {
	t.Parallel()
	markdown := []byte("# A\n\none\n\n# B\n\ntwo\n")
	units := []NormalizedUnitV1{
		{Text: "# A\n\none\n\n# B\n\ntwo", Locator: EvidenceLocatorV1{Kind: EvidenceLocatorSection}},
		{Text: "# B\n\ntwo", Locator: EvidenceLocatorV1{Kind: EvidenceLocatorSection}},
	}
	annotateSectionLocators(units, []int{0, bytes.Index(markdown, []byte("# B"))}, markdown)
	assert.Empty(t, units[0].Locator.AnchorID, "one section cannot stand for a unit that holds two")
	assert.Equal(t, "b", units[1].Locator.AnchorID)
}

func TestSectionLocatorsDoNotChangeUnitIdentity(t *testing.T) {
	t.Parallel()
	rendition := sectionRendition(t, sectionUnit(0, "# A\n\none"))
	unit := rendition.Units[0]
	stripped := unit
	stripped.Locator = EvidenceLocatorV1{Kind: unit.Locator.Kind, IndexOrigin: unit.Locator.IndexOrigin,
		Start: unit.Locator.Start, End: unit.Locator.End, Name: unit.Locator.Name}
	stripped.refreshIdentity()
	assert.Equal(t, unit.ID, stripped.ID, "anchors derive from the Markdown, so they stay out of the unit identity")
}

func TestEnvelopeShiftsSectionRuneOffsetsPastTheFrontmatter(t *testing.T) {
	t.Parallel()
	rendition := sectionRendition(t, sectionUnit(0, "# A\n\none\n\n# B\n\ntwo"))
	hash := strings.Repeat("a", 64)
	enveloped, _, err := EnvelopeRenditionV1(rendition, RenditionEnvelopeV1{BuildID: hash, SourceSHA256: hash,
		SourceFormat: "md", SourceMediaType: "text/markdown", RenditionRequestFingerprint: hash,
		EvidenceLexicalFingerprint: hash, NormalizedEvidenceContract: NormalizedEvidenceContractV1, UnitKind: EvidenceUnitSection})
	require.NoError(t, err)
	retained := []rune(string(enveloped.Markdown))
	for _, unit := range enveloped.Units {
		locator := unit.Locator
		got := string(retained[locator.RuneStart:locator.RuneEnd])
		assert.Equal(t, SectionContentSHA256([]byte(got)), locator.ContentSHA256, locator.AnchorID)
		assert.True(t, strings.HasPrefix(got, "# "), got)
	}
	assert.Equal(t, rendition.Units[1].Locator.LineStart, enveloped.Units[1].Locator.LineStart, "lines count after the envelope")
	assert.Equal(t, rendition.Units[1].ID, enveloped.Units[1].ID)
	assert.NotEqual(t, rendition.Units[1].Locator.RuneStart, enveloped.Units[1].Locator.RuneStart)
	assert.Equal(t, 0, rendition.Units[0].Locator.RuneStart, "the caller's rendition is not modified")
}

// pieceRecords turns the rendition units cut from one evidence unit into what
// the catalog stores for them.
func pieceRecords(rendition RenditionV1, evidenceUnitID string) (pieces []RenditionPiece) {
	for _, unit := range rendition.Units {
		if unit.EvidenceUnitID == evidenceUnitID {
			pieces = append(pieces, RenditionPiece{EvidenceUnitID: unit.EvidenceUnitID, Order: unit.Order,
				HeadingPath: unit.HeadingPath, Locator: unit.Locator, Checksum: unit.Checksum})
		}
	}
	return pieces
}

func TestVerifiedUnitCutsTrustOnlyPiecesTheRenditionStored(t *testing.T) {
	t.Parallel()
	const guide = "Preamble line.\n\n# Guide\n\nIntro text.\n\n## Setup\n\nSetup text.\n\n## Usage\n\nUse it.\n"
	for _, test := range []struct {
		name     string
		raw      string
		unitCap  int
		maxUnit  int
		verified bool
	}{
		{name: "plain headings", raw: guide, unitCap: maxEvidenceUnits, verified: true},
		{name: "heading in a code block", raw: "# Guide\n\n```\n# not a heading\n```\n\n## Real\n\nBody.\n", unitCap: maxEvidenceUnits, verified: true},
		{name: "headings in a blockquote", raw: "# Guide\n\n> # Quoted heading\n> quoted body\n\n## Next\n\nAfter.\n", unitCap: maxEvidenceUnits},
		{name: "heading in raw html", raw: "# Guide\n\nIntro.\n\n<h2>Removed heading</h2>\n\nBody.\n\n## Kept\n\nKept body.\n", unitCap: maxEvidenceUnits},
		{name: "heading with inline html", raw: "# Guide\n\nIntro.\n\n## Setup <b>bold</b>\n\nSetup text.\n", unitCap: maxEvidenceUnits, verified: true},
		{name: "heading made only of removed html", raw: "# Guide\n\nIntro.\n\n## <script>x</script>\n\nBody.\n\n## Last\n\nEnd.\n", unitCap: maxEvidenceUnits},
		{name: "split limit keeps the unit whole", raw: guide, unitCap: 2, verified: true},
		{name: "document budget truncates the unit", raw: guide, unitCap: maxEvidenceUnits, maxUnit: 40},
		{name: "document budget keeps only the first section of two", raw: "# A\n\none\n\n# B\n\ntwo\n", unitCap: maxEvidenceUnits, maxUnit: 10},
	} {
		t.Run(test.name, func(t *testing.T) {
			evidence := normalizeRenditionEvidence(t, SourceEvidenceV1{ContractVersion: SourceEvidenceContractV1,
				Completeness: EvidenceComplete, Family: "text", UnitKind: EvidenceUnitSection,
				Units: []SourceEvidenceUnitV1{sectionUnit(0, test.raw), sectionUnit(1, "second unit")}})
			limits := testRenditionLimits(100_000)
			if test.maxUnit != 0 {
				limits.MaxUnitRunes = test.maxUnit
			}
			policy, err := NewRenditionPolicy(limits)
			require.NoError(t, err)
			rendition, err := buildRenditionV1(evidence, policy, test.unitCap)
			require.NoError(t, err)
			pieces := pieceRecords(rendition, evidence.Units[0].ID)
			cuts := VerifiedUnitCuts(evidence.Units[0].Text, pieces)
			assert.Equal(t, test.verified, cuts != nil, "verified")
			if cuts == nil {
				return
			}
			// A verified cut puts piece i of the raw text where stored piece i
			// is: the raw piece opens with the heading the stored piece names.
			require.Len(t, cuts, len(pieces))
			raw := []rune(evidence.Units[0].Text)
			for i, piece := range pieces {
				headings, scanErr := ScanMarkdownHeadings([]byte(string(raw[cuts[i].RuneStart:cuts[i].RuneEnd])), NewMarkdownSectionParser(), MaxTextNavigationHeadings)
				require.NoError(t, scanErr)
				if len(headings) == 0 || len(piece.HeadingPath) == 0 {
					continue
				}
				assert.Equal(t, piece.HeadingPath[len(piece.HeadingPath)-1], headings[0].PlainTitle, "piece %d", i)
			}
			assert.Zero(t, cuts[0].RuneStart)
			assert.Equal(t, len(raw), cuts[len(cuts)-1].RuneEnd)
		})
	}
}

func TestPieceOfChunkNamesNoPieceForAnEvenStraddle(t *testing.T) {
	t.Parallel()
	cuts := []UnitCut{{RuneStart: 0, RuneEnd: 10}, {RuneStart: 10, RuneEnd: 20}}
	assert.Equal(t, 0, PieceOfChunk(cuts, 2, 8))
	assert.Equal(t, 1, PieceOfChunk(cuts, 8, 19), "most of the chunk is in the second piece")
	assert.Equal(t, -1, PieceOfChunk(cuts, 5, 15), "an even straddle names no piece")
	assert.Equal(t, -1, PieceOfChunk(cuts, 30, 40))
	assert.Equal(t, -1, PieceOfChunk(cuts, 3, 3))
}

// Rune offsets count characters, not bytes, however many multibyte characters
// precede a heading.
func TestUnitCutsCountRunesAcrossMultibyteText(t *testing.T) {
	t.Parallel()
	const text = "intro é界🙂\n\n# One é\n\nbody 界\n\n# Two 🙂\n\nend\n"
	cuts := runeCuts(text, []int{0, strings.Index(text, "# One"), strings.Index(text, "# Two")})
	require.Len(t, cuts, 3)
	runes := []rune(text)
	for i, opening := range []string{"intro", "# One", "# Two"} {
		cut := cuts[i]
		before, _, found := strings.Cut(text, opening)
		require.True(t, found, opening)
		wantStart := len([]rune(before))
		assert.Equal(t, wantStart, cut.RuneStart, "piece %d starts", i)
		wantEnd := len(runes)
		if i+1 < len(cuts) {
			wantEnd = cuts[i+1].RuneStart
		}
		assert.Equal(t, wantEnd, cut.RuneEnd, "piece %d ends where the next begins", i)
	}
}

func BenchmarkUnitCutsManySections(b *testing.B) {
	var text strings.Builder
	for section := range 400 {
		text.WriteString("# Section " + strconv.Itoa(section) + " é\n\n" + strings.Repeat("body 界 words ", 40) + "\n\n")
	}
	raw := text.String()
	b.ResetTimer()
	for range b.N {
		starts := make([]int, 0, 400)
		for offset := 0; offset < len(raw); offset += len(raw) / 400 {
			starts = append(starts, offset)
		}
		_ = runeCuts(raw, starts)
	}
}

// A unit longer than the sanitizer's byte bound is stored from its first bytes
// only, yet its embeddings cover the whole text. Chunks past the bound sit in
// text no stored piece holds, so no piece may claim them.
func TestVerifiedUnitCutsRefuseUnitsTheByteBoundTruncated(t *testing.T) {
	t.Parallel()
	const limit = renditionMaxSourceUnitBytes
	pad := func(prefix, suffix string, total int) string {
		return prefix + strings.Repeat("filler words\n", (total-len(prefix)-len(suffix))/13) +
			strings.Repeat("x", (total-len(prefix)-len(suffix))%13) + suffix
	}
	for _, test := range []struct {
		name     string
		raw      string
		pieces   int
		verified bool
	}{
		{name: "single piece, hidden later heading", raw: pad("# A\n\n", "\n\n# B\n\nhidden words\n", limit+500), pieces: 1},
		{name: "single piece at the bound", raw: pad("# A\n\n", "\n", limit), pieces: 1, verified: true},
		{name: "several pieces, unrendered tail", raw: pad("# A\n\none\n\n# B\n\ntwo\n\n", "\n\ntail words\n", limit+500), pieces: 2},
		{name: "several pieces at the bound", raw: pad("# A\n\none\n\n# B\n\ntwo\n\n", "\n", limit), pieces: 2, verified: true},
		{name: "several pieces one byte over", raw: pad("# A\n\none\n\n# B\n\ntwo\n\n", "\n", limit+1), pieces: 2},
		{name: "multibyte text at the bound", raw: pad("# A\n\n界界界\n\n", "\n", limit-3) + "界", pieces: 1, verified: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			evidencePolicy, err := NewEvidencePolicy(64 << 20)
			require.NoError(t, err)
			evidence, err := NormalizeEvidenceV1(SourceEvidenceV1{ContractVersion: SourceEvidenceContractV1,
				Completeness: EvidenceComplete, Family: "text", UnitKind: EvidenceUnitSection,
				Units: []SourceEvidenceUnitV1{sectionUnit(0, test.raw)}}, evidencePolicy)
			require.NoError(t, err)
			policy, err := NewRenditionPolicy(RenditionLimits{MaxDocumentChars: 64 << 20, MaxUnitRunes: 64 << 20, MaxSegmentRunes: 4_000})
			require.NoError(t, err)
			rendition, err := BuildRenditionV1(evidence, policy)
			require.NoError(t, err)
			pieces := pieceRecords(rendition, evidence.Units[0].ID)
			require.Len(t, pieces, test.pieces)
			cuts := VerifiedUnitCuts(evidence.Units[0].Text, pieces)
			assert.Equal(t, test.verified, cuts != nil, "verified")
			if cuts != nil {
				assert.Equal(t, len([]rune(evidence.Units[0].Text)), cuts[len(cuts)-1].RuneEnd, "an untruncated unit is cut to its end")
			}
		})
	}
}

// A chunk is placed only when the raw text, cut at its own headings and
// sanitized piece by piece, reproduces every stored piece. Whatever the
// sanitizer drops, promotes or rewrites in a way that moves a heading changes a
// piece count or a piece's text, so the unit places nothing. Units that cannot
// be proven lose their locator; none is given a wrong one.
func TestVerifiedUnitCutsPlaceOnlyWhatRawCutsReproduce(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name     string
		raw      string
		verified bool
	}{
		// Refused: the raw headings and the stored pieces disagree.
		{name: "second heading dropped as html", raw: "# Guide\n\nBody.\n\n<h2>Two</h2>\n\nMore body.\n"},
		{name: "quoted heading promoted between real ones", raw: "# A\n\nintro\n\n> # B\n> quoted body\n\n# C\n\nlast\n"},
		{name: "quoted heading masks a heading in a removed form",
			raw: "# A\n\nintro\n\n> # B\n> quoted body\n\n<form>\n\n# B\n\nform body\n\n</form>\n"},
		{name: "heading level differs after sanitizing",
			raw: "# A\n\nintro\n\n> ## B\n> quoted body\n\n## B\n\nreal body\n"},
		{name: "html heading between real ones", raw: "# A\n\none.\n\n<h2>B</h2>\n\ntwo.\n\n# C\n\nthree.\n"},
		{name: "preamble comment moves the first cut", raw: "<!-- note -->\n\n# Guide\n\nBody words.\n\n# Next\n\nMore.\n"},
		{name: "cross-section reference link", raw: "# A\n\nSee [the b section][b].\n\n# B\n\nbody.\n\n[b]: https://example.com/b\n"},
		// Verified: every raw piece reproduces its stored piece.
		{name: "stripped text stays in its own section",
			raw: "# A\n\nintro\n\n# <button>B</button>\n\n<form>hidden words</form>\n\n> # B\n> quoted body\n\n# C\n\nlast\n", verified: true},
		{name: "duplicate heading titles", raw: "# Notes\n\none.\n\n# Notes\n\ntwo.\n\n# Notes\n\nthree.\n", verified: true},
		{name: "emphasis in headings", raw: "# The _Guide_\n\nBody.\n\n## Using *both* kinds\n\nMore.\n", verified: true},
		{name: "entities in headings", raw: "# Fish &amp; Chips &copy; 2026\n\nBody.\n\n## Less &lt; More\n\nMore.\n", verified: true},
		{name: "autolink in a heading", raw: "# See <https://example.com/docs>\n\nBody.\n\n## Mail <someone@example.com>\n\nMore.\n", verified: true},
		{name: "nested url parentheses in a heading", raw: "# [Func](https://example.com/a_(b)_(c)) docs\n\nBody.\n\n## Next [x](https://example.com/p(q))\n\nMore.\n", verified: true},
		{name: "setext and atx mixed with a preamble", raw: "Lead words.\n\nTitle\n=====\n\nBody.\n\n### Deep *one*\n\nEnd.\n", verified: true},
		{name: "headingless unit", raw: "Plain words.\n\nMore plain words.\n", verified: true},
		{name: "single section", raw: "# Guide\n\nBody words, with punctuation.\n", verified: true},
		{name: "lone html heading is the whole unit", raw: "<h1>Guide</h1>\n\nBody words.\n", verified: true},
		{name: "several sections", raw: "# A\n\none.\n\n## B\n\ntwo.\n\n## C\n\nthree.\n", verified: true},
		{name: "preamble then sections", raw: "Preamble words.\n\n# A\n\none.\n\n# B\n\ntwo.\n", verified: true},
		{name: "list, code and inline link", raw: "# A\n\n- one\n- two\n\n```go\nx := 1 // # not a heading\n```\n\n[docs](https://example.com/page)\n\n## B\n\nText with *emphasis* and `code`.\n", verified: true},
		{name: "inline reference link defined in its own section", raw: "# A\n\nSee [docs][d] and [d].\n\n[d]: https://example.com/d\n\n# B\n\nbody.\n", verified: true},
		{name: "setext headings", raw: "A title\n=======\n\nBody.\n\nSub title\n---------\n\nMore.\n", verified: true},
		{name: "table", raw: "# A\n\n| a | b |\n| - | - |\n| 1 | 2 |\n\n# B\n\nafter.\n", verified: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			evidence := normalizeRenditionEvidence(t, SourceEvidenceV1{ContractVersion: SourceEvidenceContractV1,
				Completeness: EvidenceComplete, Family: "text", UnitKind: EvidenceUnitSection,
				Units: []SourceEvidenceUnitV1{sectionUnit(0, test.raw)}})
			policy, err := NewRenditionPolicy(testRenditionLimits(100_000))
			require.NoError(t, err)
			rendition, err := BuildRenditionV1(evidence, policy)
			require.NoError(t, err)
			pieces := pieceRecords(rendition, evidence.Units[0].ID)
			cuts := VerifiedUnitCuts(evidence.Units[0].Text, pieces)
			assert.Equal(t, test.verified, cuts != nil, "verified")
			if cuts != nil {
				// A placed unit cuts the raw text where each stored piece begins.
				assert.Len(t, cuts, len(pieces))
				assert.Zero(t, cuts[0].RuneStart)
				assert.Equal(t, len([]rune(evidence.Units[0].Text)), cuts[len(cuts)-1].RuneEnd)
			}
		})
	}
}

func BenchmarkVerifiedUnitCuts(b *testing.B) {
	for _, sections := range []int{3, 100, 400, 1500} {
		var text strings.Builder
		for section := range sections {
			text.WriteString("# Section " + strconv.Itoa(section) + "\n\n" + strings.Repeat("body words and more body words. ", 30) + "\n\n")
		}
		evidencePolicy, err := NewEvidencePolicy(64 << 20)
		require.NoError(b, err)
		evidence, err := NormalizeEvidenceV1(SourceEvidenceV1{ContractVersion: SourceEvidenceContractV1,
			Completeness: EvidenceComplete, Family: "text", UnitKind: EvidenceUnitSection,
			Units: []SourceEvidenceUnitV1{sectionUnit(0, text.String())}}, evidencePolicy)
		require.NoError(b, err)
		policy, err := NewRenditionPolicy(RenditionLimits{MaxDocumentChars: 64 << 20, MaxUnitRunes: 64 << 20, MaxSegmentRunes: 4_000})
		require.NoError(b, err)
		rendition, err := BuildRenditionV1(evidence, policy)
		require.NoError(b, err)
		pieces := pieceRecords(rendition, evidence.Units[0].ID)
		b.Run(strconv.Itoa(sections)+" sections", func(b *testing.B) {
			for range b.N {
				if VerifiedUnitCuts(evidence.Units[0].Text, pieces) == nil {
					b.Fatal("a valid unit must verify")
				}
			}
		})
	}
}

// A unit with more headings than can be navigated is stored whole, so a
// several-piece claim about it is refused rather than read as "no headings".
func TestVerifiedUnitCutsRefuseSeveralPiecesOfAnUnnavigableUnit(t *testing.T) {
	t.Parallel()
	text := strings.Repeat("# H\n\nbody.\n\n", MaxTextNavigationHeadings+1)
	evidencePolicy, err := NewEvidencePolicy(64 << 20)
	require.NoError(t, err)
	evidence, err := NormalizeEvidenceV1(SourceEvidenceV1{ContractVersion: SourceEvidenceContractV1,
		Completeness: EvidenceComplete, Family: "text", UnitKind: EvidenceUnitSection,
		Units: []SourceEvidenceUnitV1{sectionUnit(0, text)}}, evidencePolicy)
	require.NoError(t, err)
	policy, err := NewRenditionPolicy(RenditionLimits{MaxDocumentChars: 64 << 20, MaxUnitRunes: 64 << 20, MaxSegmentRunes: 4_000})
	require.NoError(t, err)
	rendition, err := BuildRenditionV1(evidence, policy)
	require.NoError(t, err)
	pieces := pieceRecords(rendition, evidence.Units[0].ID)
	require.Len(t, pieces, 1, "a unit too large to navigate stays whole")
	assert.NotNil(t, VerifiedUnitCuts(evidence.Units[0].Text, pieces), "the whole unit is the one piece")
	assert.Nil(t, VerifiedUnitCuts(evidence.Units[0].Text, append(pieces, pieces[0])), "two pieces cannot be cut from it")
}

// Verifying units keeps no shared parser state, so concurrent searches may
// verify the same unit at once.
func TestVerifiedUnitCutsAreSafeToCallConcurrently(t *testing.T) {
	t.Parallel()
	evidence := normalizeRenditionEvidence(t, SourceEvidenceV1{ContractVersion: SourceEvidenceContractV1,
		Completeness: EvidenceComplete, Family: "text", UnitKind: EvidenceUnitSection,
		Units: []SourceEvidenceUnitV1{sectionUnit(0, "# A\n\none *two*.\n\n## B\n\nthree.\n")}})
	policy, err := NewRenditionPolicy(testRenditionLimits(100_000))
	require.NoError(t, err)
	rendition, err := BuildRenditionV1(evidence, policy)
	require.NoError(t, err)
	pieces := pieceRecords(rendition, evidence.Units[0].ID)
	want := VerifiedUnitCuts(evidence.Units[0].Text, pieces)
	require.NotNil(t, want)
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			for range 20 {
				assert.Equal(t, want, VerifiedUnitCuts(evidence.Units[0].Text, pieces))
			}
		})
	}
	group.Wait()
}

func TestBuildRenditionCutsLongUnheadedTextIntoParts(t *testing.T) {
	t.Parallel()
	var text strings.Builder
	for i := range 800 {
		text.WriteString("Paragraph " + strconv.Itoa(i) + " of an unheaded synthetic record with filler words.\n\n")
	}
	rendition := sectionRendition(t, sectionUnit(0, text.String()), sectionUnit(1, "A second short unit."))
	require.Greater(t, len(rendition.Units), 3)
	var joined strings.Builder
	for i, unit := range rendition.Units[:len(rendition.Units)-1] {
		assert.Equal(t, "part-"+strconv.Itoa(i+1), unit.Locator.AnchorID)
		assert.Equal(t, rendition.Units[0].EvidenceUnitID, unit.EvidenceUnitID)
		assert.NotEmpty(t, unit.Locator.ContentSHA256)
		assert.LessOrEqual(t, len(unit.Text), MaxUnheadedPartBytes)
		joined.WriteString(unit.Text)
	}
	assert.Equal(t, strings.TrimRight(string(rendition.Markdown[:joined.Len()]), "\n"), strings.TrimRight(joined.String(), "\n"), "the parts hold the unit's text in order")
	last := rendition.Units[len(rendition.Units)-1]
	assert.Equal(t, `A second short unit\.`, last.Text)
	for _, unit := range rendition.Units {
		assert.Positive(t, countSegments(rendition, unit.ID), "each part has its own lexical segments")
	}
}

func countSegments(rendition RenditionV1, unitID string) int {
	count := 0
	for _, segment := range rendition.LexicalSegments {
		if segment.UnitID == unitID {
			count++
		}
	}
	return count
}

func TestBuildRenditionKeepsHeadedAndShortTextUncut(t *testing.T) {
	t.Parallel()
	var text strings.Builder
	for range 400 {
		text.WriteString("An unheaded paragraph of synthetic filler words.\n\n")
	}
	headed := sectionRendition(t, sectionUnit(0, "# Title\n\n"+text.String()))
	assert.Len(t, headed.Units, 1, "a heading keeps the unit whole")
	short := sectionRendition(t, sectionUnit(0, "one short paragraph"))
	assert.Len(t, short.Units, 1)
	assert.Empty(t, short.Units[0].Locator.AnchorID)
}
