package store

import (
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"go.kenn.io/docbank/document"
)

// sectionSearchBuild is one rendition of three heading sections, two of which
// mention the query word, so a section search sees two hits in one document.
func sectionSearchBuild(s *Store, profile ProcessingProfileRecord) RenditionBuildRecord {
	build := catalogRenditionBuild(s, profile)
	texts := []string{"# Guide\nmercury overview of the guide", "## Setup\nsetup steps without the word", "## Usage\nmercury usage notes mercury"}
	anchors := []string{"guide", "guide/setup", "guide/usage"}
	paths := [][]string{{"Guide"}, {"Guide", "Setup"}, {"Guide", "Usage"}}
	build.Units, build.LexicalSegments = nil, nil
	line := 1
	for i, text := range texts {
		unitID := "rendition_unit_" + fakeHash(fmt.Sprintf("5%d", i))
		build.Units = append(build.Units, RenditionUnitRecord{
			ID: unitID, EvidenceUnitID: "unit_" + fakeHash("32"), Order: i, Checksum: fakeHash(fmt.Sprintf("5%d", i)),
			HeadingPath: paths[i],
			Locator: document.EvidenceLocatorV1{Kind: document.EvidenceLocatorPage,
				IndexOrigin: document.EvidenceIndexOriginOne, Start: 1, End: 1,
				AnchorID: anchors[i], ContentSHA256: testSHA256([]byte(text)),
				LineStart: line, LineEnd: line + 1, RuneStart: 100 * i, RuneEnd: 100*i + len([]rune(text))},
		})
		build.LexicalSegments = append(build.LexicalSegments, RenditionLexicalSegmentRecord{
			ID: "lexical_segment_" + fakeHash(fmt.Sprintf("6%d", i)), UnitID: unitID, Order: i,
			CharEnd: len([]rune(text)), Checksum: testSHA256([]byte(text)), Text: text,
		})
		line += 3
	}
	return build
}

func checkSearchSectionGranularity(t *testing.T, open func(*testing.T) *Store) {
	t.Helper()
	t.Parallel()
	s := open(t)
	versions := seedRenditionCatalogVersions(t, s)
	profile := catalogProcessingProfile(t, false)
	build := sectionSearchBuild(s, profile)
	require.NoError(t, s.StageRenditionBuild(t.Context(), build))
	attachment := RenditionAttachmentRecord{ID: catalogAttachmentFirst, VaultID: s.VaultID(), ContentVersionID: versions[0],
		BuildID: build.ID, Profile: profile, AttachedAt: embeddingCatalogTime}
	require.NoError(t, publishRenditionForTest(t, s, attachment, embeddingCatalogTime, fakeHash("d1")))

	documents, truncated, err := s.SearchExplainedLexicalCandidates(t.Context(), "mercury", 10, SearchOptions{}, true)
	require.NoError(t, err)
	require.False(t, truncated)
	require.Len(t, documents, 1, "document granularity keeps one hit per document")
	require.Equal(t, "rendition_segment", documents[0].EvidenceKind)
	require.Equal(t, "guide/usage", documents[0].Locator.AnchorID,
		"the document hit carries the locator of its best-ranked section: the one that repeats the word")
	require.Equal(t, build.Units[2].Locator, documents[0].Locator)

	sections, truncated, err := s.SearchExplainedLexicalCandidates(t.Context(), "mercury", 10, SearchOptions{PerSection: true}, true)
	require.NoError(t, err)
	require.False(t, truncated)
	require.Len(t, sections, 2, "each matching section ranks on its own; the third has no match")
	found := map[string]ExplainedLexicalCandidate{}
	for _, hit := range sections {
		found[hit.Locator.AnchorID] = hit
		require.Equal(t, versions[0], hit.Node.CurrentVersionID)
	}
	for index, anchor := range []string{"guide", "guide/usage"} {
		unit := build.Units[[]int{0, 2}[index]]
		hit, ok := found[anchor]
		require.True(t, ok, anchor)
		require.Equal(t, unit.Locator, hit.Locator, "the stored locator comes back whole")
		require.Equal(t, unit.HeadingPath, hit.HeadingPath)
	}
	require.Equal(t, "guide/usage", sections[0].Locator.AnchorID, "sections rank by their own relevance")
	require.Greater(t, *sections[0].Score, *sections[1].Score)

	limited, truncated, err := s.SearchExplainedLexicalCandidates(t.Context(), "mercury", 1, SearchOptions{PerSection: true}, true)
	require.NoError(t, err)
	require.True(t, truncated)
	require.Len(t, limited, 1)

	units, err := s.RenditionUnits(t.Context(), build.ID)
	require.NoError(t, err)
	require.Equal(t, build.Units, units)
}

