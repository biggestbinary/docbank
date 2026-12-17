package store

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"uuid"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/internal/pgstoretest"
	"go.kenn.io/docbank/internal/vectorindex"
)

// BenchmarkLargeFenceLanes measures one search per lane over a populated
// store whose fence names MaxSearchSourceFenceIDs versions, and checks the
// result while it measures: the top hits are exactly the in-fence documents
// built to win, and no outside document, which has the strongest text and
// vector, leaks in. The semantic lane runs the production path (authority,
// ANN rows for the fence, candidate resolution); the hybrid lane runs both
// lanes over the same fence and checks their union, because fusion lives in
// internal/retrieval and is unchanged by the fence size.
//
// It seeds 65,600 documents, so run it on request:
//
//	go test -tags fts5 ./internal/store -run '^$' -bench LargeFenceLanes -benchtime 5x
//
// The PostgreSQL leg needs DOCBANK_TEST_POSTGRES_DSN, as the PostgreSQL tests do.
func BenchmarkLargeFenceLanes(b *testing.B) {
	for _, backend := range []string{"sqlite", "postgres"} {
		b.Run("backend="+backend, func(b *testing.B) {
			var s *Store
			if backend == "postgres" {
				_, cfg, config := pgstoretest.NewDatabase(b)
				var err error
				s, err = OpenPostgres(b.Context(), config, cfg, b.TempDir())
				require.NoError(b, err)
			} else {
				var err error
				s, err = Open(b.Context(), filepath.Join(b.TempDir(), "docbank.db"))
				require.NoError(b, err)
			}
			b.Cleanup(func() { require.NoError(b, s.Close()) })
			seeded := seedLargeFence(b, s)
			ctx := b.Context()
			opts := SearchOptions{ContentVersionIDs: seeded.fence}
			b.ResetTimer()

			b.Run("lane=lexical", func(b *testing.B) {
				for b.Loop() {
					hits, _, err := s.SearchExplainedLexicalCandidates(ctx, "ledgerterm", seeded.top, opts, true)
					require.NoError(b, err)
					require.ElementsMatch(b, seeded.fence[:seeded.top], lexicalVersions(hits))
				}
			})
			b.Run("lane=semantic", func(b *testing.B) {
				for b.Loop() {
					require.Equal(b, seeded.fence[:seeded.top], seeded.semantic(b, s, opts))
				}
			})
			b.Run("lane=hybrid", func(b *testing.B) {
				for b.Loop() {
					hits, _, err := s.SearchExplainedLexicalCandidates(ctx, "ledgerterm", seeded.top, opts, true)
					require.NoError(b, err)
					union := append(lexicalVersions(hits), seeded.semantic(b, s, opts)...)
					slices.Sort(union)
					union = slices.Compact(union)
					require.ElementsMatch(b, seeded.fence[:seeded.top], union, "both lanes agree on the in-fence winners")
				}
			})
		})
	}
}

func lexicalVersions(hits []ExplainedLexicalCandidate) []string {
	ids := make([]string, len(hits))
	for i, hit := range hits {
		ids[i] = hit.Node.CurrentVersionID
	}
	return ids
}

type largeFence struct {
	fence    []string // In-fence versions; the first top win both lanes.
	top      int
	profile  ProcessingProfileRecord
	record   EmbeddingSetRecord
	manifest string
	query    []float32
	index    *vectorindex.Generation
}

// semantic runs the production semantic path for opts and returns the
// resolved versions in rank order, releasing the reader lease.
func (f largeFence) semantic(b *testing.B, s *Store, opts SearchOptions) []string {
	b.Helper()
	ctx := b.Context()
	now := time.Now().UTC()
	authority, err := s.AcquireSemanticSearchAuthority(ctx, f.profile.Fingerprint, f.record.BindingID, "large-fence", now, time.Minute, opts)
	require.NoError(b, err)
	defer func() {
		require.NoError(b, s.ReleaseVectorIndexGeneration(context.WithoutCancel(ctx), authority.Lease.ID, authority.Lease.FencingToken, now))
	}()
	require.False(b, authority.WholeSpace)
	require.Len(b, authority.ANNRows, len(f.fence), "the fence reaches the vector scan whole")
	neighbors, err := authority.Opened.SearchRows(f.query, authority.ANNRows)
	require.NoError(b, err)
	resolution, err := s.ResolveSemanticCandidates(ctx, f.profile.Fingerprint, f.record.BindingID, authority.InputKind,
		f.record.VectorSpace.ID, authority.Lease.Generation.SourceManifestChecksum, neighbors, f.top, opts, nil)
	require.NoError(b, err)
	ids := make([]string, len(resolution.Candidates))
	for i, candidate := range resolution.Candidates {
		ids[i] = candidate.ContentVersionID
	}
	return ids
}

