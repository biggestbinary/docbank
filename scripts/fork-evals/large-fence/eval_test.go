//go:build docbank_eval

// Package largefenceeval measures one lexical search fenced to a version list
// above 4,096 entries, black-box, against a built docbank binary.
//
// The synthetic vault holds 27,000 qualified documents, 1,000 unqualified
// documents, and 500 qualified documents whose file later received a
// replacement version that is not qualified. The fence names exactly the
// qualified versions: the 27,000 originals (including the 500 retained
// versions). Every document has the same length. The query term occurs 40 down
// to 21 times in the 20 documents that should rank first, spread over every
// shard, and once to three times elsewhere. Unqualified documents and the 500
// replacement versions repeat the term 60 times, so any leak ranks first.
//
// The eval records:
//
//   - whether one request with the whole fence succeeds, and its status;
//   - the sharded workaround a client needs under a 4,096-version cap: one
//     request per shard, merged two ways. A lexical-only search fuses a single
//     lane, so the fused "score" is only 1/(60+rank) inside one shard: every
//     shard's best hit ties, and a merge by that score cannot order shards.
//     The raw "lexical_score" (BM25) is the only comparable value, so it is
//     merged too and reported as the better workaround;
//   - for each way of asking, how many of the true top 20 it returns (recall)
//     and how many sit at their true rank (rank_exact);
//   - leaked hits: results outside the fence, replacement versions included;
//   - latency p50 and p95 of the single request and of each sharded set.
//
// Every document is indexed before a measurement starts: the eval searches
// each seeded, unqualified and replacement version through a fence naming only
// that version, until the search returns it, so no upload order is assumed.
// Semantic and hybrid lanes need embeddings for the whole vault, which a
// stand-in embedder would take hours to build at this size, so they are not
// measured here; BenchmarkLargeFenceLanes in internal/store covers them.
//
// A binary with the 4,096 cap rejects the single request with HTTP 422. All
// words are made-up syllables from this file, so no private data is involved.
// The vault is built through the upload API, so a run takes several minutes.
// EVAL_FENCE_DOCS (default 27000) scales the qualified population and
// EVAL_UNQUALIFIED (default 1000) the unqualified one.
//
//	EVAL_LABEL=after  EVAL_OUT=after.json  go test -timeout 60m -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/large-fence
//	EVAL_LABEL=before EVAL_OUT=before.json EVAL_BIN=/path/to/base/docbank go test -timeout 60m -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/large-fence
//	go run -tags docbank_eval ./scripts/fork-evals/internal/evalkit/cmd/evalcompare before.json after.json
//
// RESULTS.md holds the committed before/after summary. Latency varies per
// machine; compare the two runs from one machine.
package largefenceeval

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

const (
	profile            = "local-text"
	defaultDocs        = 27000
	defaultUnqualified = 1000
	replaced           = 500
	shardSize          = 4096
	topK               = 20
	waitBudget         = 120 * time.Minute
	requestBudget      = 5 * time.Minute
	repeats            = 5
	query              = "zorvan"
	padding            = 80
)

var syllables = []string{"bar", "dol", "fen", "gar", "hul", "jin", "kep", "lom", "nar", "pel", "qui", "ros", "sul", "tam", "vor", "wex"}

// unique returns a made-up word that is distinct for every i.
func unique(prefix string, i int) string {
	var b strings.Builder
	b.WriteString(prefix)
	for n := i + 1; n > 0; n /= 16 {
		b.WriteString(syllables[n%16])
	}
	return b.String()
}

// text has exactly padding+1 words: tf occurrences of the query, then fillers.
func text(tf int, label string, i int) string {
	words := make([]string, 0, padding+1)
	for range tf {
		words = append(words, query)
	}
	for len(words) < padding {
		words = append(words, "filler")
	}
	words = append(words, unique(label, i))
	return strings.Join(words, " ")
}

