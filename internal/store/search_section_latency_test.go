//go:build docbank_eval

package store

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.kenn.io/docbank/document"
)

// TestSectionSearchLatency times lexical candidate search on the SQLite and
// PostgreSQL stores over the synthetic corpus of scripts/fork-evals/section-search
// (10 documents of 6 sections, each also carrying the legacy plain-text build).
// It prints one line per backend, granularity and percentile, and asserts the
// section results are all anchored. Run it with DOCBANK_TEST_POSTGRES_DSN set:
//
//	go test -tags "fts5 docbank_eval" ./internal/store -run TestSectionSearchLatency -v
func TestSectionSearchLatency(t *testing.T) {
	t.Parallel()
	backends := map[string]func(*testing.T) *Store{"sqlite": newTestStore}
	if os.Getenv("DOCBANK_TEST_POSTGRES_DSN") != "" {
		backends["postgres"] = newPostgresQueryStore
	}
	for name, open := range backends {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := open(t)
			words := seedLatencyCorpus(t, s)
			for _, granularity := range []string{"document", "section"} {
				opts := SearchOptions{PerSection: granularity == "section"}
				var samples []float64
				for repeat := range 5 {
					for _, word := range words {
						started := time.Now()
						hits, _, err := s.SearchExplainedLexicalCandidates(t.Context(), word, 10, opts, false)
						elapsed := time.Since(started)
						require.NoError(t, err)
						require.NotEmpty(t, hits, word)
						if opts.PerSection {
							for _, hit := range hits {
								require.NotEmpty(t, hit.Locator.AnchorID, "section results are anchored: %s", word)
							}
						}
						if repeat > 0 {
							samples = append(samples, float64(elapsed.Microseconds())/1000)
						}
					}
				}
				slices.Sort(samples)
				pick := func(fraction float64) float64 {
					return samples[min(int(fraction*float64(len(samples))), len(samples)-1)]
				}
				t.Logf("LATENCY backend=%s granularity=%s queries=%d p50_ms=%.3f p95_ms=%.3f", name, granularity, len(samples), pick(0.5), pick(0.95))
			}
		})
	}
}

func seedLatencyCorpus(t *testing.T, s *Store) []string {
	t.Helper()
	seedRenditionCatalogArtifactBlobs(t, s)
	realProfile := catalogProcessingProfile(t, false)
	legacyProfile, err := legacyPlainTextProfile()
	require.NoError(t, err)
	var words []string
	for doc := range 10 {
		seed := func(kind string, index int) string { return fakeHash(strconv.Itoa(doc*1000+index) + kind) }
		sourceHash := fakeHash(fmt.Sprintf("a%d", doc+1))
		node, err := s.CreateFile(t.Context(), s.RootID(), fmt.Sprintf("doc-%02d.md", doc), sourceHash, 100, "text/markdown")
		require.NoError(t, err)

		sectioned := catalogRenditionBuild(s, realProfile)
		sectioned.ID, sectioned.SourceSHA256 = seed("b", 0), sourceHash
		sectioned.Units, sectioned.LexicalSegments = nil, nil
		var legacyText strings.Builder
		for section := range 6 {
			word := fmt.Sprintf("term%dx%d", doc, section)
			words = append(words, word)
			text := fmt.Sprintf("## Part %d\nthe filler reading covers %s and the filler notes", section, word)
			legacyText.WriteString(text + "\n")
			unitID := "rendition_unit_" + seed("c", section)
			sectioned.Units = append(sectioned.Units, RenditionUnitRecord{ID: unitID, EvidenceUnitID: "unit_" + seed("d", section), Order: section,
				Checksum: seed("e", section), HeadingPath: []string{"Ledger", fmt.Sprintf("Part %d", section)},
				Locator: document.EvidenceLocatorV1{Kind: document.EvidenceLocatorSection, IndexOrigin: document.EvidenceIndexOriginNone,
					AnchorID: fmt.Sprintf("ledger/part-%d", section), ContentSHA256: testSHA256([]byte(text)),
					LineStart: 3*section + 1, LineEnd: 3*section + 2, RuneStart: 100 * section, RuneEnd: 100*section + len(text)}})
			sectioned.LexicalSegments = append(sectioned.LexicalSegments, RenditionLexicalSegmentRecord{ID: "lexical_segment_" + seed("f", section),
				UnitID: unitID, Order: section, CharEnd: len([]rune(text)), Checksum: testSHA256([]byte(text)), Text: text})
		}
		sectioned.LexicalSegments[0].CharStart = 0
		require.NoError(t, s.StageRenditionBuild(t.Context(), sectioned))

		legacy := legacyShadowBuild(t, s, legacyProfile, legacyText.String())
		legacy.ID, legacy.SourceSHA256 = seed("1", 0), sourceHash
		require.NoError(t, s.StageRenditionBuild(t.Context(), legacy))

		for index, attachment := range []RenditionAttachmentRecord{
			{ID: seed("2", 0), BuildID: sectioned.ID, Profile: realProfile},
			{ID: seed("3", 0), BuildID: legacy.ID, Profile: legacyProfile},
		} {
			attachment.VaultID, attachment.ContentVersionID, attachment.AttachedAt = s.VaultID(), node.CurrentVersionID, embeddingCatalogTime
			require.NoError(t, publishAttachmentForTest(t, s, attachment), "attachment %d of document %d", index, doc)
		}
	}
	return words
}