func TestRenditionCatalogAcceptsSectionLocators(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	profile := catalogProcessingProfile(t, false)
	good := sectionSearchBuild(s, profile)
	require.NoError(t, ValidateRenditionBuildRecord(good))
	for name, mutate := range map[string]func(*document.EvidenceLocatorV1){
		"hash missing":      func(l *document.EvidenceLocatorV1) { l.ContentSHA256 = "" },
		"hash uppercase":    func(l *document.EvidenceLocatorV1) { l.ContentSHA256 = fakeHash("AB") },
		"line span reverse": func(l *document.EvidenceLocatorV1) { l.LineStart, l.LineEnd = 5, 4 },
		"line zero":         func(l *document.EvidenceLocatorV1) { l.LineStart = 0 },
		"rune span reverse": func(l *document.EvidenceLocatorV1) { l.RuneStart, l.RuneEnd = 9, 3 },
		"slug without anchor": func(l *document.EvidenceLocatorV1) {
			l.AnchorID, l.HeadingSlug = "", "orphan"
		},
		"anchor too long": func(l *document.EvidenceLocatorV1) { l.AnchorID = string(make([]byte, 4000)) },
	} {
		t.Run(name, func(t *testing.T) {
			bad := cloneCatalogBuild(good)
			mutate(&bad.Units[0].Locator)
			require.Error(t, ValidateRenditionBuildRecord(bad))
		})
	}
}

// legacyShadowFixture publishes one version with a sectioned rendition and,
// under a second profile, the unsectioned plain-text build the legacy migration
// leaves behind. Both hold the query word.
func legacyShadowFixture(t *testing.T, s *Store, withReal bool) (versions []string, sectioned RenditionBuildRecord) {
	t.Helper()
	versions = seedRenditionCatalogVersions(t, s)
	realProfile := catalogProcessingProfile(t, false)
	legacyProfile, err := legacyPlainTextProfile()
	require.NoError(t, err)
	legacy := legacyShadowBuild(t, s, legacyProfile, "synthetic mercury plain text of the whole guide")
	require.NoError(t, s.StageRenditionBuild(t.Context(), legacy))
	require.NoError(t, publishRenditionForTest(t, s, RenditionAttachmentRecord{ID: catalogAttachmentSecond, VaultID: s.VaultID(),
		ContentVersionID: versions[0], BuildID: legacy.ID, Profile: legacyProfile, AttachedAt: embeddingCatalogTime},
		embeddingCatalogTime, fakeHash("d2")))
	if !withReal {
		return versions, RenditionBuildRecord{}
	}
	sectioned = sectionSearchBuild(s, realProfile)
	require.NoError(t, s.StageRenditionBuild(t.Context(), sectioned))
	generation, err := s.StageLexicalGeneration(t.Context(), fakeHash("d3"))
	require.NoError(t, err)
	require.NoError(t, s.PublishRenditionAndLexicalHeads(t.Context(), RenditionAttachmentRecord{ID: catalogAttachmentFirst,
		VaultID: s.VaultID(), ContentVersionID: versions[0], BuildID: sectioned.ID, Profile: realProfile, AttachedAt: embeddingCatalogTime},
		RenditionHeadRecord{ContentVersionID: versions[0], ProcessingProfileFingerprint: realProfile.Fingerprint,
			AttachmentID: catalogAttachmentFirst, PublishedAt: embeddingCatalogTime}, generation.ID))
	return versions, sectioned
}