type doc struct {
	name        string
	tf          int
	id, revised int64
	v1, v2      string
}

type env struct {
	t     *testing.T
	ctx   context.Context
	d     *evalkit.Daemon
	vault string
}

func (e *env) call(method, path string, body any, headers map[string]string) (int, string) {
	status, raw, err := e.d.HTTP(e.ctx, method, path, body, headers)
	require.NoError(e.t, err)
	return status, raw
}

type hit struct {
	Version string   `json:"content_version_id"`
	Score   float64  `json:"score"`
	BM25    *float64 `json:"lexical_score"`
	Rank    int      `json:"rank"`
}

func (e *env) search(ids []string) (int, []hit, float64) {
	body := map[string]any{"query": query, "mode": "lexical", "profile": profile, "limit": 100,
		"fence": map[string]any{"vault_uid": e.vault, "content_version_ids": ids}}
	started := time.Now()
	status, raw := e.call(http.MethodPost, "/api/v1/search", body, nil)
	elapsed := float64(time.Since(started).Microseconds()) / 1000
	var report struct {
		Results []hit `json:"results"`
	}
	if status == http.StatusOK {
		require.NoError(e.t, json.Unmarshal([]byte(raw), &report))
	}
	return status, report.Results, elapsed
}

// sharded is the client-side workaround under a 4,096-version cap. It returns
// every shard's hits and the total request time.
func (e *env) sharded(ids []string) ([]hit, float64) {
	var all []hit
	var elapsed float64
	for start := 0; start < len(ids); start += shardSize {
		status, hits, took := e.search(ids[start:min(start+shardSize, len(ids))])
		require.Equal(e.t, http.StatusOK, status)
		all, elapsed = append(all, hits...), elapsed+took
	}
	return all, elapsed
}

// mergeBy orders hits by a key, best first. A stable sort keeps shard order
// for equal keys, as a client merging by that key would.
func mergeBy(hits []hit, key func(hit) float64) []hit {
	merged := slices.Clone(hits)
	slices.SortStableFunc(merged, func(a, b hit) int {
		switch {
		case key(a) > key(b):
			return -1
		case key(a) < key(b):
			return 1
		}
		return 0
	})
	return merged
}

func fused(h hit) float64 { return h.Score }
func bm25(h hit) float64 {
	if h.BM25 == nil {
		return 0
	}
	return *h.BM25
}

// ties counts adjacent top-k hits whose merge key is equal.
func ties(hits []hit, key func(hit) float64) float64 {
	var n float64
	for i := 1; i < min(len(hits), topK); i++ {
		if key(hits[i]) == key(hits[i-1]) {
			n++
		}
	}
	return n
}

// indexed waits until every version is searchable in the exact way the
// measurement searches it: a fence naming that one version returns it for the
// query. This replaces upload-order sentinels, which prove nothing about the
// versions uploaded before them. It runs a few requests at once.
func (e *env) indexed(ctx context.Context, what string, ids []string) {
	const workers = 8
	var (
		wg     sync.WaitGroup
		next   atomic.Int64
		failed atomic.Value
	)
	for range workers {
		wg.Go(func() {
			for failed.Load() == nil {
				index := int(next.Add(1)) - 1
				if index >= len(ids) {
					return
				}
				err := evalkit.WaitFor(ctx, what, func() bool {
					status, raw, err := e.d.HTTP(ctx, http.MethodPost, "/api/v1/search", map[string]any{
						"query": query, "mode": "lexical", "profile": profile, "limit": 1,
						"fence": map[string]any{"vault_uid": e.vault, "content_version_ids": []string{ids[index]}}}, nil)
					return err == nil && status == http.StatusOK && strings.Contains(raw, ids[index])
				})
				if err != nil {
					failed.CompareAndSwap(nil, err)
				}
			}
		})
	}
	wg.Wait()
	if err, _ := failed.Load().(error); err != nil {
		require.NoError(e.t, err)
	}
}

