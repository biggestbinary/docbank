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

func TestMediaEvidenceInputLocatesItsRenditionUnit(t *testing.T) {
	t.Parallel()
	unit := func(order int, evidenceID, anchor string) store.RenditionUnitRecord {
		return store.RenditionUnitRecord{ID: anchor, EvidenceUnitID: evidenceID, Order: order,
			HeadingPath: []string{anchor}, Locator: sectionLocator(anchor)}
	}
	text := "intro line\n\n# Setup\nsetup body\n\n# Usage\nusage body"
	cuts := document.UnitCuts(text)
	require.Len(t, cuts, 3)
	units := []store.RenditionUnitRecord{unit(0, "u1", "line-1"), unit(1, "u1", "setup"), unit(2, "u1", "usage"), unit(3, "u2", "other")}
	rune := func(substring string) (int, int) {
		start := strings.Index(text, substring)
		return len([]rune(text[:start])), len([]rune(text[:start+len(substring)]))
	}
	for substring, want := range map[string]string{"intro line": "line-1", "setup body": "setup", "usage body": "usage"} {
		start, end := rune(substring)
		got := mediaEvidenceInput{evidenceUnitID: "u1", cuts: cuts, runeStart: start, runeEnd: end}.locate(units)
		require.NotNil(t, got, substring)
		assert.Equal(t, want, got.AnchorID, substring)
	}
	start, end := rune("setup body\n\n# Usage\nusage")
	straddle := mediaEvidenceInput{evidenceUnitID: "u1", cuts: cuts, runeStart: start, runeEnd: end}.locate(units)
	assert.Equal(t, "usage", straddle.AnchorID, "a chunk that spans sections takes the one holding most of it")

	single := mediaEvidenceInput{evidenceUnitID: "u2", cuts: document.UnitCuts("plain"), runeStart: 0, runeEnd: 5}.locate(units)
	assert.Equal(t, "other", single.AnchorID)
	assert.Nil(t, mediaEvidenceInput{evidenceUnitID: "u1", cuts: cuts[:2], runeStart: 0, runeEnd: 4}.locate(units),
		"pieces that do not match the rendition units name no section")
	assert.Nil(t, mediaEvidenceInput{evidenceUnitID: "missing"}.locate(units))
	assert.Nil(t, mediaEvidenceInput{evidenceUnitID: "u1", cuts: cuts}.locate([]store.RenditionUnitRecord{{EvidenceUnitID: "u1", Locator: document.EvidenceLocatorV1{Kind: document.EvidenceLocatorSection}}}[:0]))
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
		return mediaEvidenceInput{excerpt: unit, evidenceUnitID: unit, cuts: []document.UnitCut{{RuneStart: 0, RuneEnd: 10}}, runeStart: 0, runeEnd: 10}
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
