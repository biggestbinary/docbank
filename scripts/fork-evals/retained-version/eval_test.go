//go:build docbank_eval

// Package retainedversioneval measures fenced reads of a retained, non-current
// version of a live file, black-box, against a built docbank binary.
//
// Each of 12 synthetic documents is processed as version 1 (reviewed) and then
// replaced by version 2 (unreviewed). The eval reads version 1 through every
// fenced operation and counts the reads that fail: fence resolution, fenced
// search, coverage, as_of validity, rendition select, window and text,
// document summary, plan then start of processing (which must list and run no
// embedding stage), and the MCP search_documents, answer_question and
// get_document tools. It also counts unfenced (all_live) results that name
// version 1, which must stay 0, and records fenced search latency p50 and p95.
// All words are made-up syllables from this file. A stand-in embedding server
// replaces the shared one, so no model, download, network or private data is
// involved.
//
//	EVAL_LABEL=after  EVAL_OUT=after.json  go test -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/retained-version
//	EVAL_LABEL=before EVAL_OUT=before.json EVAL_BIN=/path/to/base/docbank go test -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/retained-version
//	go run -tags docbank_eval ./scripts/fork-evals/internal/evalkit/cmd/evalcompare before.json after.json
//
// RESULTS.md holds the committed before/after summary. Latency varies per
// machine; compare the two runs from one machine.
package retainedversioneval

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

const (
	profile    = "local-text"
	documents  = 12
	waitBudget = 120 * time.Second
)

var operations = []string{"fence_resolve", "search", "coverage", "as_of_validity", "rendition_select",
	"rendition_window", "rendition_text", "document_summary", "mcp_search_documents",
	"mcp_answer_question", "mcp_get_document", "processing_plan", "processing_start"}

var syllables = []string{"bar", "dol", "fen", "gar", "hul", "jin", "kep", "lom", "nar", "pel", "qui", "ros", "sul", "tam", "vor", "wex"}

func word(prefix string, i int) string {
	return prefix + syllables[i%16] + syllables[(i/16+i)%16] + syllables[(i*7+3)%16]
}

// doc is one document across its two versions.
type doc struct {
	name, one, two string // name, version-1 word, version-2 word
	id, revision   int64
	path           string
	v1, v2         string
	v1Revision     int64
	blobHash       string
	size           int64
}

func (d *doc) text1() string {
	return fmt.Sprintf("reviewed synthetic note %s about topic %s", d.one, d.name)
}
func (d *doc) text2() string {
	return fmt.Sprintf("unreviewed synthetic draft %s about topic %s", d.two, d.name)
}

type env struct {
	t     *testing.T
	ctx   context.Context
	d     *evalkit.Daemon
	vault string
}

// call sends one request and returns the status and decoded JSON object.
func (e *env) call(method, path string, body any, headers map[string]string) (int, map[string]any, string) {
	status, raw, err := e.d.HTTP(e.ctx, method, path, body, headers)
	require.NoError(e.t, err)
	var out map[string]any
	_ = json.Unmarshal([]byte(raw), &out)
	return status, out, raw
}

func ok(status int) bool { return status >= 200 && status < 300 }

func results(body map[string]any) []map[string]any {
	items, _ := body["results"].([]any)
	var out []map[string]any
	for _, item := range items {
		if m, isMap := item.(map[string]any); isMap {
			out = append(out, m)
		}
	}
	return out
}

func names(body map[string]any, version string) bool {
	for _, r := range results(body) {
		if r["content_version_id"] == version {
			return true
		}
	}
	return false
}

func (e *env) search(query string, extra map[string]any) (int, map[string]any) {
	body := map[string]any{"query": query, "mode": "lexical", "profile": profile, "limit": 10}
	maps.Copy(body, extra)
	status, out, _ := e.call(http.MethodPost, "/api/v1/search", body, nil)
	return status, out
}

func allLive() map[string]any { return map[string]any{"scope": map[string]any{"kind": "all_live"}} }

func str(m map[string]any, key string) string { s, _ := m[key].(string); return s }
func num(m map[string]any, key string) int64  { f, _ := m[key].(float64); return int64(f) }

