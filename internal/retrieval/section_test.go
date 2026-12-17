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
	searcher, _, _, descriptor := retrievalSearcherFixture(t, true, 1)
	_, err := searcher.Search(t.Context(), Query{Text: "query", Mode: ModeLexical, Granularity: "paragraph", Authorization: retrievalAuthorization(descriptor)})
	require.ErrorIs(t, err, ErrInvalidSearchRequest)
	require.NoError(t, ValidateGranularity(""))
	require.NoError(t, ValidateGranularity(GranularitySection))
}

// builtUnits renders raw evidence text through the real rendition builder and
// returns the units the catalog would store for it.
func builtUnits(t *testing.T, units ...string) ([]store.RenditionUnitRecord, []document.NormalizedEvidenceUnitV1) {
	t.Helper()
	return builtUnitsWithin(t, 1_000_000, units...)
}

// builtUnitsWithin is builtUnits under a per-unit rune budget, which keeps only
// the start of a longer unit, as a document budget does.
func builtUnitsWithin(t *testing.T, maxUnitRunes int, units ...string) ([]store.RenditionUnitRecord, []document.NormalizedEvidenceUnitV1) {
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
	policy, err := document.NewRenditionPolicy(document.RenditionLimits{MaxDocumentChars: 100_000, MaxUnitRunes: maxUnitRunes, MaxSegmentRunes: 4_000})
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
	t.Run("a budget that keeps only the first section of two", func(t *testing.T) {
		t.Parallel()
		const twoSections = "# A\n\none\n\n# B\n\ntwo\n"
		// Only the start of the unit is stored: one piece, which is not the whole unit.
		records, evidence := builtUnitsWithin(t, 10, twoSections)
		require.Len(t, records, 1)
		chunk := func(substring string) *Locator {
			start, end := runeRange(evidence[0].Text, substring)
			return mediaEvidenceInput{evidenceUnitID: evidence[0].ID, rawText: evidence[0].Text, runeStart: start, runeEnd: end}.locate(records)
		}
		assert.Nil(t, chunk("two"), "a chunk of the section that was not retained names no section")
		assert.Nil(t, chunk("one"), "a retained fragment of a larger unit is not proof of the whole unit")
	})
	t.Run("a unit kept whole holds every chunk", func(t *testing.T) {
		t.Parallel()
		records, evidence := builtUnits(t, "# Only\n\nbody words\n")
		require.Len(t, records, 1)
		start, end := runeRange(evidence[0].Text, "body words")
		got := mediaEvidenceInput{evidenceUnitID: evidence[0].ID, rawText: evidence[0].Text, runeStart: start, runeEnd: end}.locate(records)
		require.NotNil(t, got)
		assert.Equal(t, records[0].Locator.AnchorID, got.AnchorID)
	})
}

// The sanitizer can leave stored pieces that agree with the raw text in count
// and checksum but not in position. A chunk of such a unit names no section,
// while the same text without the discrepancy still does.
func TestMediaEvidenceInputRefusesUnitsWhoseRenderedSectionsDoNotAlign(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		raw    string
		chunk  string
		placed bool
	}{
		"comment before the heading":    {raw: "<!-- note -->\n\n# Guide\n\nBody words.\n", chunk: "Body words."},
		"lone blockquoted heading":      {raw: "> # Guide\n> quoted body\n", chunk: "quoted body"},
		"quoted heading and a form":     {raw: "# A\n\nintro\n\n> # B\n> quoted body\n\n<form>\n\n# B\n\nform body\n\n</form>\n", chunk: "form body"},
		"a plain single section":        {raw: "# Guide\n\nBody words.\n", chunk: "Body words.", placed: true},
		"plain sections and a preamble": {raw: "Preamble.\n\n# A\n\none.\n\n# B\n\ntwo.\n", chunk: "two.", placed: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			records, evidence := builtUnits(t, test.raw)
			start, end := runeRange(evidence[0].Text, test.chunk)
			got := mediaEvidenceInput{evidenceUnitID: evidence[0].ID, rawText: evidence[0].Text, runeStart: start, runeEnd: end}.locate(records)
			assert.Equal(t, test.placed, got != nil)
		})
	}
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
	// Two evidence units, each one stored piece that is the whole unit.
	records, evidence := builtUnits(t, "# Setup\n\nsetup words\n", "# Usage\n\nusage words\n")
	require.Len(t, records, 2)
	input := func(unit int) mediaEvidenceInput {
		return mediaEvidenceInput{excerpt: evidence[unit].ID, evidenceUnitID: evidence[unit].ID, rawText: evidence[unit].Text, runeStart: 0, runeEnd: 10}
	}
	searcher.mediaEvidence = &MediaEvidenceResolver{blobs: missingMediaBlobs{}, cache: map[store.SearchMediaEvidence]map[string]mediaEvidenceInput{
		artifacts: {"c1": input(0), "c22": input(0), "c333": input(1), "c4444": input(0)},
	}}
	backend.units = records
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
	assert.Equal(t, records[0].Locator.AnchorID, report.Results[0].Document.AnchorID)
	assert.Equal(t, int64(8), report.Results[0].Document.NodeID)
	assert.Equal(t, best.InputID, report.Results[0].Evidence[0].InputID, "a section keeps its best chunk")
	assert.Equal(t, records[1].Locator.AnchorID, report.Results[1].Document.AnchorID, "another section of the same document ranks apart")
	assert.Equal(t, int64(9), report.Results[2].Document.NodeID)
	assert.Equal(t, records[0].Locator.AnchorID, report.Results[2].Locator.AnchorID, "sections of different documents never merge")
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

