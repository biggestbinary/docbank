//go:build docbank_eval

// Package sectionsearch measures section-level search, black-box, against a
// built docbank binary.
//
// It imports synthetic Markdown documents (made-up pseudo-words only), each with
// several heading sections, turns on local text indexing with a stand-in
// embedding server, and sends authored section queries (a word from one
// section's body, or a word from its heading) plus absent-topic queries through
// POST /api/v1/search. The relevant answer to a query is one (document, section).
// It records, per mode (lexical, hybrid) and granularity:
//
//   - MRR@10 and recall@5/@10 at section level: a hit is relevant when it names
//     the right document and carries the right anchor_id in its locator;
//   - MRR@10 and recall@5/@10 at document level: the right document, any section;
//   - the share of hits that carry a locator, and of those the share whose
//     anchor, content hash and line span match the text outline and whose
//     anchor reads back through /api/v1/text-citations/section;
//   - the share of absent-topic queries that return no lexical hit;
//   - the ordered paths of every document-granularity query, so a before and an
//     after run show whether document rankings moved;
//   - a hard corpus of documents whose raw Markdown and rendition disagree or
//     are hard to cut (dropped and promoted headings, duplicate titles, formatted
//     headings, cross-section reference links, a large document), where every
//     hit that names a section is checked by reading that section back: its text
//     must contain the marker word the hit matched. A hit whose section does not
//     is a wrong placement and must never happen; a hit with no locator is a lost
//     locator, which is acceptable where placement cannot be proven;
//   - end-to-end search latency p50 and p95 on SQLite (store-level SQLite and PostgreSQL latency is in internal/store/search_section_latency_test.go).
//
// A binary that predates granularity answers 4xx to granularity "section" and
// attaches no locator: that is the "before", where a section is never named. The
// checkout under test must pass every check. PostgreSQL parity is covered by the
// backend contract tests, not by this eval.
//
//	EVAL_LABEL=after  EVAL_OUT=after.json  go test -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/section-search
//	EVAL_LABEL=before EVAL_OUT=before.json EVAL_BIN=/path/to/base/docbank go test -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/section-search
//	go run -tags docbank_eval ./scripts/fork-evals/internal/evalkit/cmd/evalcompare before.json after.json
//
// RESULTS.md holds the committed before/after summary. Timing varies per machine.
package sectionsearch

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

const (
	profile   = "local-text"
	settle    = 60 * time.Second
	limit     = 10
	documents = 10
	sections  = 6
	repeats   = 3
)

var syllables = []string{"bra", "quil", "zep", "tun", "lan", "cob", "mar", "fen", "ott", "plin", "sex", "vel", "wic", "yon", "gab", "har"}

// pseudo returns a made-up word that no other index maps to: four syllables
// read off the index in base 16.
func pseudo(i int) string {
	return syllables[i%16] + syllables[(i/16)%16] + syllables[(i/256)%16] + syllables[(i/4096)%16] + "x"
}

// padding makes each section longer than one embedding chunk, so a chunk lies
// inside one section. It repeats in every section, so it never tells them apart.
var padding = strings.Repeat("The filler record keeps the filler reading and the filler notes in the same order. ", 8)

type sectionSpec struct {
	title, bodyWord string
}

type docSpec struct {
	name     string
	title    string
	text     string
	sections []sectionSpec
}

// corpus builds documents of identical shape: a title and six sections. Each
// section has a heading word and a body word found nowhere else, and every
// section repeats a few filler words, so a document match says little about
// which of its sections answers a query.
func corpus() []docSpec {
	var docs []docSpec
	for d := range documents {
		spec := docSpec{name: fmt.Sprintf("doc-%02d.md", d), title: "Ledger " + pseudo(d*100)}
		var text strings.Builder
		fmt.Fprintf(&text, "# %s\n\nA short summary of the filler reading, the filler notes and the filler record.\n\n", spec.title)
		for s := range sections {
			sec := sectionSpec{title: "Part " + pseudo(d*100+s+1), bodyWord: pseudo(5000 + d*10 + s)}
			spec.sections = append(spec.sections, sec)
			fmt.Fprintf(&text, "## %s\n\nThe filler reading covers %s and the filler notes cover %s.\n\n%s\n\n", sec.title, sec.bodyWord, "record "+pseudo(9000+d*10+s), padding)
		}
		spec.text = text.String()
		docs = append(docs, spec)
	}
	return docs
}