func (e *env) upload(name, content string) {
	status, raw, err := e.d.Upload(e.ctx, name, content, nil)
	require.NoError(e.t, err)
	require.Contains(e.t, []int{http.StatusOK, http.StatusCreated}, status, "upload %s: %s", name, raw)
}

func (e *env) replace(d *doc, content string) string {
	data := []byte(content)
	sum := sha256.Sum256(data)
	status, raw := e.call(http.MethodPut, fmt.Sprintf("/api/v1/nodes/%d/content", d.id), data, map[string]string{
		"If-Match": strconv.Quote(strconv.FormatInt(d.revised, 10)), "Content-Type": "text/plain",
		"X-Docbank-Blob-Hash": hex.EncodeToString(sum[:]), "X-Docbank-Blob-Size": strconv.Itoa(len(data))})
	require.Equal(e.t, http.StatusOK, status, raw)
	var out struct {
		Version struct {
			ID string `json:"id"`
		} `json:"version"`
	}
	require.NoError(e.t, json.Unmarshal([]byte(raw), &out))
	return out.Version.ID
}

// unqualifiedCount is the number of unqualified documents. EVAL_UNQUALIFIED
// scales it, so a smoke run need not upload the full default.
func unqualifiedCount() int {
	if value := os.Getenv("EVAL_UNQUALIFIED"); value != "" {
		if n, err := strconv.Atoi(value); err == nil && n >= 1 {
			return n
		}
	}
	return defaultUnqualified
}

func docCount() int {
	if value := os.Getenv("EVAL_FENCE_DOCS"); value != "" {
		n, err := strconv.Atoi(value)
		if err == nil && n >= 2*topK {
			return n
		}
	}
	return defaultDocs
}

