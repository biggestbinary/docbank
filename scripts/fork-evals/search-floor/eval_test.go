//go:build docbank_eval

// Package searchfloor measures per-lane raw scores, the min_similarity floor
// and the reported search mode, black-box against a built docbank binary.
//
// It seeds a scratch vault with 24 synthetic documents (made-up pseudo-words
// only, in fixture.json) and replaces the shared embedding server with a
// stand-in that returns deterministic hash vectors, so it needs no model,
// network or download. Retrieval quality is scored by embedding/eval.Evaluate
// with one system per mode and floor, as scripts/rerank-eval does. It records:
//
//   - absent-topic accuracy: the share of absent-topic queries that return no hit;
//   - present-topic recall@10 and MRR for lexical, semantic and hybrid search;
//   - a sweep of floors from 0.05 to 0.5, with the lowest floor that rejects
//     every absent query while keeping semantic recall within 0.05 of the
//     unfloored run;
//   - the share of hits that carry the raw score of each lane that returned them
//     (from the no-floor pass);
//   - requests whose actual mode differs from the requested mode, with reasons.
//
// A binary without the floor reports every swept floor as unsupported (HTTP
// 422). The stand-in vectors set the similarity scale, so the chosen floor
// shows the mechanism and not a value for a real model: calibrate a production
// floor against that model's own scores. Edit fixture.json to change the cases.
//
//	EVAL_LABEL=after  EVAL_OUT=after.json  go test -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/search-floor
//	EVAL_LABEL=before EVAL_OUT=before.json EVAL_BIN=/path/to/base/docbank go test -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/search-floor
//	go run -tags docbank_eval ./scripts/fork-evals/internal/evalkit/cmd/evalcompare before.json after.json
//
// RESULTS.md holds the committed before/after summary.
package searchfloor

import (
	"context"
	_ "embed"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	embeddingeval "go.kenn.io/docbank/document/embedding/eval"
	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

const (
	profile            = "local-text"
	noEmbeddingProfile = "docbank-pdf-text"
	recallTolerance    = 0.05
	readyTimeout       = 90 * time.Second
)

var (
	floors = []*float64{nil, new(0.05), new(0.1), new(0.15), new(0.2), new(0.3), new(0.4), new(0.5)}
	modes  = []string{"lexical", "semantic", "hybrid"}
)

//go:embed fixture.json
var fixtureJSON []byte

type fixture struct {
	Limit    int         `json:"limit"`
	Synonyms [][2]string `json:"synonyms"`
	Docs     []struct {
		Name string `json:"name"`
		Text string `json:"text"`
	} `json:"docs"`
	Queries []fixtureQuery `json:"queries"`
}

type fixtureQuery struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"` // "present" or "absent"
	Text     string   `json:"text"`
	Relevant []string `json:"relevant"`
}

func loadFixture(t *testing.T) fixture {
	t.Helper()
	var f fixture
	require.NoError(t, json.Unmarshal(fixtureJSON, &f))
	return f
}

// hit is one search result as the API reports it.
type hit struct {
	Path          string   `json:"path"`
	LexicalRank   int      `json:"lexical_rank"`
	LexicalScore  *float64 `json:"lexical_score"`
	SemanticRank  int      `json:"semantic_rank"`
	SemanticScore *float64 `json:"semantic_score"`
}

type report struct {
	Code          string   `json:"code"`
	ActualMode    string   `json:"actual_mode"`
	Results       []hit    `json:"results"`
	Degradations  []string `json:"degradations"`
	RequestedMode string   `json:"requested_mode"`
}

func (r report) names() []string {
	out := make([]string, len(r.Results))
	for i, h := range r.Results {
		out[i] = path.Base(h.Path)
	}
	return out
}

type vault struct {
	d        *evalkit.Daemon
	embedder *embedder
}

func (v *vault) search(ctx context.Context, query, mode, profileName string, floor *float64, limit int) (int, report) {
	body := map[string]any{"query": query, "mode": mode, "profile": profileName, "limit": limit,
		"scope": map[string]any{"kind": "all_live"}}
	if floor != nil {
		body["min_similarity"] = *floor
	}
	status, raw, err := v.d.HTTP(ctx, http.MethodPost, "/api/v1/search", body, nil)
	var out report
	if err != nil || json.Unmarshal([]byte(raw), &out) != nil {
		return status, report{}
	}
	return status, out
}