type query struct {
	id, text, kind string // body, heading or absent
	doc            string
	title          string // the heading text of the answering section
}

func queries(docs []docSpec) []query {
	var out []query
	for d, doc := range docs {
		for s, sec := range doc.sections {
			if (d+s)%2 == 0 {
				out = append(out, query{id: fmt.Sprintf("body-%d-%d", d, s), kind: "body", text: sec.bodyWord, doc: doc.name, title: sec.title})
			} else {
				out = append(out, query{id: fmt.Sprintf("heading-%d-%d", d, s), kind: "heading", text: strings.TrimPrefix(sec.title, "Part "), doc: doc.name, title: sec.title})
			}
		}
	}
	for i := range 12 {
		out = append(out, query{id: fmt.Sprintf("absent-%d", i), kind: "absent", text: pseudo(20000 + i)})
	}
	return out
}

type locator struct {
	AnchorID      string   `json:"anchor_id"`
	HeadingPath   []string `json:"heading_path"`
	ContentSHA256 string   `json:"content_sha256"`
	LineStart     int      `json:"line_start"`
	LineEnd       int      `json:"line_end"`
	RuneStart     int      `json:"rune_start"`
	RuneEnd       int      `json:"rune_end"`
}

type hit struct {
	Path    string   `json:"path"`
	Excerpt string   `json:"excerpt"`
	Locator *locator `json:"locator"`
}

type report struct {
	Code       string `json:"code"`
	ActualMode string `json:"actual_mode"`
	Results    []hit  `json:"results"`
	Coverage   struct {
		ScopedDocuments   int `json:"scoped_documents"`
		CompleteDocuments int `json:"complete_documents"`
	} `json:"coverage"`
}

type section struct {
	Start         int    `json:"start"`
	End           int    `json:"end"`
	Level         int    `json:"level"`
	Title         string `json:"title_markdown"`
	AnchorID      string `json:"anchor_id"`
	ContentSHA256 string `json:"content_sha256"`
	LineStart     int    `json:"line_start"`
	LineEnd       int    `json:"line_end"`
}

type outlinePage struct {
	Sections   []section `json:"sections"`
	NextOffset *int      `json:"next_offset"`
}

type imported struct {
	spec     docSpec
	citation map[string]any
	sections []section
	byTitle  map[string]section
}

type lab struct {
	t   *testing.T
	ctx context.Context
	d   *evalkit.Daemon
}

func (l *lab) post(path string, body, into any) (int, string) {
	l.t.Helper()
	status, raw, err := l.d.HTTP(l.ctx, http.MethodPost, path, body, nil)
	require.NoError(l.t, err)
	if status == http.StatusOK && into != nil {
		require.NoError(l.t, json.Unmarshal([]byte(raw), into), raw)
	}
	return status, raw
}