func TestEval(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Minute)
	defer cancel()
	total, unqualified := docCount(), unqualifiedCount()
	d := evalkit.NewDaemon(t, evalkit.Binary(t), evalkit.DaemonOptions{})
	d.ServeEmbedder(t) // a synthetic stand-in: no model install or download
	require.NoError(t, d.Start(ctx))
	e := &env{t: t, ctx: ctx, d: d}

	// Qualified documents: the first topK carry the strongest query signal,
	// spread by stride so every shard holds some.
	stride := total / topK
	docs := make([]*doc, total)
	for i := range docs {
		tf := 1 + i%3
		if i%stride == 0 && i/stride < topK {
			tf = 40 - i/stride
		}
		docs[i] = &doc{name: fmt.Sprintf("q-%06d.txt", i), tf: tf}
		e.upload(docs[i].name, text(tf, "qual", i))
	}
	for i := range unqualified {
		e.upload(fmt.Sprintf("u-%06d.txt", i), text(60, "unqual", i))
	}
	t.Logf("uploaded %d documents", total+unqualified)
	started := time.Now()
	out, err := d.CLI(ctx, "processing", "local", "--server", "local")
	require.NoError(t, err, out)
	require.NoError(t, d.Refresh(ctx))
	waitCtx, cancel := context.WithTimeout(ctx, waitBudget)
	defer cancel()
	_, raw, err := d.HTTP(ctx, http.MethodGet, "/api/v1/vault", nil, nil)
	require.NoError(t, err)
	var vault struct {
		ID string `json:"vault_id"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &vault))
	e.vault = vault.ID

	currentVersion := func(name string) (int64, int64, string) {
		_, raw := e.call(http.MethodGet, "/api/v1/path?path="+url.QueryEscape("/eval/"+name), nil, nil)
		var node struct {
			ID       int64  `json:"id"`
			Revision int64  `json:"revision"`
			Current  string `json:"current_version_id"`
		}
		require.NoError(t, json.Unmarshal([]byte(raw), &node))
		return node.ID, node.Revision, node.Current
	}
	var others []string
	for i := range unqualified {
		_, _, version := currentVersion(fmt.Sprintf("u-%06d.txt", i))
		others = append(others, version)
	}
	fence := make([]string, 0, total)
	for _, doc := range docs {
		doc.id, doc.revised, doc.v1 = currentVersion(doc.name)
		fence = append(fence, doc.v1)
	}
	e.indexed(waitCtx, "every seeded version searchable", append(slices.Clone(fence), others...))
	t.Logf("seeded versions indexed in %s", time.Since(started).Round(time.Second))
	// Replace a spread of qualified, low-ranking documents with a
	// stronger unqualified version. The fence keeps naming the retained v1.
	var replacements []string
	for i := range min(replaced, total/10) {
		doc := docs[i*10+1]
		if doc.tf > 3 || doc.v2 != "" {
			continue
		}
		doc.v2 = e.replace(doc, text(60, "repl", i))
		replacements = append(replacements, doc.v2)
	}
	require.NotEmpty(t, replacements)
	slices.Sort(fence)
	member := make(map[string]bool, len(fence))
	for _, id := range fence {
		member[id] = true
	}
	e.indexed(waitCtx, "every replacement version searchable", replacements)
	t.Logf("replacement versions indexed in %s", time.Since(started).Round(time.Second))

	truth := make([]string, topK)
	for i := range topK {
		truth[i] = docs[i*stride].v1
	}
	score := func(hits []hit) (recall, exact, leaked float64) {
		for i, h := range hits {
			if !member[h.Version] {
				leaked++
			}
			if i < topK {
				if slices.Contains(truth, h.Version) {
					recall++
				}
				if truth[i] == h.Version {
					exact++
				}
			}
		}
		return recall, exact, leaked
	}

	result := evalkit.NewResult()
	single := result.Group("single request with the whole fence")
	single["fence_versions"] = float64(len(fence))
	status, hits, _ := e.search(fence)
	single["http_status"] = float64(status)
	single["succeeded"] = evalkit.Bool(status == http.StatusOK)
	var singleLatency []float64
	if status == http.StatusOK {
		single["recall_at_20"], single["rank_exact_at_20"], single["leaked_hits"] = score(hits)
		for range repeats {
			_, _, took := e.search(fence)
			singleLatency = append(singleLatency, took)
		}
		single["latency_p50_ms"] = evalkit.Round(evalkit.Percentile(singleLatency, 0.50))
		single["latency_p95_ms"] = evalkit.Round(evalkit.Percentile(singleLatency, 0.95))
	}
	all, _ := e.sharded(fence)
	requests := float64((len(fence) + shardSize - 1) / shardSize)
	for _, way := range []struct {
		name string
		key  func(hit) float64
	}{
		{"client-side sharding merged by fused score (1/(60+rank))", fused},
		{"client-side sharding merged by lexical_score (BM25)", bm25},
	} {
		group := result.Group(way.name)
		merged := mergeBy(all, way.key)
		group["requests"] = requests
		group["recall_at_20"], group["rank_exact_at_20"], group["leaked_hits"] = score(merged)
		group["tied_adjacent_in_top_20"] = ties(merged, way.key)
		var latency []float64
		for range repeats {
			_, took := e.sharded(fence)
			latency = append(latency, took)
		}
		group["latency_p50_ms"] = evalkit.Round(evalkit.Percentile(latency, 0.50))
		group["latency_p95_ms"] = evalkit.Round(evalkit.Percentile(latency, 0.95))
		require.Zero(t, group["leaked_hits"], "a fence must never return a version outside it")
	}
	result.Report(t)

	if !evalkit.Legacy() {
		require.InDelta(t, http.StatusOK, single["http_status"], 0, "one request must accept the whole fence")
		require.InDelta(t, topK, single["recall_at_20"], 0, "the fenced top 20 must be the true top 20")
		require.InDelta(t, topK, single["rank_exact_at_20"], 0, "the fenced top 20 must be in true rank order")
		require.Zero(t, single["leaked_hits"])
	}
}