func (e *env) prepare(docs []*doc) {
	for _, d := range docs {
		e.d.MustUpload(e.t, d.name, d.text1())
	}
	out, err := e.d.CLI(e.ctx, "processing", "local", "--server", "local")
	require.NoError(e.t, err, out)
	require.NoError(e.t, e.d.Refresh(e.ctx))
	waitCtx, cancel := context.WithTimeout(e.ctx, waitBudget)
	defer cancel()
	require.NoError(e.t, evalkit.WaitFor(waitCtx, "index build", func() bool {
		_, err := os.Stat(filepath.Join(e.d.Home, "local-text.covered"))
		return err == nil
	}))
	for _, d := range docs {
		require.NoError(e.t, evalkit.WaitFor(waitCtx, "version 1 of "+d.name, func() bool {
			status, body := e.search(d.one, allLive())
			return ok(status) && len(results(body)) > 0
		}))
	}
	for _, d := range docs {
		_, node, _ := e.call(http.MethodGet, "/api/v1/path?path="+url.QueryEscape("/eval/"+d.name), nil, nil)
		d.id, d.revision, d.v1 = num(node, "id"), num(node, "revision"), str(node, "current_version_id")
		d.path, d.blobHash, d.size = "/eval/"+d.name, str(node, "blob_hash"), num(node, "size")
		d.v2 = e.replace(d)
		_, versions, _ := e.call(http.MethodGet, fmt.Sprintf("/api/v1/nodes/%d/versions", d.id), nil, nil)
		items, _ := versions["items"].([]any)
		for _, item := range items {
			if m, isMap := item.(map[string]any); isMap && str(m, "id") == d.v1 {
				d.v1Revision = num(m, "node_revision")
			}
		}
	}
	for _, d := range docs { // let the index catch up with every replacement
		require.NoError(e.t, evalkit.WaitFor(waitCtx, "version 2 of "+d.name, func() bool {
			status, body := e.search(d.two, allLive())
			return ok(status) && names(body, d.v2)
		}))
	}
}

func (e *env) replace(d *doc) string {
	content := []byte(d.text2())
	sum := sha256.Sum256(content)
	status, body, raw := e.call(http.MethodPut, fmt.Sprintf("/api/v1/nodes/%d/content", d.id), content, map[string]string{
		"If-Match": strconv.Quote(strconv.FormatInt(d.revision, 10)), "Content-Type": "text/plain",
		"X-Docbank-Blob-Hash": hex.EncodeToString(sum[:]), "X-Docbank-Blob-Size": strconv.Itoa(len(content))})
	require.Equal(e.t, http.StatusOK, status, raw)
	version, _ := body["version"].(map[string]any)
	return str(version, "id")
}

// tool calls an MCP tool, retrying while the embedded index rebuilds.
func (e *env) tool(m *evalkit.MCP, name string, arguments map[string]any) map[string]any {
	ctx, cancel := context.WithTimeout(e.ctx, 30*time.Second)
	defer cancel()
	var content map[string]any
	var failed bool
	// WaitFor polls the call on the eval kit's clock until the index is ready.
	_ = evalkit.WaitFor(ctx, "index ready", func() bool {
		result, err := m.Call("tools/call", map[string]any{"name": name, "arguments": arguments})
		if err != nil {
			content, failed = nil, true
			return true
		}
		content, _ = result["structuredContent"].(map[string]any)
		failed, _ = result["isError"].(bool)
		return !failed || (content["code"] != "index_unavailable" && content["code"] != "stale_index")
	})
	if failed {
		return nil
	}
	return content
}

// read tries every fenced operation against version 1 and reports which worked.
func (e *env) read(m *evalkit.MCP, d *doc) (map[string]bool, float64) {
	got := map[string]bool{}
	fence := map[string]any{"vault_uid": e.vault, "content_version_ids": []string{d.v1}}
	status, _, _ := e.call(http.MethodPost, "/api/v1/processing/source-fences/resolve", map[string]any{"content_version_ids": []string{d.v1}}, nil)
	got["fence_resolve"] = ok(status)
	started := time.Now()
	status, body := e.search(d.one, map[string]any{"fence": fence})
	elapsed := float64(time.Since(started).Microseconds()) / 1000
	got["search"] = ok(status) && names(body, d.v1)
	status, body = e.search(d.one, map[string]any{"fence": fence, "as_of": "2026-01-01"})
	got["as_of_validity"] = ok(status) && names(body, d.v1)
	status, cov, _ := e.call(http.MethodGet, fmt.Sprintf("/api/v1/coverage?profile=%s&vault_uid=%s&content_version_id=%s", profile, e.vault, d.v1), nil, nil)
	renditions, _ := cov["renditions"].(map[string]any)
	got["coverage"] = ok(status) && num(renditions, "complete") == 1
	status, _, raw := e.call(http.MethodPost, "/api/v1/renditions/select", map[string]any{
		"selector": map[string]any{"node_id": d.id, "content_version_id": d.v1, "profile": profile}, "max_bytes": 1 << 20}, nil)
	got["rendition_select"] = ok(status) && strings.Contains(raw, d.one)
	status, summaries, _ := e.call(http.MethodPost, "/api/v1/documents/resolve", map[string]any{
		"identities": []any{map[string]any{"node_id": d.id, "content_version_id": d.v1, "path": d.path}}}, nil)
	items, _ := summaries["items"].([]any)
	got["document_summary"] = ok(status) && len(items) > 0
	if len(items) > 0 {
		first, _ := items[0].(map[string]any)
		active, _ := first["active_renditions"].([]any)
		if len(active) > 0 {
			rendition, _ := active[0].(map[string]any)
			status, win, _ := e.call(http.MethodPost, "/api/v1/renditions/windows", map[string]any{
				"vault_id": e.vault, "node_id": d.id, "content_version_id": d.v1,
				"attachment_id": str(rendition, "attachment_id"), "max_chars": 2000}, nil)
			got["rendition_window"] = ok(status) && strings.Contains(str(win, "text"), d.one)
		}
	}
	status, text, _ := e.call(http.MethodPost, "/api/v1/renditions/text", map[string]any{
		"node_id": d.id, "revision": d.v1Revision, "version_id": d.v1, "blob_hash": d.blobHash, "size": d.size, "profile": profile}, nil)
	got["rendition_text"] = ok(status) && str(text, "state") == "ready"
	found := e.tool(m, "search_documents", map[string]any{"query": d.one, "content_version_ids": []string{d.v1}, "profile": profile, "mode": "lexical"})
	got["mcp_search_documents"] = found != nil && names(found, d.v1)
	answer := e.tool(m, "answer_question", map[string]any{"question": d.one, "content_version_ids": []string{d.v1}, "profile": profile})
	passages, _ := answer["passages"].([]any)
	got["mcp_answer_question"] = answer != nil && len(passages) > 0
	document := e.tool(m, "get_document", map[string]any{"node_id": d.id, "content_version_id": d.v1})
	got["mcp_get_document"] = document != nil && str(document, "content_version_id") == d.v1
	e.process(d, got)
	return got, elapsed
}

