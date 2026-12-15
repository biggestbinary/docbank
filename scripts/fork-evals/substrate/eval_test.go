//go:build docbank_eval

// Package substrateeval measures substrate mode black-box. It drives a built
// docbank binary over its CLI, HTTP API and stdio MCP server against a scratch
// vault seeded with four synthetic documents, once in default mode and once in
// substrate mode.
//
// Per mode it records the MCP tools listed, how each of 17 intake probes
// responds (accepted, refused:intake_disabled, or reached:<status>), and the
// results of fixed search queries over HTTP and MCP. A binary that predates
// substrate mode rejects the [substrate] table, so its substrate run reports
// supported=0.
//
// The eval needs no before shim: EVAL_BIN names the base commit's binary.
//
//	EVAL_LABEL=after  EVAL_OUT=after.json  go test -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/substrate
//	EVAL_LABEL=before EVAL_OUT=before.json EVAL_BIN=/path/to/base/docbank go test -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/substrate
//	go run -tags docbank_eval ./scripts/fork-evals/internal/evalkit/cmd/evalcompare before.json after.json
//
// RESULTS.md holds the committed before/after summary. Default mode must match
// exactly, and substrate mode must list only its allowlist with search results
// unchanged.
package substrateeval

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

var allowlist = []string{"search_documents", "get_document", "get_vault_info"}

// corpus is the synthetic vault content. Every word is made up for this eval.
var corpus = [][2]string{
	{"alpha-notes.txt", "zephyr quillon marble garden notes about the quillon index"},
	{"beta-report.txt", "marble orchard report; the zephyr team met on a synthetic date"},
	{"gamma-list.txt", "grocery list: apples pears plums and one quillon"},
	{"delta-memo.txt", "memo without any of the distinctive words"},
}

var queries = []string{"quillon", "zephyr", "marble", "apples", "nonexistentword"}

func TestEval(t *testing.T) {
	bin := evalkit.Binary(t)
	result := evalkit.NewResult()
	measured := map[string]*measurement{}
	for _, mode := range []string{"default", "substrate"} {
		measured[mode] = measure(t, bin, mode, result)
	}
	result.Report(t)

	// Default mode is the contract: every intake route answers, and the vault is searchable.
	require.True(t, measured["default"].supported)
	require.Len(t, measured["default"].httpSearch, len(queries))
	if sub := measured["substrate"]; sub.supported {
		require.Equal(t, sorted(allowlist), sub.tools, "substrate mode must list only its allowlist")
		require.Equal(t, measured["default"].httpSearch, sub.httpSearch, "substrate mode must not change search results")
		require.Equal(t, measured["default"].mcpSearch, sub.mcpSearch)
		require.Equal(t, []string{"upload_plain"}, sub.accepted, "substrate mode must accept only the plain upload")
	}
}

type measurement struct {
	supported  bool
	tools      []string
	accepted   []string
	httpSearch map[string]string
	mcpSearch  map[string]string
}

func measure(t *testing.T, bin, mode string, result *evalkit.Result) *measurement {
	t.Helper()
	ctx := t.Context()
	opts := evalkit.DaemonOptions{}
	if mode == "substrate" {
		tools, err := json.Marshal(allowlist)
		require.NoError(t, err)
		opts.Config = fmt.Sprintf("[substrate]\nenabled = true\nmcp_tools = %s\n", tools)
	}
	d := evalkit.NewDaemon(t, bin, opts)
	inbox := filepath.Join(t.TempDir(), "inbox")
	require.NoError(t, os.MkdirAll(inbox, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(inbox, "probe.txt"), []byte("synthetic ingest probe"), 0o600))

	group := result.Group(mode)
	m := &measurement{}
	if err := d.Start(ctx); err != nil {
		// Only a supplied legacy binary may reject the [substrate] table.
		require.True(t, evalkit.Legacy() && mode == "substrate" && strings.Contains(err.Error(), "daemon config invalid"),
			"%s mode failed to start: %v", mode, err)
		group["supported"] = 0
		result.AddSample(mode+"/start", map[string]string{"error": startFailure(err)})
		return m
	}
	m.supported = true
	group["supported"] = 1
	for _, doc := range corpus {
		d.MustUpload(t, doc[0], doc[1])
	}
	// The plain-text index covers the corpus when every distinctive word has a hit.
	require.NoError(t, evalkit.WaitFor(ctx, "text index", func() bool {
		search := httpSearch(ctx, d)
		return search["quillon"] != "" && search["zephyr"] != "" && search["marble"] != "" && search["apples"] != ""
	}))

	mcp, err := d.StartMCP(ctx)
	require.NoError(t, err)
	listed, err := mcp.Call("tools/list", nil)
	require.NoError(t, err)
	for _, tool := range asSlice(listed["tools"]) {
		entry, _ := tool.(map[string]any)
		m.tools = append(m.tools, fmt.Sprint(entry["name"]))
	}
	slices.Sort(m.tools)
	group["mcp_tools"] = float64(len(m.tools))
	for _, name := range m.tools {
		result.AddSample(mode+"/mcp_tool/"+name, map[string]string{"listed": "true"})
	}
	m.mcpSearch = map[string]string{}
	for _, query := range queries {
		m.mcpSearch[query] = "tool-not-listed"
		if slices.Contains(m.tools, "search_documents") {
			m.mcpSearch[query] = mcpSearch(mcp, query)
		}
		result.AddSample(mode+"/mcp_search/"+query, map[string]string{"paths": m.mcpSearch[query]})
	}
	require.NoError(t, mcp.Close())

	m.httpSearch = httpSearch(ctx, d)
	for _, query := range queries {
		result.AddSample(mode+"/http_search/"+query, map[string]string{"paths": m.httpSearch[query]})
	}
	probed := intakeProbes(ctx, t, d, inbox)
	for _, name := range slices.Sorted(maps.Keys(probed)) {
		status := probed[name]
		result.AddSample(mode+"/intake/"+name, map[string]string{"status": status})
		switch {
		case status == "accepted":
			m.accepted = append(m.accepted, name)
			group["intake_accepted"]++
		case strings.HasPrefix(status, "refused:"):
			group["intake_refused"]++
		}
	}
	return m
}

