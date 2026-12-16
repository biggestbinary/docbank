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
//     request per shard, results merged by the reported score;
//   - for each way of asking, how many of the true top 20 it returns (recall)
//     and how many sit at their true rank (rank_exact);
//   - leaked hits: results outside the fence, replacement versions included;
//   - latency p50 and p95 of the single request and of the sharded set.
//
// A binary with the 4,096 cap rejects the single request with HTTP 422. All
// words are made-up syllables from this file, so no private data is involved.
// The vault is built through the upload API, so a run takes several minutes.
// EVAL_FENCE_DOCS (default 27000) scales the qualified population.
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
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

const (
	profile       = "local-text"
	defaultDocs   = 27000
	unqualified   = 1000
	replaced      = 500
	shardSize     = 4096
	topK          = 20
	waitBudget    = 50 * time.Minute
	requestBudget = 5 * time.Minute
	repeats       = 5
	query         = "zorvan"
	padding       = 80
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
	Version string  `json:"content_version_id"`
	Score   float64 `json:"score"`
	Rank    int     `json:"rank"`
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

// sharded is the client-side workaround under a 4,096-version cap.
func (e *env) sharded(ids []string) ([]hit, float64) {
	var merged []hit
	var elapsed float64
	for start := 0; start < len(ids); start += shardSize {
		status, hits, took := e.search(ids[start:min(start+shardSize, len(ids))])
		require.Equal(e.t, http.StatusOK, status)
		merged, elapsed = append(merged, hits...), elapsed+took
	}
	slices.SortStableFunc(merged, func(a, b hit) int {
		switch {
		case a.Score > b.Score:
			return -1
		case a.Score < b.Score:
			return 1
		}
		return 0
	})
	return merged, elapsed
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
	total := docCount()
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
	// Lexical search needs only the text rendition, not the embedding backlog.
	for _, probe := range []string{unique("qual", total-1), unique("unqual", unqualified-1)} {
		require.NoError(t, evalkit.WaitFor(waitCtx, "lexical index of "+probe, func() bool {
			status, raw := e.call(http.MethodPost, "/api/v1/search", map[string]any{"query": probe, "mode": "lexical",
				"profile": profile, "limit": 1, "scope": map[string]any{"kind": "all_live"}}, nil)
			return status == http.StatusOK && strings.Contains(raw, `"content_version_id"`)
		}))
	}
	t.Logf("lexical index ready in %s", time.Since(started).Round(time.Second))
	_, raw, err := d.HTTP(ctx, http.MethodGet, "/api/v1/vault", nil, nil)
	require.NoError(t, err)
	var vault struct {
		ID string `json:"vault_id"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &vault))
	e.vault = vault.ID

	fence := make([]string, 0, total)
	for _, doc := range docs {
		_, raw := e.call(http.MethodGet, "/api/v1/path?path="+url.QueryEscape("/eval/"+doc.name), nil, nil)
		var node struct {
			ID       int64  `json:"id"`
			Revision int64  `json:"revision"`
			Current  string `json:"current_version_id"`
		}
		require.NoError(t, json.Unmarshal([]byte(raw), &node))
		doc.id, doc.revised, doc.v1 = node.ID, node.Revision, node.Current
		fence = append(fence, doc.v1)
	}
	// Replace a spread of qualified, low-ranking documents with a
	// stronger unqualified version. The fence keeps naming the retained v1.
	lastReplacement := ""
	for i := 0; i < min(replaced, total/10); i++ {
		doc := docs[i*10+1]
		if doc.tf > 3 || doc.v2 != "" {
			continue
		}
		doc.v2 = e.replace(doc, text(60, "repl", i))
		lastReplacement = unique("repl", i)
	}
	slices.Sort(fence)
	member := make(map[string]bool, len(fence))
	for _, id := range fence {
		member[id] = true
	}
	// The index catches up with the last replacement.
	require.NotEmpty(t, lastReplacement)
	require.NoError(t, evalkit.WaitFor(waitCtx, "replacement versions indexed", func() bool {
		status, raw := e.call(http.MethodPost, "/api/v1/search", map[string]any{"query": lastReplacement, "mode": "lexical",
			"profile": profile, "limit": 1, "scope": map[string]any{"kind": "all_live"}}, nil)
		return status == http.StatusOK && strings.Contains(raw, `"content_version_id"`)
	}))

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
	workaround := result.Group("client-side sharding in 4096-version requests")
	merged, _ := e.sharded(fence)
	workaround["requests"] = float64((len(fence) + shardSize - 1) / shardSize)
	workaround["recall_at_20"], workaround["rank_exact_at_20"], workaround["leaked_hits"] = score(merged)
	var shardedLatency []float64
	for range repeats {
		_, took := e.sharded(fence)
		shardedLatency = append(shardedLatency, took)
	}
	workaround["latency_p50_ms"] = evalkit.Round(evalkit.Percentile(shardedLatency, 0.50))
	workaround["latency_p95_ms"] = evalkit.Round(evalkit.Percentile(shardedLatency, 0.95))
	result.Report(t)

	require.Zero(t, workaround["leaked_hits"], "a fence must never return a version outside it")
	if !evalkit.Legacy() {
		require.Equal(t, float64(http.StatusOK), single["http_status"], "one request must accept the whole fence")
		require.InDelta(t, topK, single["recall_at_20"], 0, "the fenced top 20 must be the true top 20")
		require.InDelta(t, topK, single["rank_exact_at_20"], 0, "the fenced top 20 must be in true rank order")
		require.Zero(t, single["leaked_hits"])
	}
}
