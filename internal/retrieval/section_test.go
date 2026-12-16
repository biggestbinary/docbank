package retrieval

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/internal/store"
)

func sectionLocator(anchor string) document.EvidenceLocatorV1 {
	return document.EvidenceLocatorV1{Kind: document.EvidenceLocatorSection, IndexOrigin: document.EvidenceIndexOriginNone,
		AnchorID: anchor, ContentSHA256: strings.Repeat("c", 64), LineStart: 3, LineEnd: 9, RuneStart: 20, RuneEnd: 180}
}

func sectionHit(anchor string, score float64) store.ExplainedLexicalCandidate {
	return store.ExplainedLexicalCandidate{Node: store.Node{ID: 8, CurrentVersionID: "version-semantic", Name: "semantic.pdf"},
		Path: "/semantic.pdf", Match: store.SearchMatchContent, EvidenceKind: "rendition_segment",
		BuildID: "build", SegmentID: "segment-" + anchor, Excerpt: anchor, Score: new(score),
		Locator: sectionLocator(anchor), HeadingPath: strings.Split(anchor, "/")}
}

func TestSearcherAttachesTheBestSectionLocatorToDocumentResults(t *testing.T) {
	t.Parallel()
	searcher, backend, _, _ := retrievalSearcherFixture(t, true, 1)
	backend.lexical = []store.ExplainedLexicalCandidate{sectionHit("guide/setup", 3),
		{Node: store.Node{ID: 5, CurrentVersionID: "version-name", Name: "name.pdf"}, Path: "/name.pdf",
			Match: store.SearchMatchName, EvidenceKind: "node_name", Excerpt: "name.pdf"}}
	report, err := searcher.Search(t.Context(), Query{Text: "query", Mode: ModeLexical, Limit: 5})
	require.NoError(t, err)
	require.Len(t, report.Results, 2)
	locator := report.Results[0].Locator
	require.NotNil(t, locator)
	assert.Equal(t, &Locator{AnchorID: "guide/setup", HeadingPath: []string{"guide", "setup"},
		ContentSHA256: strings.Repeat("c", 64), LineStart: 3, LineEnd: 9, RuneStart: 20, RuneEnd: 180}, locator)
	assert.Empty(t, report.Results[0].Document.AnchorID, "document granularity keeps the document identity")
	assert.Nil(t, report.Results[1].Locator, "a filename match names no section")
}

func TestSearcherSectionGranularityRanksSectionsOfOneDocumentApart(t *testing.T) {
	t.Parallel()
	searcher, backend, _, _ := retrievalSearcherFixture(t, true, 1)
	backend.lexical = []store.ExplainedLexicalCandidate{sectionHit("guide/usage", 5), sectionHit("guide/setup", 3)}
	report, err := searcher.Search(t.Context(), Query{Text: "query", Mode: ModeLexical, Limit: 5,
		Granularity: GranularitySection})
	require.NoError(t, err)
	assert.True(t, backend.perSection, "granularity alone asks the backend for per-section evidence")
	require.Len(t, report.Results, 2)
	assert.Equal(t, "guide/usage", report.Results[0].Document.AnchorID)
	assert.Equal(t, "guide/setup", report.Results[1].Document.AnchorID)
	assert.Equal(t, "guide/usage", report.Results[0].Locator.AnchorID)
	assert.Equal(t, report.Results[0].Document.NodeID, report.Results[1].Document.NodeID)
}

func TestSearcherHybridSectionFusesLanesByAnchor(t *testing.T) {
	t.Parallel()
	searcher, backend, _, descriptor := retrievalSearcherFixture(t, true, 1)
	backend.lexical = []store.ExplainedLexicalCandidate{sectionHit("guide/usage", 5), sectionHit("guide/setup", 3)}
	query := Query{Text: "query", Mode: ModeHybrid, Limit: 5, Granularity: GranularitySection,
		ProcessingProfileFingerprint: strings.Repeat("a", 64), BindingID: "required",
		Authorization: retrievalAuthorization(descriptor)}
	report, err := searcher.Search(t.Context(), query)
	require.NoError(t, err)
	require.Len(t, report.Results, 3, "the semantic hit has no section, so it stays a result of its own")
	byAnchor := map[string]Result{}
	for _, result := range report.Results {
		byAnchor[result.Document.AnchorID] = result
	}
	require.Contains(t, byAnchor, "guide/usage")
	require.Contains(t, byAnchor, "guide/setup")
	require.Contains(t, byAnchor, "")
	assert.NotNil(t, byAnchor["guide/usage"].LexicalScore)
	assert.Nil(t, byAnchor["guide/usage"].SemanticScore)
	assert.NotNil(t, byAnchor[""].SemanticScore)
	assert.Nil(t, byAnchor[""].Locator)
}