// sectionedChunkFixture is one evidence unit of three top-level sections holding
// twenty chunks each, as the stored rendition and the embedding generation of a
// real build describe it. Chunk n of section k lies inside section k.
type sectionedChunkFixture struct {
	artifacts store.SearchMediaEvidence
	chunks    []store.SemanticSearchCandidate
	inputs    map[string]mediaEvidenceInput
	units     []store.RenditionUnitRecord
	anchors   []string
}

func newSectionedChunkFixture(t *testing.T, template store.SemanticSearchCandidate, sections, perSection int) sectionedChunkFixture {
	t.Helper()
	var text strings.Builder
	type span struct{ start, end int }
	spans := make([][]span, sections)
	runes := 0
	write := func(piece string) (int, int) {
		start := runes
		text.WriteString(piece)
		runes += len([]rune(piece))
		return start, runes
	}
	for section := range sections {
		write("# Section " + strconv.Itoa(section) + "\n\n")
		for chunk := range perSection {
			start, end := write("chunk " + strconv.Itoa(section) + "-" + strconv.Itoa(chunk) + " words\n\n")
			spans[section] = append(spans[section], span{start, end})
		}
	}
	units, evidence := builtUnits(t, text.String())
	require.Len(t, units, sections)
	fixture := sectionedChunkFixture{inputs: map[string]mediaEvidenceInput{}, units: units,
		artifacts: store.SearchMediaEvidence{BuildID: "build", GenerationBlobHash: "generation", GenerationEncodedSize: 100,
			GenerationChecksum: "checksum", EvidenceFingerprint: "evidence", EvidenceEncodedSize: 100, InputCount: sections * perSection}}
	for section := range sections {
		fixture.anchors = append(fixture.anchors, units[section].Locator.AnchorID)
		for chunk, place := range spans[section] {
			id := "c" + strconv.Itoa(section) + "-" + strconv.Itoa(chunk)
			candidate := template
			candidate.NodeID, candidate.ContentVersionID, candidate.Path = 8, "version-8", "/guide.md"
			candidate.InputKind, candidate.InputID, candidate.MediaEvidence = document.EmbeddingInputRenditionChunk, id, fixture.artifacts
			// Best first: every chunk of section 0, then of section 1, then of section 2.
			candidate.Score = 1 - float64(len(fixture.chunks))/1000
			fixture.chunks = append(fixture.chunks, candidate)
			fixture.inputs[id] = mediaEvidenceInput{excerpt: id, evidenceUnitID: evidence[0].ID, rawText: evidence[0].Text,
				runeStart: place.start, runeEnd: place.end}
		}
	}
	return fixture
}

// pages splits the chunks into resolution pages of size, every page but the
// last reporting that more neighbors remain, as the store does at its limit.
// The vector fixture indexes three rows, so each page resumes one row on.
func (fixture sectionedChunkFixture) pages(size int) []store.SemanticSearchResolution {
	var pages []store.SemanticSearchResolution
	for start := 0; start < len(fixture.chunks); start += size {
		end := min(start+size, len(fixture.chunks))
		pages = append(pages, store.SemanticSearchResolution{
			Candidates: fixture.chunks[start:end], Truncated: end < len(fixture.chunks), NextNeighbor: 1})
	}
	return pages
}