func (v *vault) coveredPath() string { return filepath.Join(v.d.Home, "local-text.covered") }

func (v *vault) covered() bool {
	_, err := os.Stat(v.coveredPath())
	return err == nil
}

func TestEval(t *testing.T) {
	f := loadFixture(t)
	bin := evalkit.Binary(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	defer cancel()

	emb := newEmbedder(f.Synonyms)
	addr, stop, err := emb.serve(ctx)
	require.NoError(t, err)
	t.Cleanup(stop)
	d := evalkit.NewDaemon(t, bin, evalkit.DaemonOptions{})
	v := &vault{d: d, embedder: emb}
	registerEmbedder(t, d, addr)
	require.NoError(t, d.Start(ctx))
	for _, doc := range f.Docs {
		d.MustUpload(t, doc.Name, doc.Text)
	}

	result := evalkit.NewResult()
	setup, err := d.CLI(ctx, "processing", "local", "--server", "local")
	// The checkout under test must set up. A supplied legacy binary may not,
	// and then it measures nothing here.
	if err != nil && evalkit.Legacy() {
		result.Group("setup")["supported"] = 0
		result.AddSample("setup", map[string]string{"error": firstLine(setup)})
		result.Report(t)
		return
	}
	require.NoError(t, err, setup)
	require.NoError(t, d.Refresh(ctx))
	readyCtx, readyCancel := context.WithTimeout(ctx, readyTimeout)
	defer readyCancel()
	require.NoError(t, evalkit.WaitFor(readyCtx, "index build", v.covered))
	require.NoError(t, evalkit.WaitFor(readyCtx, "semantic results", func() bool {
		status, r := v.search(ctx, f.Queries[0].Text, "semantic", profile, nil, f.Limit)
		return status == http.StatusOK && len(r.Results) > 0
	}))
	result.Group("setup")["supported"] = 1
	result.Group("setup")["documents"] = float64(len(f.Docs))

	rows := measureQuality(ctx, t, v, f, result)
	require.NoError(t, unexpectedRefusal(rows))
	measureModes(ctx, t, v, f, result)
	result.Report(t)

	// A binary that predates the floor cannot meet these checks; its run is
	// the "before" side of the comparison.
	if slices.ContainsFunc(rows["semantic"], func(row qualityRow) bool { return row.unsupported != 0 }) {
		return
	}
	for _, mode := range modes {
		g := result.Groups["scores/"+mode]
		require.InDelta(t, g["lexical_returned"], g["lexical_with_score"], 0, "%s: every lexical hit carries its score", mode)
		require.InDelta(t, g["semantic_returned"], g["semantic_with_score"], 0, "%s: every semantic hit carries its score", mode)
	}
	if floor, ok := chooseFloor(rows["semantic"]); ok {
		require.InDelta(t, 1, rowAt(rows["hybrid"], floor).absent, 0, "the chosen floor rejects every absent query in hybrid mode")
	}
}

// registerEmbedder tells the scratch daemon where the stand-in embedding
// server listens, by writing the runtime record the shared server would write.
func registerEmbedder(t *testing.T, d *evalkit.Daemon, addr string) {
	t.Helper()
	dir := filepath.Join(d.UserHome, ".kenn", "embeddings")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	record, err := json.Marshal(map[string]any{
		"pid": os.Getpid(), "network": "tcp", "address": addr, "service": "kit-embed", "version": "2",
		"started_at": "2026-01-01T00:00:00Z"})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("kit-embed.%d.json", os.Getpid())), record, 0o600))
}

// qualityRow is one system's measurement: a mode at a floor.
type qualityRow struct {
	floor       *float64
	unsupported int // HTTP status of a refused floor, 0 when supported
	absent      float64
	recall, mrr float64
}

// runner answers evaluation queries from the live daemon. It also scores the
// absent-topic queries and counts lane scores for every system it runs.
type runner struct {
	ctx     context.Context
	v       *vault
	f       fixture
	systems map[string]system
	absent  map[string][][]string // system ID -> names returned per absent query
	refused map[string]int        // system ID -> HTTP status that was not 200
	scores  map[string]*scorePresence
}

type system struct {
	mode  string
	floor *float64
}