func TestFuseReciprocalRankKeepsSectionsApart(t *testing.T) {
	t.Parallel()
	doc := DocumentIdentity{VaultID: "vault", NodeID: 7, ContentVersionID: "version-a"}
	usage, setup := doc, doc
	usage.AnchorID, setup.AnchorID = "guide/usage", "guide/setup"
	usageLocator, setupLocator := &Locator{AnchorID: "guide/usage"}, &Locator{AnchorID: "guide/setup"}
	results, _, err := FuseReciprocalRank([]Candidate{
		{Document: usage, Lane: LaneLexical, Rank: 1, Locator: usageLocator},
		{Document: setup, Lane: LaneLexical, Rank: 2, Locator: setupLocator},
	}, []Candidate{
		{Document: setup, Lane: LaneSemantic, Rank: 1, VectorSpaceID: "space", Locator: setupLocator},
	}, 5)
	require.NoError(t, err)
	require.Len(t, results, 2)
	assert.Equal(t, "guide/setup", results[0].Document.AnchorID, "both lanes agree on the setup section")
	assert.Equal(t, 1, results[0].SemanticRank)
	assert.Equal(t, 2, results[0].LexicalRank)
	assert.Equal(t, "guide/usage", results[1].Locator.AnchorID)

	whole, _, err := FuseReciprocalRank([]Candidate{
		{Document: doc, Lane: LaneLexical, Rank: 1, Locator: usageLocator},
		{Document: doc, Lane: LaneLexical, Rank: 2, Locator: setupLocator},
	}, nil, 5)
	require.NoError(t, err)
	require.Len(t, whole, 1, "document identities still collapse")
	assert.Equal(t, "guide/usage", whole[0].Locator.AnchorID, "the best-ranked hit supplies the locator")
}

func TestSearcherRejectsAnUnknownGranularity(t *testing.T) {
	t.Parallel()
	searcher, _, _, _ := retrievalSearcherFixture(t, true, 1)
	_, err := searcher.Search(t.Context(), Query{Text: "query", Mode: ModeLexical, Granularity: "paragraph"})
	require.ErrorIs(t, err, ErrInvalidSearchRequest)
	require.NoError(t, ValidateGranularity(""))
	require.NoError(t, ValidateGranularity(GranularitySection))
}

// builtUnits renders raw evidence text through the real rendition builder and
// returns the units the catalog would store for it.
func builtUnits(t *testing.T, units ...string) ([]store.RenditionUnitRecord, []document.NormalizedEvidenceUnitV1) {
	t.Helper()
	source := document.SourceEvidenceV1{ContractVersion: document.SourceEvidenceContractV1,
		Completeness: document.EvidenceComplete, Family: "text", UnitKind: document.EvidenceUnitSection}
	for order, text := range units {
		source.Units = append(source.Units, document.SourceEvidenceUnitV1{Order: order, Text: text,
			Locator: document.SourceEvidenceLocatorV1{Kind: document.EvidenceLocatorSection, IndexOrigin: document.EvidenceIndexOriginNone}})
	}
	evidencePolicy, err := document.NewEvidencePolicy(100_000)
	require.NoError(t, err)
	evidence, err := document.NormalizeEvidenceV1(source, evidencePolicy)
	require.NoError(t, err)
	policy, err := document.NewRenditionPolicy(document.RenditionLimits{MaxDocumentChars: 100_000, MaxUnitRunes: 1_000_000, MaxSegmentRunes: 4_000})
	require.NoError(t, err)
	rendition, err := document.BuildRenditionV1(evidence, policy)
	require.NoError(t, err)
	records := make([]store.RenditionUnitRecord, len(rendition.Units))
	for i, unit := range rendition.Units {
		records[i] = store.RenditionUnitRecord{ID: unit.ID, EvidenceUnitID: unit.EvidenceUnitID, Order: unit.Order,
			Checksum: unit.Checksum, HeadingPath: unit.HeadingPath, Locator: unit.Locator}
	}
	return records, evidence.Units
}

func runeRange(text, substring string) (int, int) {
	start := strings.Index(text, substring)
	return len([]rune(text[:start])), len([]rune(text[:start+len(substring)]))
}

