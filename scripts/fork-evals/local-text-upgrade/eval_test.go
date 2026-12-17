//go:build docbank_eval

// Package localtextupgrade measures what happens to built-in local-text
// indexing when a vault written by an older daemon is opened by a newer one.
//
// The routing reader changed the local-text profile fingerprint, and consent
// binds to the exact fingerprint. A synthetic vault is created with the daemon
// that predates the routing reader (EVAL_BIN_PRE), approved, stopped, and then
// opened by the daemon under test (EVAL_BIN, or a build of this checkout). The
// eval reports, per vault shape:
//
//   - whether consent is still active, and the status reason;
//   - documents searchable by their text before and after the upgrade;
//   - imports made after the upgrade that reach the index;
//   - whether semantic search is available;
//   - name-only hits and how many of them carry rendition warnings (must be 0).
//
// A fourth shape, "fresh", is created by the daemon under test. It simulates a
// crash by setting each finished local-text rendition job back to a running job
// with an expired lease and a started provider call, then restarts the daemon
// and counts jobs the daemon replays against jobs it quarantines as ambiguous.
//
// Every input is synthetic: made-up words, a stand-in embedding server with
// hash vectors, and example.test hosts. No model, network or download is used.
//
//	EVAL_BIN_PRE=/path/to/pre/docbank EVAL_BIN=/path/to/under-test/docbank EVAL_LABEL=after  EVAL_OUT=after.json  go test -tags "fts5 docbank_eval" ./scripts/fork-evals/local-text-upgrade
//	EVAL_BIN_PRE=/path/to/pre/docbank EVAL_BIN=/path/to/base/docbank       EVAL_LABEL=before EVAL_OUT=before.json go test -tags "fts5 docbank_eval" ./scripts/fork-evals/local-text-upgrade
//	go run -tags docbank_eval ./scripts/fork-evals/internal/evalkit/cmd/evalcompare before.json after.json
//
// Without EVAL_BIN_PRE the upgrade shapes are skipped. RESULTS.md holds the
// committed before/after summary.
package localtextupgrade

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"

	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

const (
	envPre         = "EVAL_BIN_PRE"
	profile        = "local-text"
	localTextJobID = "localtext.in-process-v1"
	// settle bounds each wait for the daemon to reach a state. A daemon that
	// lost consent never reaches it, so the wait ends at the bound.
	settle   = 40 * time.Second
	existing = 6 // documents imported before the upgrade

	serverDimensions = 8
)

// contentWords appear only in a document's text, and nameWords only in its file
// name, so a hit on either word says which part of the document matched.
var (
	contentWords = []string{"bramble", "quillon", "zephyr", "tundra", "lantern", "cobalt", "marlin", "fennel"}
	nameWords    = []string{"ottoman", "plinth", "sextant", "vellum", "wicker", "yonder", "gabion", "harrow"}
)

type document struct{ name, text, content, nameWord string }

func documents(from, to int) []document {
	docs := make([]document, 0, to-from)
	for i := from; i < to; i++ {
		docs = append(docs, document{
			name: nameWords[i] + "-notes.md", content: contentWords[i], nameWord: nameWords[i],
			text: "# Notes\n\nsynthetic " + contentWords[i] + " reading for the upgrade eval\n"})
	}
	return docs
}

type shape struct {
	name string
	// revoke withdraws consent and approves again before the upgrade.
	revoke bool
	// server saves an embedding server selection instead of the built-in model.
	server bool
}

var shapes = []shape{
	{name: "granted"},
	{name: "revoked-reapproved", revoke: true},
	{name: "saved-server", server: true},
}

func TestEval(t *testing.T) {
	bin := evalkit.Binary(t)
	result := evalkit.NewResult()
	if pre := os.Getenv(envPre); pre != "" {
		for _, s := range shapes {
			t.Run(s.name, func(t *testing.T) { upgrade(t, pre, bin, s, result) })
		}
	} else {
		t.Logf("%s is unset: upgrade shapes skipped", envPre)
	}
	t.Run("fresh", func(t *testing.T) { fresh(t, bin, result) })
	result.Report(t)
	// The checkout under test must keep every approval and replay its jobs. A
	// run against a supplied base binary (EVAL_BIN) reports its failures instead.
	if evalkit.Legacy() {
		return
	}
	for name, group := range result.Groups {
		require.Zero(t, group["name_hits_with_warnings"], "%s: a name match carries no rendition warnings", name)
		if name == "fresh" {
			require.InDelta(t, 1, group["jobs_replayed"], 0, "an interrupted local-text job is replayed")
			require.Zero(t, group["jobs_quarantined"])
			continue
		}
		require.InDelta(t, 1, group["consent_active_after"], 0, "%s: consent survives the upgrade", name)
		require.InDelta(t, group["indexed_before"], group["indexed_after"], 0, "%s: documents stay indexed", name)
		require.InDelta(t, group["imports"], group["imports_indexed"], 0, "%s: later imports reach the index", name)
		require.InDelta(t, 1, group["semantic_available"], 0, "%s: semantic search stays available", name)
	}
}

