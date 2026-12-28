package processing

import (
	"encoding/json/v2"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/plaintext"
	"go.kenn.io/docbank/internal/store"
)

// BenchmarkFencedLexicalSearch measures a keyword search whose fence names
// every version of a large synthetic vault (27,466 plain-text documents). The
// documents draw words from a Zipf vocabulary, and each of 64 queries takes
// three words from one document, so the mix holds rare and common terms. It
// reports the median and 95th percentile of one search next to ns/op, and the
// time to check coverage of the whole fence 256 versions at a time, as an
// absence answer does. Seeding takes about a minute; run it on request:
//
//	go test -tags fts5 ./internal/processing -run '^$' -bench FencedLexicalSearch
func BenchmarkFencedLexicalSearch(b *testing.B) {
	const documents = 27466
	fixture := newPublicationFixture(b)
	provider, err := plaintext.New(plaintext.Profile{MaxDocumentBytes: 1 << 20})
	require.NoError(b, err)
	stored := workerProcessingProfile(b, provider.Descriptor())
	var portable document.ProcessingProfileV1
	require.NoError(b, json.Unmarshal(stored.CanonicalProfile, &portable))
	portable.Rendition.TrustBoundary = string(provider.Descriptor().TrustBoundary)
	service := mustService(b, ServiceConfig{Catalog: fixture.catalog, Blobs: fixture.blobs, Gate: newWorkerTestGate(),
		SpoolDirectory: b.TempDir(), Profiles: map[string]ProfileConfig{"private": {Profile: portable, RenditionProvider: provider}}})

	// The vocabulary is synthetic and seeded, so every run searches the same vault.
	rng := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // reproducible benchmark data, not a secret
	zipf := rand.NewZipf(rng, 1.1, 8, 20000)
	ids := make([]string, documents)
	var queries []string
	for i := range documents {
		words := make([]string, 30+rng.IntN(400))
		for j := range words {
			words[j] = fmt.Sprintf("w%05d", zipf.Uint64())
		}
		hash := fmt.Sprintf("%064x", i+1)
		node := mustFile(b, fixture.catalog, fixture.catalog.RootID(), fmt.Sprintf("doc-%05d.txt", i), hash, 64, "text/plain")
		ids[i] = node.CurrentVersionID
		require.NoError(b, fixture.catalog.RecordExtraction(b.Context(), store.ExtractionResult{BlobHash: hash,
			Extractor: "plain-text", ExtractorVersion: 1, Status: store.ExtractionOK, Text: strings.Join(words, " ")}))
		if i%429 == 0 {
			queries = append(queries, strings.Join(slices.Compact(slices.Sorted(slices.Values(words[:3]))), " "))
		}
	}
	_, err = fixture.catalog.MigrateLegacyPlainText(b.Context())
	require.NoError(b, err)
	fence := SourceFence{VaultUID: fixture.catalog.VaultID(), ContentVersionIDs: ids}

	var times []time.Duration
	b.ResetTimer()
	for b.Loop() {
		for _, query := range queries {
			start := time.Now()
			report := mustSearch(b, service, SearchRequest{Query: query, Mode: "lexical", Profile: "private",
				Limit: 10, Granularity: "section", Fence: fence})
			times = append(times, time.Since(start))
			require.NotEmpty(b, report.Results, query)
		}
	}
	slices.Sort(times)
	b.ReportMetric(float64(times[len(times)/2].Microseconds())/1000, "p50-ms")
	b.ReportMetric(float64(times[len(times)*95/100].Microseconds())/1000, "p95-ms")

	start := time.Now()
	for from := 0; from < len(ids); from += 256 {
		_, err := service.Coverage(b.Context(), "private", SourceFence{VaultUID: fence.VaultUID,
			ContentVersionIDs: ids[from:min(from+256, len(ids))]})
		require.NoError(b, err)
	}
	b.ReportMetric(float64(time.Since(start).Milliseconds()), "coverage-ms")
}
