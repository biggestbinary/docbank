//go:build docbank_eval

// Package provenanceeval measures per-version provenance on uploads, black-box,
// against a built docbank binary and a scratch vault of synthetic documents.
//
// A consumer that publishes documents must later find, from docbank alone, the
// receipt and origin that each content version came from. The eval publishes a
// synthetic receipt set the way such a consumer does: several origins,
// re-collected versions of one document, and identical bytes arriving from two
// origins. It records:
//
//   - the share of versions whose receipt and origin can be recovered from
//     docbank alone (a fact bound to the exact version, and a lookup by receipt
//     that returns exactly that version);
//   - failure-injection runs where the upload or replacement succeeded but its
//     provenance is missing (invalid facts: an empty origin, an empty kind, an
//     unknown superseded fact);
//   - upload latency p50 and p95 with and without the provenance fact.
//
// A binary without the single-call fact (EVAL_BIN at the base commit) is driven
// the only way it allows: the upload, then a second call to append the fact.
// The checkout under test sends one request.
//
//	EVAL_LABEL=after  EVAL_OUT=after.json  go test -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/provenance
//	EVAL_LABEL=before EVAL_OUT=before.json EVAL_BIN=/path/to/base/docbank go test -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/provenance
//	go run -tags docbank_eval ./scripts/fork-evals/internal/evalkit/cmd/evalcompare before.json after.json
//
// RESULTS.md holds the committed before/after summary. Latency varies per
// machine; compare the two runs from one machine.
package provenanceeval

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

const (
	receiptKind     = "example.receipt/v1"
	provenanceHdr   = "X-Docbank-Provenance"
	latencySamples  = 40
	latencyWarmups  = 5
	wantRecoverable = 100.0
)

type receipt struct{ id, origin string }

// published is one content version the eval created and the receipt it must be
// able to recover.
type published struct {
	receipt

	nodeID    int64
	versionID string
}

type nodeBody struct {
	ID               int64  `json:"id"`
	Revision         int64  `json:"revision"`
	CurrentVersionID string `json:"current_version_id"`
}

type client struct {
	t       *testing.T
	d       *evalkit.Daemon
	oneCall bool
}