// process plans and starts processing of version 1. A retained version has no
// embedding stage, so the plan lists none and the job starts none.
func (e *env) process(d *doc, got map[string]bool) {
	selector := map[string]any{"node_id": d.id, "content_version_id": d.v1, "profile": profile}
	status, plan, _ := e.call(http.MethodPost, "/api/v1/processing/plans", map[string]any{"selector": selector}, nil)
	flow, _ := plan["flow"].([]any)
	embedding := false
	for _, hop := range flow {
		if m, isMap := hop.(map[string]any); isMap && str(m, "capability") == "embedding" {
			embedding = true
		}
	}
	got["processing_plan"] = ok(status) && str(plan, "fingerprint") != "" && !embedding
	if !got["processing_plan"] {
		return
	}
	status, _, raw := e.call(http.MethodPost, "/api/v1/processing/jobs", map[string]any{
		"selector": selector, "plan_fingerprint": str(plan, "fingerprint"), "consent": true}, nil)
	// The stream is one job event, then one terminal status event.
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	var last struct {
		Type   string `json:"type"`
		Status struct {
			State           string   `json:"state"`
			EmbeddingJobIDs []string `json:"embedding_job_ids"`
		} `json:"status"`
	}
	if len(lines) > 0 {
		_ = json.Unmarshal([]byte(lines[len(lines)-1]), &last)
	}
	got["processing_start"] = ok(status) && last.Type == "status" && last.Status.State == "completed" && len(last.Status.EmbeddingJobIDs) == 0
}

func TestEval(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Minute)
	defer cancel()
	d := evalkit.NewDaemon(t, evalkit.Binary(t), evalkit.DaemonOptions{})
	d.ServeEmbedder(t) // a synthetic stand-in: no model install or download
	require.NoError(t, d.Start(ctx))
	e := &env{t: t, ctx: ctx, d: d}
	docs := make([]*doc, documents)
	for i := range docs {
		docs[i] = &doc{name: fmt.Sprintf("doc-%03d.txt", i), one: word("rev", i), two: word("new", i)}
	}
	e.prepare(docs)
	_, vault, _ := e.call(http.MethodGet, "/api/v1/vault", nil, nil)
	e.vault = str(vault, "vault_id")
	mcp, err := d.StartMCP(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = mcp.Close() })

	failures := map[string]float64{}
	var latencies []float64
	var leaks, current float64
	for _, doc := range docs {
		got, elapsed := e.read(mcp, doc)
		latencies = append(latencies, elapsed)
		for _, op := range operations {
			if !got[op] {
				failures[op]++
			}
		}
		_, body := e.search(doc.one, allLive())
		if names(body, doc.v1) {
			leaks++
		}
		_, body = e.search(doc.two, allLive())
		if names(body, doc.v2) {
			current++
		}
	}
	result := evalkit.NewResult()
	failed := result.Group("failed fenced reads of version 1")
	var total float64
	for _, op := range operations {
		failed[op] = failures[op]
		total += failures[op]
	}
	failed["total"] = total
	unfenced := result.Group("unfenced search")
	unfenced["documents"] = documents
	unfenced["results_naming_version_1"] = leaks
	unfenced["documents_found_at_version_2"] = current
	latency := result.Group("fenced search latency ms")
	latency["p50"], latency["p95"] = evalkit.Round(evalkit.Percentile(latencies, 0.50)), evalkit.Round(evalkit.Percentile(latencies, 0.95))
	result.Report(t)

	require.Zero(t, leaks, "unfenced search must not name version 1")
	require.InDelta(t, documents, current, 0, "unfenced search must find every version 2")
	if !evalkit.Legacy() {
		require.Zero(t, total, "every fenced read of a retained version must work")
	}
}