func TestMediaEvidenceInputLocatesChunksThroughTheStoredPieces(t *testing.T) {
	t.Parallel()
	const guide = "Preamble words.\n\n# Guide\n\nIntro text.\n\n## Setup\n\nSetup body.\n\n## Usage\n\nUsage body.\n"
	records, evidence := builtUnits(t, guide, "# Other\n\nOther body.\n")
	require.Len(t, records, 5)
	locate := func(unit int, substring string) *Locator {
		start, end := runeRange(evidence[unit].Text, substring)
		return mediaEvidenceInput{evidenceUnitID: evidence[unit].ID, rawText: evidence[unit].Text, runeStart: start, runeEnd: end}.locate(records)
	}
	for substring, want := range map[string]string{"Setup body.": "guide/setup", "Usage body.": "guide/usage", "Intro text.": "guide"} {
		got := locate(0, substring)
		require.NotNil(t, got, substring)
		assert.Equal(t, want, got.AnchorID, substring)
	}
	assert.Nil(t, locate(0, "Preamble words."), "text before the first heading names no section")
	assert.Equal(t, "other", locate(1, "Other body.").AnchorID, "a unit kept whole holds every chunk")
	assert.Equal(t, "guide/usage", locate(0, "Setup body.\n\n## Usage\n\nUsage body.").AnchorID,
		"a chunk that straddles two pieces takes the one holding most of it")
	boundary, _ := runeRange(evidence[0].Text, "## Setup")
	assert.Nil(t, mediaEvidenceInput{evidenceUnitID: evidence[0].ID, rawText: evidence[0].Text,
		runeStart: boundary - 5, runeEnd: boundary + 5}.locate(records), "a chunk that no piece mostly holds names none")
	assert.Nil(t, mediaEvidenceInput{evidenceUnitID: "missing", rawText: guide}.locate(records))
}

// A sanitizer or limit can make the stored pieces differ from the raw text's
// headings. Whenever the two cannot be proven the same, the chunk names nothing.
func TestMediaEvidenceInputNamesNoSectionWhenPiecesDoNotMatchTheRawText(t *testing.T) {
	t.Parallel()
	for name, raw := range map[string]string{
		"heading inside a blockquote": "# Guide\n\n> # Quoted heading\n> quoted words\n\n## Next\n\nAfter text.\n",
		"heading removed as raw html": "# Guide\n\nIntro.\n\n<h2>Removed heading</h2>\n\nBody.\n\n## Kept\n\nKept body.\n",
		"heading made only of html":   "# Guide\n\nIntro.\n\n## <script>x</script>\n\nBody.\n\n## Last\n\nEnd.\n",
	} {
		t.Run(name, func(t *testing.T) {
			records, evidence := builtUnits(t, raw)
			total := len([]rune(evidence[0].Text))
			for start := 0; start < total; start += 10 {
				got := mediaEvidenceInput{evidenceUnitID: evidence[0].ID, rawText: evidence[0].Text,
					runeStart: start, runeEnd: min(start+10, total)}.locate(records)
				if len(records) > 1 {
					assert.Nil(t, got, "range %d names a section the stored pieces do not prove", start)
				}
			}
		})
	}
	t.Run("split limit keeps one stored piece", func(t *testing.T) {
		source := document.SourceEvidenceV1{ContractVersion: document.SourceEvidenceContractV1,
			Completeness: document.EvidenceComplete, Family: "text", UnitKind: document.EvidenceUnitSection,
			Units: []document.SourceEvidenceUnitV1{{Order: 0, Text: "# A\n\none\n\n# B\n\ntwo\n", Locator: document.SourceEvidenceLocatorV1{
				Kind: document.EvidenceLocatorSection, IndexOrigin: document.EvidenceIndexOriginNone}}}}
		policy, err := document.NewEvidencePolicy(100_000)
		require.NoError(t, err)
		evidence, err := document.NormalizeEvidenceV1(source, policy)
		require.NoError(t, err)
		// One stored unit for the whole evidence unit, as when the split limit is reached.
		records := []store.RenditionUnitRecord{{EvidenceUnitID: evidence.Units[0].ID, Locator: sectionLocator("a"), HeadingPath: []string{"A"}}}
		got := mediaEvidenceInput{evidenceUnitID: evidence.Units[0].ID, rawText: evidence.Units[0].Text, runeStart: 0, runeEnd: 3}.locate(records)
		require.NotNil(t, got)
		assert.Equal(t, "a", got.AnchorID, "the whole unit is the one stored section")
	})
}