// load imports a document, waits for its rendition, and reads its outline.
func (l *lab) load(spec docSpec) *imported {
	l.t.Helper()
	status, raw, err := l.d.Upload(l.ctx, spec.name, spec.text, nil)
	require.NoError(l.t, err)
	require.Contains(l.t, []int{http.StatusOK, http.StatusCreated}, status, raw)
	var receipt struct {
		Node struct {
			ID               int64  `json:"id"`
			CurrentVersionID string `json:"current_version_id"`
		} `json:"node"`
	}
	require.NoError(l.t, json.Unmarshal([]byte(raw), &receipt))
	var window struct {
		VaultID      string `json:"vault_id"`
		AttachmentID string `json:"attachment_id"`
		BuildID      string `json:"build_id"`
		Checksum     string `json:"checksum"`
	}
	ctx, cancel := context.WithTimeout(l.ctx, settle)
	defer cancel()
	require.NoError(l.t, evalkit.WaitFor(ctx, "rendition of "+spec.name, func() bool {
		out, _ := l.d.CLI(l.ctx, "rendition", "window", "id:"+strconv.FormatInt(receipt.Node.ID, 10), "--json", "--max-chars", "64")
		return json.Unmarshal([]byte(out), &window) == nil && window.AttachmentID != ""
	}))
	doc := &imported{spec: spec, byTitle: map[string]section{}, citation: map[string]any{"version": 1, "vault_uid": window.VaultID,
		"node_id": receipt.Node.ID, "content_version_id": receipt.Node.CurrentVersionID, "content_sha256": evalkit.SHA256Hex([]byte(spec.text)),
		"rendition_attachment_id": window.AttachmentID, "build_id": window.BuildID, "rendition_sha256": window.Checksum, "start": 0, "end": 1}}
	for offset := 0; ; {
		var page outlinePage
		status, raw := l.post("/api/v1/text-citations/outline", map[string]any{"citation": doc.citation, "offset": offset}, &page)
		require.Equal(l.t, http.StatusOK, status, raw)
		doc.sections = append(doc.sections, page.Sections...)
		if page.NextOffset == nil {
			break
		}
		offset = *page.NextOffset
	}
	for _, s := range doc.sections {
		if s.Level == 2 {
			doc.byTitle[strings.TrimSpace(strings.TrimLeft(s.Title, "# "))] = s
		}
	}
	return doc
}

// readback returns the text a section locator reads back to.
func (l *lab) readback(doc *imported, anchor string) string {
	var page struct {
		Text string `json:"text"`
	}
	status, _ := l.post("/api/v1/text-citations/section", map[string]any{"citation": doc.citation,
		"anchor_id": anchor, "offset": 0, "max_chars": 16000}, &page)
	if status != http.StatusOK {
		return ""
	}
	return page.Text
}

func (l *lab) search(text, mode, granularity string) (int, report, time.Duration) {
	l.t.Helper()
	body := map[string]any{"query": text, "mode": mode, "profile": profile, "limit": limit, "scope": map[string]any{"kind": "all_live"}}
	if granularity != "" {
		body["granularity"] = granularity
	}
	started := time.Now()
	status, raw, err := l.d.HTTP(l.ctx, http.MethodPost, "/api/v1/search", body, nil)
	elapsed := time.Since(started)
	require.NoError(l.t, err)
	var out report
	if status == http.StatusOK {
		require.NoError(l.t, json.Unmarshal([]byte(raw), &out), raw)
	}
	return status, out, elapsed
}

// resolves reports whether a locator matches the text outline and reads back
// through the section endpoint by its anchor.
func (l *lab) resolves(doc *imported, loc *locator) bool {
	for _, s := range doc.sections {
		if s.AnchorID != loc.AnchorID {
			continue
		}
		if s.ContentSHA256 != loc.ContentSHA256 || s.LineStart != loc.LineStart || s.LineEnd != loc.LineEnd {
			return false
		}
		var page struct {
			Text string `json:"text"`
		}
		status, _ := l.post("/api/v1/text-citations/section", map[string]any{"citation": doc.citation,
			"anchor_id": loc.AnchorID, "offset": 0, "max_chars": 16000}, &page)
		return status == http.StatusOK && page.Text != ""
	}
	return false
}

type tally struct{ mrr, recall5, recall10 float64 }

func (t *tally) add(rank int) {
	if rank == 0 {
		return
	}
	t.mrr += 1 / float64(rank)
	if rank <= 5 {
		t.recall5++
	}
	if rank <= 10 {
		t.recall10++
	}
}