func httpSearch(ctx context.Context, d *evalkit.Daemon) map[string]string {
	out := map[string]string{}
	for _, query := range queries {
		status, raw, err := d.HTTP(ctx, http.MethodGet, "/api/v1/search?q="+query, nil, nil)
		var body struct {
			Hits []struct {
				Path string `json:"path"`
			} `json:"hits"`
		}
		var paths []string
		if err == nil && status == http.StatusOK && json.Unmarshal([]byte(raw), &body) == nil {
			for _, hit := range body.Hits {
				paths = append(paths, hit.Path)
			}
		}
		out[query] = strings.Join(paths, ",")
	}
	return out
}

func mcpSearch(mcp *evalkit.MCP, query string) string {
	result, err := mcp.Call("tools/call", map[string]any{
		"name": "search_documents", "arguments": map[string]any{"query": query, "filters": map[string]any{}}})
	if err != nil || result["isError"] == true {
		return "error"
	}
	content, _ := result["structuredContent"].(map[string]any)
	var paths []string
	for _, item := range asSlice(content["results"]) {
		if row, ok := item.(map[string]any); ok {
			paths = append(paths, fmt.Sprint(row["path"]))
		}
	}
	return strings.Join(paths, ",")
}

// intakeProbes sends one request to each built-in intake route and classifies
// the answer. 17 probes run: 15 routes plus an upload with and without a URL
// fetch header.
func intakeProbes(ctx context.Context, t *testing.T, d *evalkit.Daemon, inbox string) map[string]string {
	t.Helper()
	type probe struct {
		name, method, path string
		body               any
	}
	zero := strings.Repeat("0", 64)
	probes := []probe{
		{"ingest", "POST", "/api/v1/ingest", map[string]any{"paths": []string{filepath.Join(inbox, "probe.txt")}, "dest": "/ingested"}},
		{"ingest_preflight", "POST", "/api/v1/ingest/preflight", map[string]any{"paths": []string{inbox}}},
		{"ingest_stream", "POST", "/api/v1/ingest/stream", map[string]any{"paths": []string{inbox}, "dest": "/ingested-stream"}},
		{"push_sources", "GET", "/api/v1/push/sources?push_name=eval", nil},
		{"push_upload", "POST", "/api/v1/push/uploads", []byte{}},
		{"mailbox_container", "POST", "/api/v1/mailbox/containers", map[string]any{"id": "eval-container", "sha256": zero, "size": 1, "format": "mbox"}},
		{"mailbox_transfer", "POST", "/api/v1/mailbox/transfers", []byte{}},
		{"package_container", "POST", "/api/v1/packages/containers", map[string]any{"id": "eval-package", "sha256": zero, "size": 1, "format": "zip"}},
		{"package_preflight", "POST", "/api/v1/packages/preflights", map[string]any{}},
		{"package_import", "POST", "/api/v1/packages/imports", map[string]any{}},
		{"photo_import", "POST", "/api/v1/photos/imports", map[string]any{}},
		{"photo_checkout", "POST", "/api/v1/photos/checkouts", map[string]any{}},
		{"web_upload_socket", "GET", "/api/daemon/web-upload", nil},
		{"watch_add", "POST", "/api/v1/settings/watches", map[string]any{"name": "eval", "source": inbox, "destination": "/w"}},
		{"watch_remove", "DELETE", "/api/v1/settings/watches", map[string]any{"name": "eval"}},
	}
	out := map[string]string{}
	for _, p := range probes {
		status, raw, err := d.HTTP(ctx, p.method, p.path, p.body, nil)
		require.NoError(t, err, p.name)
		out[p.name] = classify(status, raw)
	}
	fetch, err := json.Marshal(map[string]any{"version": 1, "requested_url": "https://example.test/a.txt",
		"final_url": "https://example.test/a.txt", "fetched_at": "2026-01-01T00:00:00Z"})
	require.NoError(t, err)
	status, raw, err := d.Upload(ctx, "fetched.txt", "synthetic fetched text", map[string]string{"X-Docbank-Url-Fetch": string(fetch)})
	require.NoError(t, err)
	out["upload_url_fetch"] = classify(status, raw)
	status, raw, err = d.Upload(ctx, "plain.txt", "synthetic published text", nil)
	require.NoError(t, err)
	out["upload_plain"] = classify(status, raw)
	return out
}

func classify(status int, raw string) string {
	var body struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal([]byte(raw), &body)
	switch {
	case status == http.StatusForbidden && body.Code == "intake_disabled":
		return "refused:intake_disabled"
	case status >= 200 && status < 300:
		return "accepted"
	default:
		return fmt.Sprintf("reached:%d", status)
	}
}

func asSlice(value any) []any {
	items, _ := value.([]any)
	return items
}

func sorted(values []string) []string { return slices.Sorted(slices.Values(values)) }

// startFailure names why the daemon would not start without the scratch paths
// in its message, so results stay stable across hosts.
func startFailure(err error) string {
	if strings.Contains(err.Error(), "daemon config invalid") {
		return "daemon config invalid"
	}
	return "daemon start failed"
}