func sectionedSearcher(t *testing.T, mode Mode, limit, vectorLimit int) (*Searcher, *retrievalBackendStub, sectionedChunkFixture, Query, *int) {
	t.Helper()
	searcher, backend, _, descriptor := retrievalSearcherFixture(t, true, 1)
	fixture := newSectionedChunkFixture(t, backend.semantic[0], 3, 20)
	searcher.mediaEvidence = &MediaEvidenceResolver{blobs: missingMediaBlobs{},
		cache: map[store.SearchMediaEvidence]map[string]mediaEvidenceInput{fixture.artifacts: fixture.inputs}}
	backend.units = fixture.units
	backend.semantic = fixture.chunks
	verified := new(int)
	searcher.verifyUnitCuts = func(raw string, pieces []document.RenditionPiece) []document.UnitCut {
		*verified++
		return document.VerifiedUnitCuts(raw, pieces)
	}
	backend.lexical = nil
	if mode == ModeHybrid {
		backend.lexical = []store.ExplainedLexicalCandidate{sectionHit(fixture.anchors[0], 5)}
	}
	query := Query{Text: "query", Mode: mode, Limit: limit, VectorLimit: vectorLimit, Granularity: GranularitySection,
		ProcessingProfileFingerprint: strings.Repeat("a", 64), BindingID: "required",
		Authorization: retrievalAuthorization(descriptor)}
	return searcher, backend, fixture, query, verified
}

// Reading every neighbor of a document to find all of its sections is not a
// truncated search: nothing the query could have returned is left unread.
func TestSearcherSemanticSectionsAreNotTruncatedByAnIntermediatePage(t *testing.T) {
	t.Parallel()
	for _, mode := range []Mode{ModeSemantic, ModeHybrid} {
		t.Run(string(mode), func(t *testing.T) {
			t.Parallel()
			searcher, backend, fixture, query, verified := sectionedSearcher(t, mode, 10, 50)
			// Fifty chunks fill the first page and reach all three sections; ten remain.
			backend.semanticPages = fixture.pages(50)
			report, err := searcher.Search(t.Context(), query)
			require.NoError(t, err)
			assert.False(t, report.Truncated, "the last page exhausts the neighbors")
			require.Empty(t, backend.semanticPages, "the search read every page")
			var anchors []string
			for _, result := range report.Results {
				if result.SemanticRank != 0 {
					anchors = append(anchors, result.Document.AnchorID)
				}
			}
			assert.Equal(t, fixture.anchors, anchors, "all three sections come back, best chunk first")
			assert.Equal(t, 1, *verified, "sixty chunks of one unit are proven once")
		})
	}
}

func TestSearcherSemanticSectionsStayTruncatedWhenTheLimitCutsThemOff(t *testing.T) {
	t.Parallel()
	for _, mode := range []Mode{ModeSemantic, ModeHybrid} {
		t.Run(string(mode), func(t *testing.T) {
			t.Parallel()
			// A vector limit of two returns two of the three sections.
			searcher, backend, fixture, query, _ := sectionedSearcher(t, mode, 10, 2)
			backend.semanticPages = fixture.pages(50)
			report, err := searcher.Search(t.Context(), query)
			require.NoError(t, err)
			assert.True(t, report.Truncated, "a third section was left unread")

			// The neighbors run out one section short of the limit: complete.
			searcher, backend, fixture, query, _ = sectionedSearcher(t, mode, 10, 4)
			backend.semanticPages = fixture.pages(50)
			report, err = searcher.Search(t.Context(), query)
			require.NoError(t, err)
			assert.False(t, report.Truncated)

			// The final page still reports more neighbors than the limit allows.
			searcher, backend, fixture, query, _ = sectionedSearcher(t, mode, 10, 3)
			pages := fixture.pages(30)[:2]
			pages[1].Truncated = true
			backend.semanticPages = pages
			report, err = searcher.Search(t.Context(), query)
			require.NoError(t, err)
			assert.True(t, report.Truncated, "the lane stopped at its limit with neighbors left")
		})
	}
}