func TestEval(t *testing.T) {
	bin := evalkit.Binary(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Minute)
	defer cancel()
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
	require.NoError(t, d.Start(ctx))
	l := &lab{t: t, ctx: ctx, d: d}
	out, err := d.CLI(ctx, "processing", "local", "--server", "local")
	require.NoError(t, err, out)
	require.NoError(t, d.Refresh(ctx))
	covered := filepath.Join(d.Home, "local-text.covered")
	require.NoError(t, evalkit.WaitFor(ctx, "index build", func() bool { _, err := os.Stat(covered); return err == nil }))

	specs := corpus()
	loaded := map[string]*imported{}
	for _, spec := range specs {
		loaded[spec.name] = l.load(spec)
		require.Len(t, loaded[spec.name].byTitle, sections, "outline of %s", spec.name)
	}
	hard := hardCorpus()
	hardLoaded := make([]*imported, len(hard))
	for i, spec := range hard {
		hardLoaded[i] = l.load(spec.docSpec)
	}
	all := queries(specs)
	// Semantic and hybrid hits need the embedding index of every document.
	require.NoError(t, evalkit.WaitFor(ctx, "semantic results", func() bool {
		for _, q := range all {
			status, rep, _ := l.search(q.text, "hybrid", "")
			if status != http.StatusOK || rep.ActualMode != "hybrid" ||
				rep.Coverage.ScopedDocuments != len(specs)+len(hard) || rep.Coverage.CompleteDocuments != len(specs)+len(hard) {
				return false
			}
		}
		return true
	}))

	result := evalkit.NewResult()
	result.Group("setup")["documents"] = float64(len(specs))
	result.Group("setup")["sections"] = float64(len(specs) * sections)
	result.Group("setup")["queries"] = float64(len(all))

	type system struct{ mode, granularity string }
	systems := []system{{"lexical", ""}, {"lexical", "section"}, {"hybrid", ""}, {"hybrid", "section"}}
	validity := result.Group("locators/lexical/section")
	for _, sys := range systems {
		name := sys.mode + "/" + map[string]string{"": "document", "section": "section"}[sys.granularity]
		g := result.Group("quality/" + name)
		var sectionTally, documentTally tally
		var answerable, absent, absentClean int
		var latencies []float64
		supported := true
		for _, q := range all {
			status, rep, _ := l.search(q.text, sys.mode, sys.granularity)
			if status != http.StatusOK {
				require.True(t, evalkit.Legacy() && sys.granularity == "section", "%s %s answered HTTP %d", name, q.id, status)
				supported = false
				g["http_status"] = float64(status)
				break
			}
			for range repeats {
				_, _, elapsed := l.search(q.text, sys.mode, sys.granularity)
				latencies = append(latencies, float64(elapsed.Microseconds())/1000)
			}
			if os.Getenv("EVAL_DEBUG") != "" && sys.mode == "lexical" && sys.granularity == "section" && q.id == "body-0-0" {
				for _, h := range rep.Results {
					t.Logf("DBG %s %+v", h.Path, h.Locator)
				}
				_, raw, _ := d.HTTP(ctx, http.MethodPost, "/api/v1/search", map[string]any{"query": q.text, "mode": "lexical", "profile": profile, "limit": limit, "scope": map[string]any{"kind": "all_live"}, "granularity": "section"}, nil)
				t.Logf("RAW %s", raw)
			}
			paths := make([]string, len(rep.Results))
			for i, h := range rep.Results {
				paths[i] = path.Base(h.Path)
			}
			if sys.granularity == "" {
				result.AddSample("ranking/"+name+"/"+q.id, map[string]string{"paths": strings.Join(paths, ",")})
			}
			if q.kind == "absent" {
				absent++
				if len(rep.Results) == 0 {
					absentClean++
				}
				continue
			}
			answerable++
			want := loaded[q.doc].byTitle[q.title]
			docRank, secRank := 0, 0
			for i, h := range rep.Results {
				if path.Base(h.Path) != q.doc {
					continue
				}
				if docRank == 0 {
					docRank = i + 1
				}
				if secRank == 0 && h.Locator != nil && h.Locator.AnchorID == want.AnchorID && want.AnchorID != "" {
					secRank = i + 1
				}
			}
			documentTally.add(docRank)
			sectionTally.add(secRank)
			hits := result.Group("locators/" + name)
			for _, h := range rep.Results {
				if strings.HasPrefix(path.Base(h.Path), "hard-") {
					continue // the hard corpus is measured on its own terms
				}
				hits["hits"]++
				if h.Locator == nil {
					continue
				}
				hits["hits_with_locator"]++
				if sys.mode == "lexical" && sys.granularity == "section" {
					if h.Locator.AnchorID != "" && len(h.Locator.HeadingPath) > 0 && h.Locator.RuneEnd > h.Locator.RuneStart && h.Locator.LineEnd >= h.Locator.LineStart {
						validity["complete"]++
					}
					if l.resolves(loaded[path.Base(h.Path)], h.Locator) {
						validity["resolving"]++
					}
				}
			}
		}
		g["supported"] = evalkit.Bool(supported)
		if !supported {
			continue
		}
		n := float64(answerable)
		g["section_mrr_at_10"] = evalkit.Round(sectionTally.mrr / n)
		g["section_recall_at_5"] = evalkit.Round(sectionTally.recall5 / n)
		g["section_recall_at_10"] = evalkit.Round(sectionTally.recall10 / n)
		g["document_mrr_at_10"] = evalkit.Round(documentTally.mrr / n)
		g["document_recall_at_5"] = evalkit.Round(documentTally.recall5 / n)
		g["document_recall_at_10"] = evalkit.Round(documentTally.recall10 / n)
		g["answerable_queries"] = n
		g["absent_queries"] = float64(absent)
		g["absent_with_no_hits"] = float64(absentClean)
		g["latency_ms_p50"] = evalkit.Round(evalkit.Percentile(latencies, 0.5))
		g["latency_ms_p95"] = evalkit.Round(evalkit.Percentile(latencies, 0.95))
	}
	if validity["hits_with_locator"] > 0 {
		validity["pct_complete"] = pct(validity["complete"], validity["hits_with_locator"])
		validity["pct_resolving"] = pct(validity["resolving"], validity["hits_with_locator"])
	}
	hardMetrics(l, result, hard, hardLoaded)
	result.Report(t)

	if evalkit.Legacy() {
		return
	}
	for name, g := range result.Groups {
		if strings.HasPrefix(name, "hard/") {
			require.Zero(t, g["wrong_placements"], "%s: no hit may name a section that does not hold its text", name)
		}
	}
	// The semantic lane names the section holding most of a chunk, and no
	// section for a chunk it cannot place. Sections here are longer than a
	// chunk, so every chunk lies inside one.
	lexical, hybrid := result.Groups["quality/lexical/section"], result.Groups["quality/hybrid/section"]
	require.EqualValues(t, 1, lexical["supported"])
	require.GreaterOrEqual(t, lexical["section_mrr_at_10"], 0.95, "lexical section queries find their own section first")
	require.EqualValues(t, 1, lexical["section_recall_at_5"])
	require.EqualValues(t, 1, hybrid["supported"])
	require.GreaterOrEqual(t, hybrid["section_mrr_at_10"], 0.9)
	require.EqualValues(t, result.Groups["locators/hybrid/section"]["hits"], result.Groups["locators/hybrid/section"]["hits_with_locator"], "every hybrid section hit names its section")
	require.EqualValues(t, 1, hybrid["section_recall_at_5"])
	for _, name := range []string{"lexical/document", "hybrid/document"} {
		g := result.Groups["quality/"+name]
		require.GreaterOrEqual(t, g["document_mrr_at_10"], 0.95, name)
		require.GreaterOrEqual(t, g["section_mrr_at_10"], 0.95, "%s: the best-matching section is attached to the document hit", name)
	}
	require.EqualValues(t, result.Groups["quality/lexical/section"]["absent_queries"], result.Groups["quality/lexical/section"]["absent_with_no_hits"])
	require.EqualValues(t, 100, validity["pct_complete"])
	require.EqualValues(t, 100, validity["pct_resolving"], "every section locator resolves")
}

func pct(part, whole float64) float64 { return evalkit.Round(100 * part / whole) }
