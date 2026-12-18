//go:build docbank_eval

package largefenceeval

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

// syntheticID is a canonical UUIDv4 that is distinct for every n and sorts in
// the order of n. No document carries it, so a probe that reaches the store
// finds no version; the probes measure validation, caps and ordering.
func syntheticID(n int) string {
	return fmt.Sprintf("%08x-0000-4000-8000-%012x", n, n)
}

func syntheticIDs(count int) []string {
	ids := make([]string, count)
	for i := range ids {
		ids[i] = syntheticID(i + 1)
	}
	return ids
}

// probe is one request and the outcome the eval records: HTTP status and the
// API error code. A before run and an after run must agree on every probe.
type probe struct {
	name string
	do   func(*boundaryEnv) (int, string)
}

type boundaryEnv struct {
	*env

	node    int64
	version string
	ids     []string // real fence versions, in upload order
}

func errorCode(status int, raw string) string {
	if status < 400 {
		return ""
	}
	var problem struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal([]byte(raw), &problem)
	return problem.Code
}

func (b *boundaryEnv) post(path string, body any) (int, string) {
	status, raw := b.call(http.MethodPost, path, body, nil)
	return status, errorCode(status, raw)
}

func (b *boundaryEnv) searchWith(ids []string, limit int) (int, string) {
	return b.post("/api/v1/search", map[string]any{"query": query, "mode": "lexical", "profile": profile, "limit": limit,
		"fence": map[string]any{"vault_uid": b.vault, "content_version_ids": ids}})
}

func (b *boundaryEnv) similar(ids []string) (int, string) {
	return b.post("/api/v1/search/similar", map[string]any{
		"selector": map[string]any{"node_id": b.node, "content_version_id": b.version, "profile": profile},
		"fence":    map[string]any{"vault_uid": b.vault, "content_version_ids": ids}})
}

func (b *boundaryEnv) coverage(ids []string) (int, string) {
	values := url.Values{"profile": {profile}, "vault_uid": {b.vault}, "content_version_id": ids}
	status, raw := b.call(http.MethodGet, "/api/v1/coverage?"+values.Encode(), nil, nil)
	return status, errorCode(status, raw)
}

func (b *boundaryEnv) resolve(ids []string) (int, string) {
	return b.post("/api/v1/processing/source-fences/resolve", map[string]any{"content_version_ids": ids})
}

// withReal puts a real version first so a probe's other IDs can fail alone.
func (b *boundaryEnv) withReal(rest ...string) []string {
	return append([]string{b.version}, rest...)
}

func boundaryProbes() []probe {
	capped := map[string]func(*boundaryEnv, []string) (int, string){
		"search":   func(b *boundaryEnv, ids []string) (int, string) { return b.searchWith(ids, 20) },
		"similar":  (*boundaryEnv).similar,
		"coverage": (*boundaryEnv).coverage,
		"resolve":  (*boundaryEnv).resolve,
	}
	var probes []probe
	for _, op := range []string{"search", "similar", "coverage", "resolve"} {
		call := capped[op]
		sizes := []int{shardSize, shardSize + 1}
		if op == "search" {
			sizes = append(sizes, 27000, 65536, 65537)
		}
		for _, size := range sizes {
			probes = append(probes, probe{fmt.Sprintf("%s with %d IDs", op, size),
				func(b *boundaryEnv) (int, string) { return call(b, syntheticIDs(size)) }})
		}
		for name, ids := range map[string]func(*boundaryEnv) []string{
			"a malformed ID":                  func(b *boundaryEnv) []string { return b.withReal("not-a-uuid") },
			"an uppercase ID":                 func(b *boundaryEnv) []string { return b.withReal(strings.ToUpper(syntheticID(10))) },
			"a UUIDv1":                        func(b *boundaryEnv) []string { return b.withReal("00000000-0000-1000-8000-000000000001") },
			"a duplicate":                     func(b *boundaryEnv) []string { return b.withReal(b.version) },
			"a duplicate and a malformed ID":  func(b *boundaryEnv) []string { return b.withReal(b.version, "not-a-uuid") },
			"a malformed ID and a duplicate":  func(b *boundaryEnv) []string { return b.withReal("not-a-uuid", b.version) },
			"unsorted IDs":                    func(b *boundaryEnv) []string { return slices.Clone(b.ids[:3]) },
			"unsorted IDs in reverse":         func(b *boundaryEnv) []string { return []string{b.ids[2], b.ids[1], b.ids[0]} },
			"an oversized set with a bad ID":  func(b *boundaryEnv) []string { return append(syntheticIDs(shardSize+1), "not-a-uuid") },
			"an oversized set with duplicate": func(b *boundaryEnv) []string { return append(syntheticIDs(shardSize+1), syntheticID(1)) },
		} {
			probes = append(probes, probe{fmt.Sprintf("%s with %s", op, name),
				func(b *boundaryEnv) (int, string) { return call(b, ids(b)) }})
		}
	}
	for _, limit := range []int{0, 1, 100, 101, -1} {
		probes = append(probes, probe{fmt.Sprintf("search limit %d", limit),
			func(b *boundaryEnv) (int, string) { return b.searchWith(b.ids[:3], limit) }})
	}
	return probes
}