// Exactly VectorLimit distinct sections, then more chunks of those sections on
// a page that exhausts the neighbors, leaves nothing unread.
func TestSearcherSemanticSectionsAtTheLimitIgnoreDuplicateChunks(t *testing.T) {
	t.Parallel()
	for _, mode := range []Mode{ModeSemantic, ModeHybrid} {
		t.Run(string(mode), func(t *testing.T) {
			t.Parallel()
			searcher, backend, fixture, query, _ := sectionedSearcher(t, mode, 10, 3)
			backend.semanticPages = fixture.pages(60) // one exhausted page: 20 chunks of each section
			report, err := searcher.Search(t.Context(), query)
			require.NoError(t, err)
			assert.False(t, report.Truncated, "the chunks past the third section only repeat returned sections")
			var anchors []string
			for _, result := range report.Results {
				if result.SemanticRank != 0 {
					anchors = append(anchors, result.Document.AnchorID)
				}
			}
			assert.Equal(t, fixture.anchors, anchors)

			// The same limit with a fourth, distinct section after them is cut off.
			searcher, backend, fixture, query, _ = sectionedSearcher(t, mode, 10, 2)
			backend.semanticPages = fixture.pages(60)
			report, err = searcher.Search(t.Context(), query)
			require.NoError(t, err)
			assert.True(t, report.Truncated, "a third distinct section was dropped")

			// An unread backend page after the limit is still truncation, whatever it holds.
			searcher, backend, fixture, query, _ = sectionedSearcher(t, mode, 10, 3)
			pages := fixture.pages(60)
			pages[0].Truncated = true
			backend.semanticPages = pages
			report, err = searcher.Search(t.Context(), query)
			require.NoError(t, err)
			assert.True(t, report.Truncated, "the backend reports neighbors it did not resolve")
		})
	}
}

// A damaged artifact still marks the search truncated, on any page.
func TestSearcherSemanticSectionsStayTruncatedWhenAnArtifactIsDamaged(t *testing.T) {
	t.Parallel()
	searcher, backend, fixture, query, _ := sectionedSearcher(t, ModeSemantic, 10, 50)
	damaged := fixture.chunks[0]
	damaged.InputID = "missing"
	pages := fixture.pages(50)
	pages[0].Candidates = append([]store.SemanticSearchCandidate{damaged}, pages[0].Candidates[1:]...)
	backend.semanticPages = pages
	report, err := searcher.Search(t.Context(), query)
	require.NoError(t, err)
	assert.True(t, report.Truncated)
}

// Each chunk of a unit reads the same stored pieces, so a search proves them
// once. A unit whose pieces cannot be proven stays unplaced for every chunk.
func TestSearcherSemanticSectionsProveEachUnitOnceAndStayFailClosed(t *testing.T) {
	t.Parallel()
	searcher, backend, fixture, query, verified := sectionedSearcher(t, ModeSemantic, 10, 50)
	backend.units = append([]store.RenditionUnitRecord(nil), fixture.units...)
	backend.units[1].Checksum = strings.Repeat("0", 64) // a stored piece the raw text does not reproduce
	backend.semanticPages = fixture.pages(50)
	report, err := searcher.Search(t.Context(), query)
	require.NoError(t, err)
	assert.Equal(t, 1, *verified)
	require.Len(t, report.Results, 1, "unplaced chunks of one document share one section-less result")
	assert.Nil(t, report.Results[0].Locator)
}

// BenchmarkLocateChunks measures placing the 60 chunks of one sectioned unit:
// "per chunk" proves the stored pieces for every chunk, as a search did before,
// "per unit" proves them once and shares the result.
func BenchmarkLocateChunks(b *testing.B) {
	fixture := newSectionedChunkFixture(&testing.T{}, store.SemanticSearchCandidate{}, 3, 20)
	b.Run("per chunk", func(b *testing.B) {
		for range b.N {
			for _, input := range fixture.inputs {
				_ = input.locate(fixture.units)
			}
		}
	})
	b.Run("per unit", func(b *testing.B) {
		for range b.N {
			placements := map[string]*unitPlacement{}
			for _, input := range fixture.inputs {
				placement := placements[input.evidenceUnitID]
				if placement == nil {
					placement = newUnitPlacement(input.evidenceUnitID, input.rawText, fixture.units, document.VerifiedUnitCuts)
					placements[input.evidenceUnitID] = placement
				}
				_ = placement.locate(input.runeStart, input.runeEnd)
			}
		}
	})
}

// A unit whose stored pieces carry no section anchor (text outside every
// heading, or a rendition built before locators) has nothing to name, so no
// chunk of it costs a parse of the raw text.
func TestSearcherSemanticSectionsSkipVerifyingUnitsWithoutAnchors(t *testing.T) {
	t.Parallel()
	searcher, backend, fixture, query, verified := sectionedSearcher(t, ModeSemantic, 10, 50)
	backend.units = append([]store.RenditionUnitRecord(nil), fixture.units...)
	for i := range backend.units {
		backend.units[i].Locator.AnchorID = ""
	}
	backend.semanticPages = fixture.pages(50)
	report, err := searcher.Search(t.Context(), query)
	require.NoError(t, err)
	assert.Zero(t, *verified, "no stored piece has an anchor to name")
	require.Len(t, report.Results, 1)
	assert.Nil(t, report.Results[0].Locator)
}