// seedLargeFence fills s with MaxSearchSourceFenceIDs in-fence documents and
// 64 outside documents with the strongest text and vector. Every document has
// extracted text and an original-file embedding; both heads are published.
func seedLargeFence(b *testing.B, s *Store) largeFence {
	b.Helper()
	ctx := b.Context()
	postgres := s.postgresSchema != ""
	const outside, top, dimension = 64, 20, 8
	total := MaxSearchSourceFenceIDs + outside
	f := largeFence{top: top, query: []float32{1, 0, 0, 0, 0, 0, 0, 0}}

	f.profile = embeddingCatalogProfile(b)
	template, err := s.CreateFile(ctx, s.RootID(), "template.txt", catalogSourceHash, 20, "text/plain")
	require.NoError(b, err)
	require.NoError(b, s.withStorageTx(ctx, func(tx *sql.Tx) error { return ensureProcessingProfileTx(ctx, tx, f.profile, postgres) }))
	f.record = embeddingSetFixture(ctx, s, template.CurrentVersionID, f.profile.Fingerprint, document.EmbeddingInputOriginalFile, "optional", "")
	require.NoError(b, s.StageEmbeddingSet(ctx, f.record))
	require.NoError(b, s.PublishEmbeddingHead(ctx, EmbeddingHeadRecord{FencingToken: 1,
		Key:   EmbeddingHeadKey{ContentVersionID: template.CurrentVersionID, BindingID: f.record.BindingID, InputKind: f.record.InputKind},
		SetID: f.record.ID, VectorSpaceID: f.record.VectorSpace.ID, ProcessingProfileFingerprint: f.profile.Fingerprint, PublishedAt: embeddingCatalogTime}))

	// Documents 0..total-outside-1 are in the fence; the rest, with the
	// template, are outside. In-fence documents below top win both lanes.
	type doc struct {
		version, hash string
		vector        []float64
	}
	docs := make([]doc, 0, total)
	// Direct inserts keep seeding linear; CreateFile's photo bookkeeping is
	// not under test. Node IDs continue after the template file's.
	var nodeBase int64
	require.NoError(b, s.db.QueryRowContext(ctx, `SELECT MAX(id)+1000 FROM nodes`).Scan(&nodeBase))
	require.NoError(b, s.withStorageTx(ctx, func(tx *sql.Tx) error {
		for i := 0; i < total-1; i++ {
			inside := i < MaxSearchSourceFenceIDs
			hash := fmt.Sprintf("%064x", i+1000)
			version := uuid.New().String()
			if err := s.EnsureBlobTx(ctx, tx, hash, 32); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO nodes(id,parent_id,name,kind,current_version_id,created_at,modified_at)
				VALUES($1,$2,$3,'file',$4,$5,$5)`, nodeBase+int64(i), s.RootID(), fmt.Sprintf("doc-%06d.txt", i), version, embeddingCatalogTime); err != nil {
				return err
			}
			mime := "text/plain"
			if err := insertContentVersionTx(ctx, tx, metadataContentVersion{VersionID: version, NodeID: nodeBase + int64(i),
				BlobHash: hash, Size: 32, MIMEType: &mime, RecordedAt: embeddingCatalogTime, NodeRevision: 1,
				IntroducedOperationID: version, TransitionKind: "content_create"}, postgres); err != nil {
				return err
			}
			if err := queueTextExtractionTx(ctx, tx, version, hash, mime); err != nil {
				return err
			}
			text := fmt.Sprintf("common invoice summary document %06d", i)
			vector := make([]float64, dimension)
			vector[0] = 1
			switch {
			case !inside:
				text += " ledgerterm ledgerterm ledgerterm ledgerterm ledgerterm ledgerterm"
			case i < top:
				text += " ledgerterm ledgerterm ledgerterm"
				vector[1] = 0.01 * float64(i+1)
			default:
				vector[1] = 0.5 + 0.5*float64(i%1000)/1000
			}
			if err := insertExtractedTextMetadata(ctx, tx, metadataExtractedText{
				BlobHash: hash, Extractor: "plain-text", ExtractorVersion: 1,
				Status: ExtractionOK, Attempts: 1, Text: &text, ExtractedAt: "2026-01-01T00:00:00.000000000Z",
			}, postgres); err != nil {
				return err
			}
			docs = append(docs, doc{version: version, hash: hash, vector: vector})
			if inside {
				f.fence = append(f.fence, version)
			}
		}
		if postgres {
			_, err := tx.ExecContext(ctx, `UPDATE node_allocation SET high_water=$1 WHERE singleton=1`, nodeBase+int64(total))
			return err
		}
		return nil
	}))
	_, err = s.MigrateLegacyPlainText(ctx)
	require.NoError(b, err)

	// Clone the published template rows for every other document.
	setSpace := f.record.VectorSpace.ID
	clone := newRowCloner(b, s, postgres)
	var sets []document.VectorSetV1
	var setIDs []string
	templateSet, _, err := document.DecodeVectorSetV1(f.record.VectorSet.Payload, document.VectorBounds{MaxRows: 100, MaxDimension: dimension, MaxBytes: len(f.record.VectorSet.Payload)})
	require.NoError(b, err)
	sets, setIDs = append(sets, templateSet), append(setIDs, f.record.VectorSet.ID)
	require.NoError(b, s.withStorageTx(ctx, func(tx *sql.Tx) error {
		inserts := clone.prepare(tx, f.record)
		defer inserts.close()
		for _, d := range docs {
			vectors, err := document.NewVectorSetV1(document.VectorSetV1Input{
				VectorSpaceFingerprint: setSpace, Metric: document.VectorMetricCosine,
				Normalization: document.VectorNormalizationNone, Dimension: dimension,
				InputKeys: []string{d.version}, InputChecksums: []string{d.hash}, Values: [][]float64{d.vector},
			})
			if err != nil {
				return err
			}
			payload, checksum, err := document.EncodeVectorSetV1(vectors)
			if err != nil {
				return err
			}
			sets, setIDs = append(sets, vectors), append(setIDs, checksum)
			manifest := embeddingVectorManifestChecksum([]EmbeddingVectorRowRecord{{RowID: d.version, InputID: d.version, Dimensions: dimension, Checksum: d.hash}})
			if err := inserts.add(ctx, tx, d.version, d.hash, checksum, manifest, payload); err != nil {
				return err
			}
		}
		return nil
	}))

	manifest, err := vectorindex.NewManifest(setIDs)
	require.NoError(b, err)
	index, err := vectorindex.BuildGeneration(manifest, sets, vectorindex.Options{})
	require.NoError(b, err)
	source, err := s.CaptureVectorIndexSource(ctx, setSpace)
	require.NoError(b, err)
	require.Len(b, source.Members, total)
	stored := vectorIndexGenerationFixture("large-fence", source, index.Bytes(), time.Now().UTC())
	stored.IndexManifestChecksum = index.Metadata().Manifest.Checksum
	stored.RowCount = index.Metadata().RowCount
	require.NoError(b, putVectorIndexGenerationForTest(b, s, stored))
	f.index = index
	require.Len(b, f.fence, MaxSearchSourceFenceIDs)
	return f
}

// rowCloner copies the template embedding rows, which the Store's own
// validators accepted, once per document with that document's identities.
type rowCloner struct {
	b        *testing.B
	s        *Store
	postgres bool
}

func newRowCloner(b *testing.B, s *Store, postgres bool) rowCloner {
	return rowCloner{b: b, s: s, postgres: postgres}
}

type clonedTable struct {
	name      string
	columns   []string
	template  []any
	statement *sql.Stmt
}

type rowInserts struct {
	cloner rowCloner
	tables map[string]*clonedTable
}

func (c rowCloner) prepare(tx *sql.Tx, record EmbeddingSetRecord) *rowInserts {
	c.b.Helper()
	ctx := c.b.Context()
	inserts := &rowInserts{cloner: c, tables: map[string]*clonedTable{}}
	for _, table := range []struct{ name, key, value string }{
		{"embedding_input_generations", "generation_id", record.InputGeneration.ID},
		{"embedding_generation_inputs", "generation_id", record.InputGeneration.ID},
		{"embedding_vector_sets", "vector_set_id", record.VectorSet.ID},
		{"embedding_vector_rows", "vector_set_id", record.VectorSet.ID},
		{"embedding_sets", "embedding_set_id", record.ID},
		{"embedding_heads", "embedding_set_id", record.ID},
	} {
		rows, err := tx.QueryContext(ctx, `SELECT * FROM `+table.name+` WHERE `+table.key+`=$1`, table.value)
		require.NoError(c.b, err)
		columns, err := rows.Columns()
		require.NoError(c.b, err)
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		require.True(c.b, rows.Next(), table.name)
		require.NoError(c.b, rows.Scan(pointers...))
		require.NoError(c.b, rows.Close())
		placeholders := make([]string, len(columns))
		for i := range placeholders {
			placeholders[i] = fmt.Sprintf("$%d", i+1)
		}
		statement, err := tx.PrepareContext(ctx, `INSERT INTO `+table.name+`(`+join(columns)+`) VALUES(`+join(placeholders)+`)`)
		require.NoError(c.b, err)
		inserts.tables[table.name] = &clonedTable{name: table.name, columns: columns, template: values, statement: statement}
	}
	return inserts
}

func join(values []string) string {
	var out string
	for i, value := range values {
		if i != 0 {
			out += ","
		}
		out += value
	}
	return out
}

func (r *rowInserts) close() {
	for _, table := range r.tables {
		require.NoError(r.cloner.b, table.statement.Close())
	}
}

// add inserts one document's rows. Identities derive from the version.
func (r *rowInserts) add(ctx context.Context, tx *sql.Tx, version, hash, vectorSet, manifest string, payload []byte) error {
	postgres := r.cloner.postgres
	generation := testSHA256([]byte(version + "generation"))
	setID := testSHA256([]byte(version + "set"))
	payloadHash := testSHA256(payload)
	if _, err := tx.ExecContext(ctx, `INSERT INTO blobs(hash,size,created_at) VALUES($1,$2,'2026-01-01') ON CONFLICT(hash) DO NOTHING`, payloadHash, int64(len(payload))); err != nil {
		return err
	}
	overrides := map[string]map[string]any{
		"embedding_input_generations": {"generation_id": generation, "generation_checksum": hash, "source_version_id": version},
		"embedding_generation_inputs": {"generation_id": generation, "input_id": storedString(postgres, version), "input_order": int64(0), "rendered_checksum": hash},
		"embedding_vector_sets": {"vector_set_id": vectorSet, "payload_blob_hash": payloadHash, "payload_size": int64(len(payload)),
			"payload_checksum": vectorSet, "manifest_checksum": manifest, "row_count": int64(1)},
		"embedding_vector_rows": {"vector_set_id": vectorSet, "row_id": storedString(postgres, version), "row_order": int64(0),
			"input_id": storedString(postgres, version), "checksum": hash},
		"embedding_sets":  {"embedding_set_id": setID, "content_version_id": version, "input_generation_id": generation, "vector_set_id": vectorSet},
		"embedding_heads": {"content_version_id": version, "embedding_set_id": setID},
	}
	for _, name := range []string{"embedding_input_generations", "embedding_generation_inputs", "embedding_vector_sets",
		"embedding_vector_rows", "embedding_sets", "embedding_heads"} {
		table := r.tables[name]
		args := slices.Clone(table.template)
		for i, column := range table.columns {
			if value, ok := overrides[name][column]; ok {
				args[i] = value
			}
		}
		if _, err := tx.StmtContext(ctx, table.statement).ExecContext(ctx, args...); err != nil {
			return fmt.Errorf("cloning %s: %w", name, err)
		}
	}
	return nil
}