func (r *runner) Search(_ context.Context, sys embeddingeval.System, _ embeddingeval.Corpus, query embeddingeval.Query) (embeddingeval.SearchResult, error) {
	s := r.systems[sys.ID]
	if _, done := r.absent[sys.ID]; !done {
		r.absent[sys.ID] = nil
		for _, q := range r.f.Queries {
			if q.Kind != "absent" {
				continue
			}
			status, rep := r.v.search(r.ctx, q.Text, s.mode, profile, s.floor, r.f.Limit)
			r.note(sys.ID, status, rep)
			r.absent[sys.ID] = append(r.absent[sys.ID], rep.names())
		}
	}
	status, rep := r.v.search(r.ctx, query.Text, s.mode, profile, s.floor, r.f.Limit)
	r.note(sys.ID, status, rep)
	return embeddingeval.SearchResult{DocumentIDs: rep.names()}, nil
}

func (r *runner) note(id string, status int, rep report) {
	if status != http.StatusOK {
		r.refused[id] = status
		return
	}
	if r.systems[id].floor == nil {
		r.scores[id] = r.scores[id].add(rep.Results)
	}
}

func measureQuality(ctx context.Context, t *testing.T, v *vault, f fixture, result *evalkit.Result) map[string][]qualityRow {
	t.Helper()
	corpus := embeddingeval.Corpus{ID: "synthetic-search-floor", Version: "1"}
	for _, doc := range f.Docs {
		corpus.Documents = append(corpus.Documents, embeddingeval.Document{ID: doc.Name, Text: doc.Text})
	}
	var absentQueries int
	for _, q := range f.Queries {
		if q.Kind == "absent" {
			absentQueries++
			continue
		}
		judgments := make([]embeddingeval.Judgment, len(q.Relevant))
		for i, name := range q.Relevant {
			judgments[i] = embeddingeval.Judgment{DocumentID: name, Grade: 1}
		}
		corpus.Queries = append(corpus.Queries, embeddingeval.Query{ID: q.ID, Text: q.Text, Judgments: judgments})
	}
	r := &runner{ctx: ctx, v: v, f: f, systems: map[string]system{}, absent: map[string][][]string{},
		refused: map[string]int{}, scores: map[string]*scorePresence{}}
	var systems []embeddingeval.System
	for _, mode := range modes {
		for _, floor := range floors {
			if mode == "lexical" && floor != nil {
				continue
			}
			id := systemID(mode, floor)
			r.systems[id] = system{mode: mode, floor: floor}
			systems = append(systems, embeddingeval.System{ID: id, RecipeFingerprint: id})
		}
	}
	report, err := embeddingeval.Evaluate(ctx, corpus, systems, 1, r)
	require.NoError(t, err)

	rows := map[string][]qualityRow{}
	for _, sr := range report.Systems {
		id := sr.System.ID
		s := r.systems[id]
		row := qualityRow{floor: s.floor}
		group := result.Group("quality/" + id)
		if status, refused := r.refused[id]; refused {
			row.unsupported = status
			group["supported"] = 0
			group["http_status"] = float64(status)
		} else {
			noHits := 0
			for _, names := range r.absent[id] {
				if len(names) == 0 {
					noHits++
				}
			}
			row.absent = float64(noHits) / float64(absentQueries)
			row.recall, row.mrr = sr.Aggregate.RecallAt10.Mean, sr.Aggregate.MRR.Mean
			group["supported"] = 1
			group["absent_accuracy"] = evalkit.Round(row.absent)
			group["recall_at_10"] = evalkit.Round(row.recall)
			group["mrr"] = evalkit.Round(row.mrr)
			for _, names := range r.absent[id] {
				group["absent_hits"] += float64(len(names))
			}
		}
		rows[s.mode] = append(rows[s.mode], row)
		if sp := r.scores[id]; sp != nil {
			sg := result.Group("scores/" + s.mode)
			sg["lexical_with_score"], sg["lexical_returned"] = float64(sp.lexicalScored), float64(sp.lexicalReturned)
			sg["semantic_with_score"], sg["semantic_returned"] = float64(sp.semanticScored), float64(sp.semanticReturned)
		}
	}
	chosen := "none"
	semantic := rows["semantic"]
	if !slices.ContainsFunc(semantic, func(row qualityRow) bool { return row.unsupported != 0 }) {
		if floor, ok := chooseFloor(semantic); ok {
			chosen = strconv.FormatFloat(floor, 'f', -1, 64)
		}
	}
	result.AddSample("chosen_floor", map[string]string{"floor": chosen})
	return rows
}