// TestBoundaries records the status and error code of every cap, validation
// and ordering probe against a three-document vault, plus the CLI's exit
// status and message for malformed and repeated --source-version values.
// Results do not depend on document count, so a run takes seconds.
func TestBoundaries(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Minute)
	defer cancel()
	d := evalkit.NewDaemon(t, evalkit.Binary(t), evalkit.DaemonOptions{})
	d.ServeEmbedder(t)
	require.NoError(t, d.Start(ctx))
	b := &boundaryEnv{env: &env{t: t, ctx: ctx, d: d}}
	for i := range 3 {
		b.upload(fmt.Sprintf("b-%d.txt", i), text(3+i, "bound", i))
	}
	out, err := d.CLI(ctx, "processing", "local", "--server", "local")
	require.NoError(t, err, out)
	require.NoError(t, d.Refresh(ctx))
	_, raw, err := d.HTTP(ctx, http.MethodGet, "/api/v1/vault", nil, nil)
	require.NoError(t, err)
	var vault struct {
		ID string `json:"vault_id"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &vault))
	b.vault = vault.ID
	for i := range 3 {
		_, raw := b.call(http.MethodGet, "/api/v1/path?path="+url.QueryEscape(fmt.Sprintf("/eval/b-%d.txt", i)), nil, nil)
		var node struct {
			ID      int64  `json:"id"`
			Current string `json:"current_version_id"`
		}
		require.NoError(t, json.Unmarshal([]byte(raw), &node))
		b.ids = append(b.ids, node.Current)
		if i == 0 {
			b.node, b.version = node.ID, node.Current
		}
	}
	b.indexed(ctx, "every boundary version searchable", b.ids)

	result := evalkit.NewResult()
	group := result.Group("boundary probes")
	statuses := map[int]float64{}
	for _, p := range boundaryProbes() {
		status, code := p.do(b)
		result.AddSample("http: "+p.name, map[string]string{"status": strconv.Itoa(status), "code": code})
		statuses[status]++
	}
	for status, n := range statuses {
		group[fmt.Sprintf("probes_with_status_%d", status)] = n
	}

	// Ordering: the order the caller lists the IDs in never changes the hits.
	_, forward, _ := b.search(b.ids)
	_, backward, _ := b.search([]string{b.ids[2], b.ids[1], b.ids[0]})
	order := func(hits []hit) string {
		var seq []string
		for _, h := range hits {
			seq = append(seq, h.Version)
		}
		return strings.Join(seq, ",")
	}
	group["input_order_changes_hits"] = evalkit.Bool(order(forward) != order(backward))
	group["hits_for_three_versions"] = float64(len(forward))
	require.Zero(t, group["input_order_changes_hits"])

	// The resolved fence lists IDs sorted whatever order the caller used.
	status, raw := b.call(http.MethodPost, "/api/v1/processing/source-fences/resolve",
		map[string]any{"content_version_ids": []string{b.ids[2], b.ids[0], b.ids[1]}}, nil)
	var resolved struct {
		Fence struct {
			IDs []string `json:"content_version_ids"`
		} `json:"fence"`
	}
	if status == http.StatusOK {
		require.NoError(t, json.Unmarshal([]byte(raw), &resolved))
	}
	group["resolved_fence_sorted"] = evalkit.Bool(status == http.StatusOK && slices.IsSorted(resolved.Fence.IDs))
	require.InDelta(t, 1, group["resolved_fence_sorted"], 0)

	for _, c := range []struct {
		name string
		args []string
	}{
		{"malformed", []string{"--source-version", "not-a-uuid"}},
		{"uppercase", []string{"--source-version", strings.ToUpper(syntheticID(10))}},
		{"duplicate", []string{"--source-version", syntheticID(1), "--source-version", syntheticID(1)}},
		{"duplicate then malformed", []string{"--source-version", syntheticID(1), "--source-version", syntheticID(1), "--source-version", "bad"}},
		{"malformed then duplicate", []string{"--source-version", "bad", "--source-version", syntheticID(1), "--source-version", syntheticID(1)}},
		{"none", nil},
	} {
		args := append([]string{"search", query, "--mode", "lexical", "--profile", profile}, c.args...)
		out, err := d.CLI(ctx, args...)
		exit := "0"
		if err != nil {
			exit = err.Error()
		}
		result.AddSample("cli: "+c.name, map[string]string{"exit": exit, "message": strings.TrimSpace(out)})
	}
	result.Report(t)
}