func TestSearcherSemanticSectionsKeepTheBestChunkAcrossPages(t *testing.T) {
	t.Parallel()
	searcher, backend, _, descriptor := retrievalSearcherFixture(t, true, 1)
	artifacts := store.SearchMediaEvidence{BuildID: "build", GenerationBlobHash: "generation",
		GenerationEncodedSize: 100, GenerationChecksum: "checksum", EvidenceFingerprint: "evidence",
		EvidenceEncodedSize: 100, InputCount: 4}
	chunk := func(node int64, inputID string) store.SemanticSearchCandidate {
		candidate := backend.semantic[0]
		candidate.NodeID, candidate.ContentVersionID, candidate.Path = node, "version-"+strconv.FormatInt(node, 10), "/n"+strconv.FormatInt(node, 10)+".md"
		candidate.InputKind, candidate.InputID, candidate.MediaEvidence = document.EmbeddingInputRenditionChunk, inputID, artifacts
		candidate.Score = 100 - float64(len(inputID))
		return candidate
	}
	best, worse, usage, other := chunk(8, "c1"), chunk(8, "c22"), chunk(8, "c333"), chunk(9, "c4444")
	backend.semantic = []store.SemanticSearchCandidate{best, worse, usage, other}
	input := func(unit string) mediaEvidenceInput {
		return mediaEvidenceInput{excerpt: unit, evidenceUnitID: unit, runeStart: 0, runeEnd: 10}
	}
	searcher.mediaEvidence = &MediaEvidenceResolver{blobs: missingMediaBlobs{}, cache: map[store.SearchMediaEvidence]map[string]mediaEvidenceInput{
		artifacts: {"c1": input("setup"), "c22": input("setup"), "c333": input("usage"), "c4444": input("setup")},
	}}
	backend.units = []store.RenditionUnitRecord{
		{EvidenceUnitID: "setup", Locator: sectionLocator("guide/setup"), HeadingPath: []string{"guide", "setup"}},
		{EvidenceUnitID: "usage", Locator: sectionLocator("guide/usage"), HeadingPath: []string{"guide", "usage"}},
	}
	backend.semanticPages = []store.SemanticSearchResolution{
		{Candidates: []store.SemanticSearchCandidate{best, worse}, Truncated: true, NextNeighbor: 1},
		{Candidates: []store.SemanticSearchCandidate{usage, other}},
	}
	report, err := searcher.Search(t.Context(), Query{Text: "query", Mode: ModeSemantic, Limit: 3, VectorLimit: 3,
		Granularity:                  GranularitySection,
		ProcessingProfileFingerprint: strings.Repeat("a", 64), BindingID: "required",
		Authorization: retrievalAuthorization(descriptor)})
	require.NoError(t, err)
	require.Len(t, report.Results, 3)
	assert.Equal(t, "guide/setup", report.Results[0].Document.AnchorID)
	assert.Equal(t, int64(8), report.Results[0].Document.NodeID)
	assert.Equal(t, best.InputID, report.Results[0].Evidence[0].InputID, "a section keeps its best chunk")
	assert.Equal(t, "guide/usage", report.Results[1].Document.AnchorID, "another section of the same document ranks apart")
	assert.Equal(t, int64(9), report.Results[2].Document.NodeID)
	assert.Equal(t, "guide/setup", report.Results[2].Locator.AnchorID, "sections of different documents never merge")
	require.Empty(t, backend.semanticPages)
}

func TestSearcherRevalidationDoesNotReviveAStaleSiblingSection(t *testing.T) {
	t.Parallel()
	searcher, backend, _, descriptor := retrievalSearcherFixture(t, true, 1)
	backend.semantic = nil
	backend.lexical = []store.ExplainedLexicalCandidate{sectionHit("guide/usage", 5), sectionHit("guide/setup", 3), sectionHit("guide/notes", 1)}
	query := Query{Text: "query", Mode: ModeHybrid, Limit: 5, Granularity: GranularitySection,
		ProcessingProfileFingerprint: strings.Repeat("a", 64), BindingID: "required", Authorization: retrievalAuthorization(descriptor)}
	// The backend vouches for the first and third sections of the shared
	// document and rejects the middle one (its evidence went stale).
	backend.survivors = func(requested []store.SearchCandidateIdentity) []store.RevalidatedSearchCandidate {
		require.Len(t, requested, 3)
		var kept []store.RevalidatedSearchCandidate
		for _, index := range []int{0, 2} {
			kept = append(kept, store.RevalidatedSearchCandidate{SearchCandidateIdentity: requested[index], Path: "/moved.pdf"})
		}
		return kept
	}
	report, err := searcher.Search(t.Context(), query)
	require.NoError(t, err)
	require.Len(t, report.Results, 2)
	assert.Equal(t, "guide/usage", report.Results[0].Document.AnchorID)
	assert.Equal(t, "guide/notes", report.Results[1].Document.AnchorID, "the stale middle section stays rejected")
	assert.Equal(t, "/moved.pdf", report.Results[0].Path)
	assert.True(t, report.Truncated)
	assert.Equal(t, []int{1, 2}, []int{report.Results[0].Rank, report.Results[1].Rank})

	// A survivor that names evidence the result does not cite is not that result.
	backend.survivors = func(requested []store.SearchCandidateIdentity) []store.RevalidatedSearchCandidate {
		other := requested[0]
		other.Evidence = []store.SearchEvidenceIdentity{{NodeID: other.NodeID, ContentVersionID: other.ContentVersionID,
			Kind: "rendition_segment", BuildID: "build", SegmentID: "some-other-segment"}}
		return []store.RevalidatedSearchCandidate{{SearchCandidateIdentity: other}}
	}
	report, err = searcher.Search(t.Context(), query)
	require.NoError(t, err)
	assert.Empty(t, report.Results)
}