func hashOf(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func factJSON(r receipt) map[string]string {
	return map[string]string{"source_kind": receiptKind, "source_description": r.id, "original_path": r.origin}
}

func (c *client) decode(raw string, into any) {
	c.t.Helper()
	require.NoError(c.t, json.Unmarshal([]byte(raw), into), raw)
}

// appendFact is the second call a consumer needs when the upload cannot carry
// its origin.
func (c *client) appendFact(nodeID, revision int64, fact map[string]string) (int, nodeBody) {
	status, raw, err := c.d.HTTP(c.t.Context(), http.MethodPost, "/api/v1/nodes/"+strconv.FormatInt(nodeID, 10)+"/provenance",
		fact, map[string]string{"If-Match": strconv.Quote(strconv.FormatInt(revision, 10))})
	require.NoError(c.t, err)
	var body struct {
		Node nodeBody `json:"node"`
	}
	if status == http.StatusCreated {
		c.decode(raw, &body)
	}
	return status, body.Node
}

// create uploads one document with its origin fact. It returns the HTTP status
// of the upload and of the fact: the same call when one request carries both.
func (c *client) create(name, text string, fact map[string]string) (uploadStatus, factStatus int, node nodeBody) {
	extra := map[string]string{}
	if c.oneCall {
		encoded, err := json.Marshal(fact)
		require.NoError(c.t, err)
		extra[provenanceHdr] = string(encoded)
	}
	status, raw, err := c.d.Upload(c.t.Context(), name, text, extra)
	require.NoError(c.t, err)
	if status != http.StatusOK && status != http.StatusCreated {
		return status, status, nodeBody{}
	}
	var receipt struct {
		Node nodeBody `json:"node"`
	}
	c.decode(raw, &receipt)
	if c.oneCall {
		return status, status, receipt.Node
	}
	factStatus, appended := c.appendFact(receipt.Node.ID, receipt.Node.Revision, fact)
	if factStatus == http.StatusCreated {
		receipt.Node = appended
	}
	return status, factStatus, receipt.Node
}

// replace installs a new head. Its fact follows the same single- or two-call path.
func (c *client) replace(nodeID, revision int64, text string, fact map[string]string) (replaceStatus, factStatus int, node nodeBody, versionID string) {
	headers := map[string]string{
		"If-Match": strconv.Quote(strconv.FormatInt(revision, 10)), "Content-Type": "text/plain",
		"X-Docbank-Blob-Hash": hashOf(text), "X-Docbank-Blob-Size": strconv.Itoa(len(text)),
	}
	if c.oneCall {
		encoded, err := json.Marshal(fact)
		require.NoError(c.t, err)
		headers[provenanceHdr] = string(encoded)
	}
	status, raw, err := c.d.HTTP(c.t.Context(), http.MethodPut, "/api/v1/nodes/"+strconv.FormatInt(nodeID, 10)+"/content", []byte(text), headers)
	require.NoError(c.t, err)
	if status != http.StatusOK {
		return status, status, nodeBody{}, ""
	}
	var receipt struct {
		Node    nodeBody `json:"node"`
		Version struct {
			ID string `json:"id"`
		} `json:"version"`
	}
	c.decode(raw, &receipt)
	if c.oneCall {
		return status, status, receipt.Node, receipt.Version.ID
	}
	factStatus, appended := c.appendFact(receipt.Node.ID, receipt.Node.Revision, fact)
	if factStatus == http.StatusCreated {
		receipt.Node = appended
	}
	return status, factStatus, receipt.Node, receipt.Version.ID
}

func (c *client) nodeAt(name string) (nodeBody, bool) {
	status, raw, err := c.d.HTTP(c.t.Context(), http.MethodGet, "/api/v1/path?path="+url.QueryEscape("/eval/"+name), nil, nil)
	require.NoError(c.t, err)
	if status == http.StatusNotFound {
		return nodeBody{}, false
	}
	require.Equal(c.t, http.StatusOK, status, raw)
	var node nodeBody
	c.decode(raw, &node)
	return node, true
}

type provenanceFact struct {
	SourceKind        string `json:"source_kind"`
	SourceDescription string `json:"source_description"`
	OriginalPath      string `json:"original_path"`
	ContentVersionID  string `json:"content_version_id"`
}

func (c *client) facts(nodeID int64) []provenanceFact {
	status, raw, err := c.d.HTTP(c.t.Context(), http.MethodGet, "/api/v1/nodes/"+strconv.FormatInt(nodeID, 10)+"/provenance?limit=100", nil, nil)
	require.NoError(c.t, err)
	require.Equal(c.t, http.StatusOK, status, raw)
	var page struct {
		Items []provenanceFact `json:"items"`
	}
	c.decode(raw, &page)
	return page.Items
}

// lookup asks docbank which versions a receipt is bound to. A binary without
// the route answers 404 and the receipt is not recoverable that way.
func (c *client) lookup(receiptID string) (versionIDs []string, origins []string) {
	query := url.Values{"source_kind": {receiptKind}, "source_description": {receiptID}}
	status, raw, err := c.d.HTTP(c.t.Context(), http.MethodGet, "/api/v1/provenance/versions?"+query.Encode(), nil, nil)
	require.NoError(c.t, err)
	if status != http.StatusOK {
		return nil, nil
	}
	var page struct {
		Items []struct {
			ContentVersionID string `json:"content_version_id"`
			OriginalPath     string `json:"original_path"`
		} `json:"items"`
	}
	c.decode(raw, &page)
	for _, item := range page.Items {
		versionIDs = append(versionIDs, item.ContentVersionID)
		origins = append(origins, item.OriginalPath)
	}
	return versionIDs, origins
}

// publishReceiptSet builds the synthetic set: three origins, one document
// re-collected twice, and identical bytes from two origins.
func publishReceiptSet(t *testing.T, c *client) []published {
	t.Helper()
	var set []published
	record := func(r receipt, node nodeBody, versionID string) {
		if versionID == "" {
			versionID = node.CurrentVersionID
		}
		set = append(set, published{receipt: r, nodeID: node.ID, versionID: versionID})
	}
	// One document per origin.
	for i, origin := range []string{"alpha", "beta", "gamma"} {
		r := receipt{id: fmt.Sprintf("rcpt-%04d", i+1), origin: "origin://" + origin + "/doc"}
		up, fact, node := c.create(origin+"-doc.txt", "synthetic "+origin+" body", factJSON(r))
		require.Equal(t, http.StatusCreated, up)
		require.Contains(t, []int{http.StatusOK, http.StatusCreated}, fact)
		record(r, node, "")
	}
	// One document re-collected twice: three versions, three receipts.
	r := receipt{id: "rcpt-0010", origin: "origin://alpha/report"}
	up, fact, node := c.create("report.txt", "report draft one", factJSON(r))
	require.Equal(t, http.StatusCreated, up)
	require.Contains(t, []int{http.StatusOK, http.StatusCreated}, fact)
	record(r, node, "")
	for i, text := range []string{"report draft two", "report draft three"} {
		r = receipt{id: fmt.Sprintf("rcpt-%04d", 11+i), origin: fmt.Sprintf("origin://alpha/report?collected=%d", i+2)}
		put, fact, replaced, versionID := c.replace(node.ID, node.Revision, text, factJSON(r))
		require.Equal(t, http.StatusOK, put)
		require.Contains(t, []int{http.StatusOK, http.StatusCreated}, fact)
		node = replaced
		record(r, node, versionID)
	}
	// Identical bytes from two origins: one node and version, two receipts.
	for i, origin := range []string{"alpha", "beta"} {
		r := receipt{id: fmt.Sprintf("rcpt-%04d", 20+i), origin: "origin://" + origin + "/shared"}
		up, fact, node := c.create("shared.txt", "synthetic identical bytes", factJSON(r))
		require.Contains(t, []int{http.StatusOK, http.StatusCreated}, up)
		require.Contains(t, []int{http.StatusOK, http.StatusCreated}, fact)
		record(r, node, "")
	}
	return set
}

// recoverability scores how many published versions can be traced back from
// docbank alone.
func recoverability(c *client, set []published) (nodeLevel, versionBound, lookupExact int) {
	for _, p := range set {
		hasNodeFact, hasBoundFact := false, false
		for _, f := range c.facts(p.nodeID) {
			if f.SourceKind == receiptKind && f.SourceDescription == p.id && f.OriginalPath == p.origin {
				hasNodeFact = true
				hasBoundFact = hasBoundFact || f.ContentVersionID == p.versionID
			}
		}
		versions, origins := c.lookup(p.id)
		exact := len(versions) == 1 && versions[0] == p.versionID && origins[0] == p.origin
		if hasNodeFact {
			nodeLevel++
		}
		if hasBoundFact {
			versionBound++
		}
		if exact {
			lookupExact++
		}
	}
	return nodeLevel, versionBound, lookupExact
}

func percent(count, total int) float64 { return evalkit.Round(100 * float64(count) / float64(total)) }

// injectFailures sends writes whose provenance is invalid and counts those that
// left a new node or version behind without its fact. A fact's checks cannot
// fail separately from its write when one request carries both.
func injectFailures(t *testing.T, c *client) (attempts, orphans int) {
	t.Helper()
	unknown := hashOf("an identity that is not on this node")
	invalid := map[string]map[string]string{
		"empty origin":   {"source_kind": receiptKind, "source_description": "rcpt-bad", "original_path": ""},
		"empty kind":     {"source_kind": "", "source_description": "rcpt-bad", "original_path": "origin://bad"},
		"unknown fact":   {"source_kind": receiptKind, "source_description": "rcpt-bad", "original_path": "origin://bad", "supersedes": unknown},
		"empty receipts": {"source_kind": receiptKind, "source_description": "", "original_path": "origin://bad"},
	}
	i := 0
	for _, fact := range invalid {
		i++
		// A new document: the request must be refused, and nothing may remain.
		name := fmt.Sprintf("inject-create-%d.txt", i)
		up, _, _ := c.create(name, "synthetic injected body "+name, fact)
		attempts++
		if !c.oneCall {
			// The base binary accepts the upload and refuses only the fact.
			require.Equal(t, http.StatusCreated, up, name)
		} else {
			require.GreaterOrEqual(t, up, 400, name)
			require.Less(t, up, 500, name)
		}
		if node, ok := c.nodeAt(name); ok && !hasFact(c, node.ID, "rcpt-bad") {
			orphans++
		}
		// A replacement of a document that already has a good fact.
		base := fmt.Sprintf("inject-replace-%d.txt", i)
		good := receipt{id: fmt.Sprintf("rcpt-base-%d", i), origin: "origin://base/" + base}
		baseUp, baseFact, node := c.create(base, "synthetic base body "+base, factJSON(good))
		require.Equal(t, http.StatusCreated, baseUp, base)
		require.Equal(t, http.StatusCreated, baseFact, base)
		put, _, _, _ := c.replace(node.ID, node.Revision, "synthetic replaced body "+base, fact)
		attempts++
		if !c.oneCall {
			require.Equal(t, http.StatusOK, put, base)
		} else {
			require.GreaterOrEqual(t, put, 400, base)
			require.Less(t, put, 500, base)
		}
		after, ok := c.nodeAt(base)
		require.True(t, ok, base)
		if after.CurrentVersionID != node.CurrentVersionID && !hasFact(c, after.ID, "rcpt-bad") {
			orphans++
		}
	}
	return attempts, orphans
}

func hasFact(c *client, nodeID int64, description string) bool {
	for _, f := range c.facts(nodeID) {
		if f.SourceKind == receiptKind && f.SourceDescription == description {
			return true
		}
	}
	return false
}

// uploadLatency times creating distinct documents, with or without a fact.
func uploadLatency(c *client, label string, withFact bool) (p50, p95 float64) {
	var samples []float64
	for i := range latencyWarmups + latencySamples {
		name := fmt.Sprintf("latency-%s-%03d.txt", label, i)
		text := "synthetic latency body " + name
		r := receipt{id: fmt.Sprintf("rcpt-%s-%03d", label, i), origin: "origin://latency/" + name}
		start := time.Now()
		if withFact {
			up, fact, _ := c.create(name, text, factJSON(r))
			require.Equal(c.t, http.StatusCreated, up)
			require.Equal(c.t, http.StatusCreated, fact)
		} else {
			status, raw, err := c.d.Upload(c.t.Context(), name, text, nil)
			require.NoError(c.t, err)
			require.Equal(c.t, http.StatusCreated, status, raw)
		}
		if i >= latencyWarmups {
			samples = append(samples, float64(time.Since(start).Microseconds())/1000)
		}
	}
	return evalkit.Round(evalkit.Percentile(samples, 0.50)), evalkit.Round(evalkit.Percentile(samples, 0.95))
}

func TestEval(t *testing.T) {
	d := evalkit.NewDaemon(t, evalkit.Binary(t), evalkit.DaemonOptions{})
	require.NoError(t, d.Start(t.Context()))
	c := &client{t: t, d: d, oneCall: !evalkit.Legacy()}
	// A checkout under test must be able to carry the fact. A base binary is
	// driven through its two-call path, so its upload needs no header.
	result := evalkit.NewResult()

	set := publishReceiptSet(t, c)
	nodeLevel, bound, exact := recoverability(c, set)
	recovery := result.Group("recoverability")
	recovery["versions_published"] = float64(len(set))
	recovery["receipt_on_node_pct"] = percent(nodeLevel, len(set))
	recovery["receipt_bound_to_version_pct"] = percent(bound, len(set))
	recovery["receipt_lookup_returns_exact_version_pct"] = percent(exact, len(set))
	for _, p := range set {
		versions, _ := c.lookup(p.id)
		result.AddSample(p.id, map[string]string{"lookup_versions": strconv.Itoa(len(versions))})
	}

	attempts, orphans := injectFailures(t, c)
	failures := result.Group("failure injection")
	failures["attempts"] = float64(attempts)
	failures["writes_without_provenance"] = float64(orphans)

	latency := result.Group("upload latency ms")
	latency["without_fact_p50"], latency["without_fact_p95"] = uploadLatency(c, "plain", false)
	latency["with_fact_p50"], latency["with_fact_p95"] = uploadLatency(c, "fact", true)
	result.Report(t)

	if !evalkit.Legacy() {
		require.InDelta(t, wantRecoverable, recovery["receipt_bound_to_version_pct"], 0)
		require.InDelta(t, wantRecoverable, recovery["receipt_lookup_returns_exact_version_pct"], 0)
		require.Zero(t, orphans, "an invalid fact must not leave a write behind")
	}
}