// unexpectedRefusal returns an error for any refused system unless a supplied
// legacy binary rejected a floor it predates (HTTP 422). The checkout under
// test must answer every request.
func unexpectedRefusal(rows map[string][]qualityRow) error {
	for mode, modeRows := range rows {
		for _, row := range modeRows {
			legacyRejection := evalkit.Legacy() && row.floor != nil && row.unsupported == http.StatusUnprocessableEntity
			if row.unsupported != 0 && !legacyRejection {
				return fmt.Errorf("%s at floor %v answered HTTP %d", mode, row.floor, row.unsupported)
			}
		}
	}
	return nil
}

func systemID(mode string, floor *float64) string {
	if floor == nil {
		return mode + "/floor=none"
	}
	return mode + "/floor=" + strconv.FormatFloat(*floor, 'f', -1, 64)
}

// scorePresence counts, per lane, the hits a lane returned and those that
// carry the lane's raw score.
type scorePresence struct{ lexicalReturned, lexicalScored, semanticReturned, semanticScored int }

func (p *scorePresence) add(hits []hit) *scorePresence {
	if p == nil {
		p = &scorePresence{}
	}
	for _, h := range hits {
		if h.LexicalRank > 0 {
			p.lexicalReturned++
			if h.LexicalScore != nil {
				p.lexicalScored++
			}
		}
		if h.SemanticRank > 0 {
			p.semanticReturned++
			if h.SemanticScore != nil {
				p.semanticScored++
			}
		}
	}
	return p
}

// chooseFloor returns the lowest floor that rejects every absent query and
// keeps recall within recallTolerance of the unfloored row, which comes first.
func chooseFloor(rows []qualityRow) (float64, bool) {
	base := rows[0].recall
	for _, row := range rows[1:] {
		if row.floor != nil && row.absent == 1 && row.recall >= base-recallTolerance {
			return *row.floor, true
		}
	}
	return 0, false
}

func rowAt(rows []qualityRow, floor float64) qualityRow {
	for _, row := range rows {
		if row.floor != nil && *row.floor == floor {
			return row
		}
	}
	return qualityRow{}
}

// measureModes records how the daemon reports the mode it actually ran, in an
// index that is ready, a profile without embeddings, and a rebuilding index.
func measureModes(ctx context.Context, t *testing.T, v *vault, f fixture, result *evalkit.Result) {
	t.Helper()
	query := f.Queries[0].Text
	group := result.Group("modes")
	record := func(scenario, mode string, status int, rep report) {
		attrs := map[string]string{"status": strconv.Itoa(status), "code": rep.Code, "actual": rep.ActualMode,
			"degradations": strings.Join(rep.Degradations, ",")}
		result.AddSample("modes/"+scenario+"/"+mode, attrs)
		group["requests"]++
		switch {
		case status != http.StatusOK:
			group["refused"]++
		case rep.ActualMode == "":
			group["not_reported"]++
		case rep.ActualMode != mode:
			group["actual_differs"]++
			if len(rep.Degradations) > 0 {
				group["actual_differs_with_reason"]++
			}
		}
	}
	for _, mode := range modes {
		status, rep := v.search(ctx, query, mode, profile, nil, f.Limit)
		record("index ready", mode, status, rep)
	}
	// A profile with no embedding binding: hybrid has no vector lane to run.
	status, rep := v.search(ctx, query, "hybrid", noEmbeddingProfile, nil, f.Limit)
	record("profile without embeddings", "hybrid", status, rep)

	// Built-in index rebuilding: hold embedding, queue a new document, restart.
	release := v.embedder.hold()
	t.Cleanup(release)
	v.d.MustUpload(t, "late-doc.txt", f.Docs[0].Text)
	require.NoError(t, v.d.Stop(ctx))
	require.NoError(t, os.Remove(v.coveredPath()))
	require.NoError(t, v.d.Start(ctx))
	for _, mode := range []string{"hybrid", "semantic"} {
		status, rep := v.search(ctx, query, mode, profile, nil, f.Limit)
		record("index rebuilding", mode, status, rep)
	}
	release()
	waitCtx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	require.NoError(t, evalkit.WaitFor(waitCtx, "index rebuild", v.covered))
}

func firstLine(value string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(value), "\n")
	return line[:min(len(line), 120)]
}