func checkSectionSearchSuppressesLegacyShadow(t *testing.T, open func(*testing.T) *Store) {
	t.Helper()
	t.Parallel()
	s := open(t)
	_, _ = legacyShadowFixture(t, s, true)
	for _, contentFirst := range []bool{false, true} {
		hits, _, err := s.SearchExplainedLexicalCandidates(t.Context(), "mercury", 10, SearchOptions{PerSection: true}, contentFirst)
		require.NoError(t, err)
		require.Len(t, hits, 2, "only the two sections of the rendition match; the legacy plain-text build is a shadow of them")
		for _, hit := range hits {
			require.NotEmpty(t, hit.Locator.AnchorID, "every section result names its section")
			require.NotEqual(t, "legacy:0", hit.SegmentID)
		}
	}
	// Document granularity still reads every build, as before.
	hits, _, err := s.SearchExplainedLexicalCandidates(t.Context(), "mercury", 10, SearchOptions{}, true)
	require.NoError(t, err)
	require.Len(t, hits, 1)
}

func checkSectionSearchKeepsLegacyFallback(t *testing.T, open func(*testing.T) *Store) {
	t.Helper()
	t.Parallel()
	s := open(t)
	_, _ = legacyShadowFixture(t, s, false)
	hits, _, err := s.SearchExplainedLexicalCandidates(t.Context(), "mercury", 10, SearchOptions{PerSection: true}, true)
	require.NoError(t, err)
	require.Len(t, hits, 1, "a version with no sectioned rendition keeps its plain-text hit as the fallback")
	require.Empty(t, hits[0].Locator.AnchorID)
}

func checkSectionSearchFilenameAndUnanchoredContent(t *testing.T, open func(*testing.T) *Store) {
	t.Helper()
	t.Parallel()
	s := open(t)
	_, _ = legacyShadowFixture(t, s, false)
	// The file name matches too ("synthetic-source-a.pdf"), and so does the
	// legacy text once the query is the shared word.
	for _, contentFirst := range []bool{false, true} {
		hits, _, err := s.SearchExplainedLexicalCandidates(t.Context(), "synthetic", 10, SearchOptions{PerSection: true}, contentFirst)
		require.NoError(t, err)
		seen := map[string]int{}
		for _, hit := range hits {
			seen[fmt.Sprintf("%d/%s", hit.Node.ID, hit.Locator.AnchorID)]++
		}
		for identity, count := range seen {
			require.Equal(t, 1, count, "contentFirst=%v: %s appears once", contentFirst, identity)
		}
	}
}

// legacyShadowBuild is the plain-text build the legacy migration publishes for
// a version, with the text as one unsectioned segment.
func legacyShadowBuild(t *testing.T, s *Store, profile ProcessingProfileRecord, text string) RenditionBuildRecord {
	t.Helper()
	build := lexicalSearchBuild(s, profile, fakeHash("1e"), text)
	policy := legacyPlainTextCapturedPolicy
	build.CapturedArtifactPolicy = slices.Clone(policy)
	build.CapturedArtifactPolicyFingerprint = testSHA256(policy)
	build.ProviderOperationID = legacyPlainTextProvider
	build.Artifacts, build.DeclaredArtifactCount = nil, 0
	build.Units[0].Locator = document.EvidenceLocatorV1{Kind: document.EvidenceLocatorGeneric, IndexOrigin: document.EvidenceIndexOriginNone}
	build.Units[0].HeadingPath = []string{}
	return build
}