// lab is a scratch vault that two daemon binaries open in turn.
type lab struct {
	d      *evalkit.Daemon
	ctx    context.Context
	server string // saved embedding server URL
}

func newLab(ctx context.Context, t *testing.T, bin string) *lab {
	t.Helper()
	addr, stop, err := serve(ctx, sharedEmbedder())
	require.NoError(t, err)
	t.Cleanup(stop)
	d := evalkit.NewDaemon(t, bin, evalkit.DaemonOptions{})
	dir := filepath.Join(d.UserHome, ".kenn", "embeddings")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	record, err := json.Marshal(map[string]any{"pid": os.Getpid(), "network": "tcp", "address": addr,
		"service": "kit-embed", "version": "2", "started_at": "2026-01-01T00:00:00Z"})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("kit-embed.%d.json", os.Getpid())), record, 0o600))
	l := &lab{d: d, ctx: ctx}
	embedServer := httptest.NewServer(http.StripPrefix("/api/v1/servers/example", embeddingServer()))
	t.Cleanup(embedServer.Close)
	l.server = embedServer.URL + "/api/v1/servers/example"
	return l
}

type searchReport struct {
	ActualMode string `json:"actual_mode"`
	Results    []struct {
		Path     string   `json:"path"`
		Warnings []string `json:"warnings"`
	} `json:"results"`
}

func (l *lab) search(query, mode string) (searchReport, error) {
	body := map[string]any{"query": query, "mode": mode, "profile": profile, "limit": 10, "scope": map[string]any{"kind": "all_live"}}
	status, raw, err := l.d.HTTP(l.ctx, http.MethodPost, "/api/v1/search", body, nil)
	var report searchReport
	if err != nil {
		return report, err
	}
	if status != http.StatusOK {
		return report, fmt.Errorf("search %s %q: HTTP %d", mode, query, status)
	}
	return report, json.Unmarshal([]byte(raw), &report)
}

// found reports whether a lexical search for word returns the document at path.
func (l *lab) found(word, name string) bool {
	report, err := l.search(word, "lexical")
	return err == nil && slices.ContainsFunc(report.Results, func(r struct {
		Path     string   `json:"path"`
		Warnings []string `json:"warnings"`
	}) bool {
		return strings.HasSuffix(r.Path, "/"+name)
	})
}

// indexed counts documents a search for their own text word finds.
func (l *lab) indexed(docs []document) int {
	count := 0
	for _, doc := range docs {
		if l.found(doc.content, doc.name) {
			count++
		}
	}
	return count
}

// waitIndexed waits for every document to be found, and returns how many were.
func (l *lab) waitIndexed(docs []document) int {
	ctx, cancel := context.WithTimeout(l.ctx, settle)
	defer cancel()
	_ = evalkit.WaitFor(ctx, "documents indexed", func() bool { return l.indexed(docs) == len(docs) })
	return l.indexed(docs)
}

func (l *lab) upload(t *testing.T, docs []document) []uploaded {
	t.Helper()
	var receipts []uploaded
	for _, doc := range docs {
		status, raw, err := l.d.Upload(l.ctx, doc.name, doc.text, nil)
		require.NoError(t, err)
		require.Contains(t, []int{http.StatusOK, http.StatusCreated}, status, "upload %s: %s", doc.name, raw)
		var receipt struct {
			Node struct {
				ID               int64  `json:"id"`
				CurrentVersionID string `json:"current_version_id"`
			} `json:"node"`
		}
		require.NoError(t, json.Unmarshal([]byte(raw), &receipt))
		receipts = append(receipts, uploaded{receipt.Node.ID, receipt.Node.CurrentVersionID})
	}
	return receipts
}

type uploaded struct {
	nodeID  int64
	version string
}

