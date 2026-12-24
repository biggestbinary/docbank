package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"uuid"

	"github.com/stretchr/testify/require"
)

// seedPlainTextVault fills a store with n plain-text documents whose text is
// text(i). Names descend as documents are inserted, so scan order and name
// order disagree. It returns the versions of the first half.
func seedPlainTextVault(tb testing.TB, s *Store, n int, text func(i int) string) (fence []string) {
	tb.Helper()
	ctx := tb.Context()
	var nodeBase int64
	require.NoError(tb, s.db.QueryRowContext(ctx, `SELECT MAX(id)+1000 FROM nodes`).Scan(&nodeBase))
	require.NoError(tb, s.withStorageTx(ctx, func(tx *sql.Tx) error {
		for i := range n {
			hash := fmt.Sprintf("%064x", i+1000)
			version := uuid.New().String()
			if err := s.EnsureBlobTx(ctx, tx, hash, 32); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO nodes(id,parent_id,name,kind,current_version_id,created_at,modified_at)
				VALUES($1,$2,$3,'file',$4,$5,$5)`, nodeBase+int64(i), s.RootID(), fmt.Sprintf("doc-%06d.txt", n-1-i), version, embeddingCatalogTime); err != nil {
				return err
			}
			mime := "text/plain"
			if err := insertContentVersionTx(ctx, tx, metadataContentVersion{VersionID: version, NodeID: nodeBase + int64(i),
				BlobHash: hash, Size: 32, MIMEType: &mime, RecordedAt: embeddingCatalogTime, NodeRevision: 1,
				IntroducedOperationID: version, TransitionKind: "content_create"}, false); err != nil {
				return err
			}
			if err := queueTextExtractionTx(ctx, tx, version, hash, mime); err != nil {
				return err
			}
			text := text(i)
			if err := insertExtractedTextMetadata(ctx, tx, metadataExtractedText{
				BlobHash: hash, Extractor: "plain-text", ExtractorVersion: 1,
				Status: ExtractionOK, Attempts: 1, Text: &text, ExtractedAt: "2026-01-01T00:00:00.000000000Z",
			}, false); err != nil {
				return err
			}
			if i < n/2 {
				fence = append(fence, version)
			}
		}
		return nil
	}))
	_, err := s.MigrateLegacyPlainText(ctx)
	require.NoError(tb, err)
	return fence
}

// BenchmarkCommonTermSearch measures a keyword search whose term appears in
// every document, so the cost depends on how many matches the search reads
// rather than on how many it returns. It seeds 20,000 documents; run it on
// request:
//
//	go test -tags fts5 ./internal/store -run '^$' -bench CommonTermSearch
func BenchmarkCommonTermSearch(b *testing.B) {
	s, err := Open(b.Context(), filepath.Join(b.TempDir(), "docbank.db"))
	require.NoError(b, err)
	b.Cleanup(func() { require.NoError(b, s.Close()) })
	fence := seedPlainTextVault(b, s, 20000, func(i int) string {
		text := "common report" + strings.Repeat(" filler", i%97)
		if i%100 == 0 {
			text += " scarce"
		}
		return text
	})
	for _, scope := range []struct {
		name string
		opts SearchOptions
	}{{"scope=live", SearchOptions{}}, {"scope=fence", SearchOptions{ContentVersionIDs: fence}}} {
		for _, query := range []string{"common", "scarce"} {
			b.Run(scope.name+"/query="+query, func(b *testing.B) {
				for b.Loop() {
					hits, truncated, err := s.SearchExplainedLexicalCandidates(b.Context(), query, 10, scope.opts, true)
					require.NoError(b, err)
					require.Len(b, hits, 10)
					require.True(b, truncated)
				}
			})
		}
	}
}

// A search returns its top hits in rank order and settles equal ranks by name,
// including at the page boundary, however the index happens to be scanned.
func TestLexicalSearchOrdersTiesByNameAtThePageBoundary(t *testing.T) {
	t.Parallel()
	s, err := Open(t.Context(), filepath.Join(t.TempDir(), "docbank.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, s.Close()) })
	// Ten identical documents tie on rank; two longer ones rank below them.
	seedPlainTextVault(t, s, 12, func(i int) string {
		if i < 10 {
			return "mercury report"
		}
		return "mercury report" + strings.Repeat(" filler", 40)
	})
	hits, truncated, err := s.SearchExplainedLexicalCandidates(t.Context(), "mercury", 4, SearchOptions{}, true)
	require.NoError(t, err)
	require.True(t, truncated)
	names := make([]string, len(hits))
	for i, hit := range hits {
		names[i] = hit.Node.Name
	}
	// Names descend with insertion order: doc-000011 is the first inserted.
	require.Equal(t, []string{"doc-000002.txt", "doc-000003.txt", "doc-000004.txt", "doc-000005.txt"}, names)
	for i := 1; i < len(hits); i++ {
		require.InDelta(t, *hits[0].Score, *hits[i].Score, 0, "the page holds only tied top hits")
	}
}