func (l *lab) status() (active bool, state, reason string) {
	code, raw, err := l.d.HTTP(l.ctx, http.MethodGet, "/api/v1/processing/local/status", nil, nil)
	if err != nil || code != http.StatusOK {
		return false, "error", fmt.Sprintf("HTTP %d", code)
	}
	var status struct {
		Active bool   `json:"active"`
		State  string `json:"state"`
		Reason string `json:"reason"`
	}
	if json.Unmarshal([]byte(raw), &status) != nil {
		return false, "error", "decode"
	}
	return status.Active, status.State, status.Reason
}

// approve reviews and grants consent for the profile on one document.
func (l *lab) approve(t *testing.T, doc uploaded) {
	t.Helper()
	selector := map[string]any{"node_id": doc.nodeID, "content_version_id": doc.version, "profile": profile}
	code, raw, err := l.d.HTTP(l.ctx, http.MethodPost, "/api/v1/processing/plans", map[string]any{"selector": selector}, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, code, raw)
	var plan struct {
		Fingerprint string `json:"fingerprint"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &plan))
	code, raw, err = l.d.HTTP(l.ctx, http.MethodPost, "/api/v1/processing/consent/grants",
		map[string]any{"selector": selector, "plan_fingerprint": plan.Fingerprint}, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, code, raw)
}

func (l *lab) revoke(t *testing.T) {
	t.Helper()
	code, raw, err := l.d.HTTP(l.ctx, http.MethodPost, "/api/v1/processing/consent/revocations", nil, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, code, raw)
}

// setup turns on text indexing the way an operator does.
func (l *lab) setup(t *testing.T, s shape) {
	t.Helper()
	out, err := l.d.CLI(l.ctx, "processing", "local", "--server", "local")
	require.NoError(t, err, out)
	require.NoError(t, l.d.Refresh(l.ctx))
	l.waitCovered(t)
	if s.server {
		// A saved embedding server replaces the built-in model for local-text.
		out, err = l.d.CLI(l.ctx, "processing", "local", "--embedding-server", l.server, "--embedding-model", serverModel, "--embedding-dimensions", strconv.Itoa(serverDimensions))
		require.NoError(t, err, out)
		require.NoError(t, l.d.Refresh(l.ctx))
	}
}

// waitCovered waits until the built-in index reports it finished.
func (l *lab) waitCovered(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(l.ctx, settle)
	defer cancel()
	_ = evalkit.WaitFor(ctx, "index build", func() bool {
		_, err := os.Stat(filepath.Join(l.d.Home, "local-text.covered"))
		return err == nil
	})
}

// semanticWorks reports whether semantic search answers in semantic mode.
func (l *lab) semanticWorks(query string) bool {
	ctx, cancel := context.WithTimeout(l.ctx, settle)
	defer cancel()
	ok := false
	_ = evalkit.WaitFor(ctx, "semantic results", func() bool {
		report, err := l.search(query, "semantic")
		ok = err == nil && report.ActualMode == "semantic" && len(report.Results) > 0
		return ok
	})
	return ok
}

func upgrade(t *testing.T, pre, bin string, s shape, result *evalkit.Result) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	l := newLab(ctx, t, pre)
	group := result.Group("upgrade/" + s.name)
	require.NoError(t, l.d.Start(ctx))
	docs := documents(0, existing)
	receipts := l.upload(t, docs)
	l.setup(t, s)
	if s.revoke {
		l.revoke(t)
		l.approve(t, receipts[0])
	}
	group["indexed_before"] = float64(l.waitIndexed(docs))
	active, state, _ := l.status()
	group["consent_active_before"] = evalkit.Bool(active)
	require.Equal(t, "on", state, "the older daemon must be set up before the upgrade")
	require.NoError(t, l.d.Stop(ctx))

	// The daemon under test opens the same vault.
	l.d.Bin = bin
	require.NoError(t, l.d.Start(ctx))
	measureAfter(t, l, group, docs, documents(existing, len(contentWords)))
}

// measureAfter reports the state of an upgraded vault. later are imports made
// after the upgrade; their text and file names are searched like the others.
func measureAfter(t *testing.T, l *lab, group evalkit.Group, docs, later []document) {
	t.Helper()
	// Consent is read once the daemon is up. A daemon that dropped it never
	// recovers, so the first read is the answer.
	waitCtx, cancel := context.WithTimeout(l.ctx, settle)
	defer cancel()
	_ = evalkit.WaitFor(waitCtx, "consent active", func() bool { active, _, _ := l.status(); return active })
	active, state, reason := l.status()
	group["consent_active_after"] = evalkit.Bool(active)
	group["consent_withdrawn_reason"] = evalkit.Bool(reason == "consent_withdrawn")
	group["status_on"] = evalkit.Bool(state == "on")
	group["indexed_after"] = float64(l.waitIndexed(docs))

	l.upload(t, later)
	group["imports"] = float64(len(later))
	group["imports_indexed"] = float64(l.waitIndexed(later))

	group["semantic_available"] = evalkit.Bool(l.semanticWorks(docs[0].content))

	l.countNameHits(group, slices.Concat(docs, later))
}

// countNameHits searches each document by a word only its file name holds and
// records how many hits came back and how many carried rendition warnings.
func (l *lab) countNameHits(group evalkit.Group, docs []document) {
	for _, doc := range docs {
		report, err := l.search(doc.nameWord, "lexical")
		if err != nil {
			continue
		}
		for _, hit := range report.Results {
			if !strings.HasSuffix(hit.Path, "/"+doc.name) {
				continue
			}
			group["name_hits"]++
			if len(hit.Warnings) > 0 {
				group["name_hits_with_warnings"]++
			}
		}
	}
}

// fresh creates a vault with the daemon under test, where consent is granted
// by this daemon, then interrupts its local-text rendition jobs.
func fresh(t *testing.T, bin string, result *evalkit.Result) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	l := newLab(ctx, t, bin)
	group := result.Group("fresh")
	require.NoError(t, l.d.Start(ctx))
	docs := documents(0, existing)
	l.upload(t, docs)
	l.setup(t, shape{name: "fresh"})
	group["indexed"] = float64(l.waitIndexed(docs))
	group["semantic_available"] = evalkit.Bool(l.semanticWorks(docs[0].content))
	l.countNameHits(group, docs)
	require.NoError(t, l.d.Stop(ctx))

	jobID, interrupted := interruptLocalTextJobs(t, filepath.Join(l.d.Home, "docbank.db"))
	group["jobs_interrupted"] = float64(interrupted)
	require.NoError(t, l.d.Start(ctx))
	// A replayed job gets a second provider attempt; a quarantined one is
	// held for an operator. Either way the claim decision is made at startup.
	dbPath := filepath.Join(l.d.Home, "docbank.db")
	waitCtx, waitCancel := context.WithTimeout(ctx, settle)
	defer waitCancel()
	_ = evalkit.WaitFor(waitCtx, "interrupted job claimed", func() bool {
		replayed, quarantined := claimOutcome(t, dbPath, jobID)
		return replayed || quarantined
	})
	replayed, quarantined := claimOutcome(t, dbPath, jobID)
	group["jobs_replayed"] = evalkit.Bool(replayed)
	group["jobs_quarantined"] = evalkit.Bool(quarantined)
}

// interruptLocalTextJobs turns one finished local-text rendition job into one
// whose worker died in the middle of its provider call: running, lease expired,
// provider started, and no resume handle. It returns how many it changed. One
// job is enough to show the claim decision, and a replayed job holds the single
// rendition worker while it publishes over its earlier build.
func interruptLocalTextJobs(t *testing.T, dbPath string) (jobID string, changed int) {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT MIN(job_id) FROM rendition_jobs WHERE state='completed'
		AND json_extract(execution_identity_json,'$.authorization.provider_id')=?`, localTextJobID).Scan(&jobID))
	result, err := db.ExecContext(t.Context(), `
		UPDATE rendition_jobs SET state='running', phase='provider', provider_started=1,
			provider_resume_handle=NULL, claim_owner='crashed-worker', lease_expires_at='2000-01-01T00:00:00.000000000Z',
			failure_code=NULL
		WHERE job_id=?`, jobID)
	require.NoError(t, err)
	n, err := result.RowsAffected()
	require.NoError(t, err)
	// The waiters of an interrupted job still wait for its result.
	_, err = db.ExecContext(t.Context(), `UPDATE rendition_job_waiters SET state='waiting', failure_code=NULL WHERE job_id=?`, jobID)
	require.NoError(t, err)
	return jobID, int(n)
}

// claimOutcome reports whether the daemon replayed the interrupted job (a
// second provider attempt, or finished) or quarantined it for an operator.
func claimOutcome(t *testing.T, dbPath, jobID string) (replayed, quarantined bool) {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	var state string
	var attempts int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT state,provider_attempts FROM rendition_jobs WHERE job_id=?`, jobID).Scan(&state, &attempts))
	return attempts >= 2 || state == "completed", state == "operator_required"
}
