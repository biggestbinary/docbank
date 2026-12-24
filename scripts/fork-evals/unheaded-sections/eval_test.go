//go:build docbank_eval

// Package unheadedsections measures what a search hit says about where it sits
// in a long document that has no headings, black-box, against a built docbank
// binary.
//
// It imports synthetic documents: a plain-text file, a JSON file and a PDF with
// no headings, and a Markdown control with headings. Every paragraph, entry or
// page carries one made-up word found nowhere else. For about 20 of those
// words per document it sends a lexical search at section granularity through
// POST /api/v1/search, and records:
//
//   - how many sections the retained-text outline lists for the document;
//   - the share of hits that carry a locator, and the share whose locator reads
//     back (through /api/v1/text-citations/section) to text that holds the word;
//   - the characters a reader must open to check a hit: the size of its section;
//   - the ordered paths of every document-granularity query, so a before and an
//     after run show whether document rankings moved.
//
// A binary that predates unheaded parts reports one section and no locator for
// an unheaded document: that is the "before". The checkout under test must pass
// every check.
//
//	EVAL_LABEL=after  EVAL_OUT=after.json  go test -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/unheaded-sections
//	EVAL_LABEL=before EVAL_OUT=before.json EVAL_BIN=/path/to/base/docbank go test -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/unheaded-sections
//	go run -tags docbank_eval ./scripts/fork-evals/internal/evalkit/cmd/evalcompare before.json after.json
//
// Every input is synthetic.
package unheadedsections

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document/media/mediatest"
	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

const (
	profile = "local-text"
	settle  = 60 * time.Second
	samples = 20 // markers queried per document
)

var syllables = []string{"bra", "quil", "zep", "tun", "lan", "cob", "mar", "fen", "ott", "plin", "sex", "vel", "wic", "yon", "gab", "har"}

// pseudo returns a made-up word no other index maps to.
func pseudo(i int) string {
	return syllables[i%16] + syllables[(i/16)%16] + syllables[(i/256)%16] + "x"
}

type document struct {
	name, mediaType string
	data            []byte
	markers         []string // one per paragraph, entry or page
}

const filler = "The filler record keeps the filler reading and the filler notes in the same order."

func corpus() []document {
	var text, js strings.Builder
	var textMarkers, jsonMarkers, pdfMarkers, headedMarkers []string
	for i := range 400 {
		marker := pseudo(i)
		textMarkers = append(textMarkers, marker)
		fmt.Fprintf(&text, "Paragraph %d covers %s. %s\n\n", i, marker, filler)
	}
	js.WriteString("{\"entries\": [\n")
	for i := range 300 {
		marker := pseudo(1000 + i)
		jsonMarkers = append(jsonMarkers, marker)
		fmt.Fprintf(&js, "  {\"id\": %d, \"note\": \"entry about %s\", \"detail\": \"%s\"},\n", i, marker, filler)
	}
	js.WriteString("  {\"id\": -1}\n]}\n")
	var pages []string
	for i := range 24 {
		marker := pseudo(2000 + i)
		pdfMarkers = append(pdfMarkers, marker)
		pages = append(pages, fmt.Sprintf("Page %d covers %s. %s", i+1, marker, strings.Repeat(filler+" ", 14)))
	}
	var headed strings.Builder
	headed.WriteString("# Ledger\n\n")
	for i := range 6 {
		marker := pseudo(3000 + i)
		headedMarkers = append(headedMarkers, marker)
		fmt.Fprintf(&headed, "## Part %d\n\nCovers %s. %s\n\n", i, marker, strings.Repeat(filler+" ", 8))
	}
	return []document{
		{name: "unheaded.txt", mediaType: "text/plain", data: []byte(text.String()), markers: textMarkers},
		{name: "unheaded.json", mediaType: "application/json", data: []byte(js.String()), markers: jsonMarkers},
		{name: "unheaded.pdf", mediaType: "application/pdf", data: mediatest.PDFTextPages(pages, false), markers: pdfMarkers},
		{name: "headed.md", mediaType: "text/markdown", data: []byte(headed.String()), markers: headedMarkers},
	}
}

type locator struct {
	AnchorID  string `json:"anchor_id"`
	RuneStart int    `json:"rune_start"`
	RuneEnd   int    `json:"rune_end"`
}

type report struct {
	ActualMode string `json:"actual_mode"`
	Coverage   struct {
		CompleteDocuments int `json:"complete_documents"`
	} `json:"coverage"`
	Results []struct {
		Path    string   `json:"path"`
		Locator *locator `json:"locator"`
	} `json:"results"`
}

type lab struct {
	t   *testing.T
	ctx context.Context
	d   *evalkit.Daemon
}

func (l *lab) upload(doc document) (nodeID int64, versionID string) {
	l.t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {fmt.Sprintf(`form-data; name="file"; filename=%q`, doc.name)},
		"Content-Type":        {doc.mediaType}})
	require.NoError(l.t, err)
	_, err = part.Write(doc.data)
	require.NoError(l.t, err)
	require.NoError(l.t, form.Close())
	sum := sha256.Sum256(doc.data)
	status, raw, err := l.d.HTTP(l.ctx, http.MethodPost, "/api/v1/uploads?"+url.Values{"parent_path": {"/eval"}, "name": {doc.name}}.Encode(),
		body.Bytes(), map[string]string{"Content-Type": form.FormDataContentType(),
			"X-Docbank-Blob-Hash": hex.EncodeToString(sum[:]), "X-Docbank-Blob-Size": strconv.Itoa(len(doc.data))})
	require.NoError(l.t, err)
	require.Contains(l.t, []int{http.StatusOK, http.StatusCreated}, status, raw)
	var receipt struct {
		Node struct {
			ID               int64  `json:"id"`
			CurrentVersionID string `json:"current_version_id"`
		} `json:"node"`
	}
	require.NoError(l.t, json.Unmarshal([]byte(raw), &receipt))
	return receipt.Node.ID, receipt.Node.CurrentVersionID
}

// citation waits for the document's rendition and returns a citation for it.
func (l *lab) citation(doc document, nodeID int64, versionID string) map[string]any {
	l.t.Helper()
	var window struct {
		VaultID      string `json:"vault_id"`
		AttachmentID string `json:"attachment_id"`
		BuildID      string `json:"build_id"`
		Checksum     string `json:"checksum"`
	}
	ctx, cancel := context.WithTimeout(l.ctx, settle)
	defer cancel()
	require.NoError(l.t, evalkit.WaitFor(ctx, "rendition of "+doc.name, func() bool {
		out, _ := l.d.CLI(l.ctx, "rendition", "window", "id:"+strconv.FormatInt(nodeID, 10), "--json", "--profile", profile, "--max-chars", "64")
		return json.Unmarshal([]byte(out), &window) == nil && window.AttachmentID != ""
	}))
	return map[string]any{"version": 1, "vault_uid": window.VaultID, "node_id": nodeID, "content_version_id": versionID,
		"content_sha256": evalkit.SHA256Hex(doc.data), "rendition_attachment_id": window.AttachmentID,
		"build_id": window.BuildID, "rendition_sha256": window.Checksum, "start": 0, "end": 1}
}

func (l *lab) post(path string, body, into any) int {
	l.t.Helper()
	status, raw, err := l.d.HTTP(l.ctx, http.MethodPost, path, body, nil)
	require.NoError(l.t, err)
	if status == http.StatusOK && into != nil {
		require.NoError(l.t, json.Unmarshal([]byte(raw), into), raw)
	}
	return status
}

// sections counts the outline entries below the document itself.
func (l *lab) sections(citation map[string]any) int {
	l.t.Helper()
	for offset := 0; ; {
		var page struct {
			Total      int  `json:"total"`
			NextOffset *int `json:"next_offset"`
		}
		require.Equal(l.t, http.StatusOK, l.post("/api/v1/text-citations/outline", map[string]any{"citation": citation, "offset": offset}, &page))
		if page.NextOffset == nil {
			return page.Total - 1
		}
		offset = *page.NextOffset
	}
}

// readback returns the text a locator's anchor reads back to, or "".
func (l *lab) readback(citation map[string]any, anchor string) string {
	var page struct {
		Text string `json:"text"`
	}
	if l.post("/api/v1/text-citations/section", map[string]any{"citation": citation, "anchor_id": anchor, "offset": 0, "max_chars": 16000}, &page) != http.StatusOK {
		return ""
	}
	return page.Text
}

func (l *lab) search(query, granularity string) report {
	return l.searchMode(query, "lexical", granularity)
}

func (l *lab) searchMode(query, mode, granularity string) report {
	l.t.Helper()
	body := map[string]any{"query": query, "mode": mode, "profile": profile, "limit": 10, "scope": map[string]any{"kind": "all_live"}}
	if granularity != "" {
		body["granularity"] = granularity
	}
	status, raw, err := l.d.HTTP(l.ctx, http.MethodPost, "/api/v1/search", body, nil)
	require.NoError(l.t, err)
	require.Equal(l.t, http.StatusOK, status, raw)
	var out report
	require.NoError(l.t, json.Unmarshal([]byte(raw), &out), raw)
	return out
}

func TestEval(t *testing.T) {
	bin := evalkit.Binary(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	defer cancel()
	d := evalkit.NewDaemon(t, bin, evalkit.DaemonOptions{})
	d.ServeEmbedder(t)
	require.NoError(t, d.Start(ctx))
	l := &lab{t: t, ctx: ctx, d: d}
	docs := corpus()
	type stored struct {
		node    int64
		version string
	}
	ids := map[string]stored{}
	for _, doc := range docs {
		node, version := l.upload(doc)
		ids[doc.name] = stored{node, version}
	}
	out, err := d.CLI(ctx, "processing", "local", "--server", "local")
	require.NoError(t, err, out)
	require.NoError(t, d.Refresh(ctx))
	require.NoError(t, evalkit.WaitFor(ctx, "index build", func() bool {
		_, err := os.Stat(filepath.Join(d.Home, "local-text.covered"))
		return err == nil
	}))

	// Hybrid results need every document's embedding index.
	require.NoError(t, evalkit.WaitFor(ctx, "semantic results", func() bool {
		for _, doc := range docs {
			rep := l.searchMode(doc.markers[0], "hybrid", "section")
			if rep.ActualMode != "hybrid" || rep.Coverage.CompleteDocuments != len(docs) {
				return false
			}
		}
		return true
	}))

	result := evalkit.NewResult()
	for _, doc := range docs {
		g := result.Group("doc/" + doc.name)
		citation := l.citation(doc, ids[doc.name].node, ids[doc.name].version)
		g["sections"] = float64(l.sections(citation))
		var queried, found, located, readable, chars float64
		anchors := map[string]struct{}{}
		for i := 0; i < len(doc.markers); i += max(1, len(doc.markers)/samples) {
			marker := doc.markers[i]
			queried++
			rep := l.search(marker, "section")
			result.AddSample("ranking/"+doc.name+"/"+marker, map[string]string{"paths": strings.Join(paths(l.search(marker, "")), ",")})
			for _, hit := range rep.Results {
				if path.Base(hit.Path) != doc.name {
					continue
				}
				found++
				if hit.Locator == nil || hit.Locator.AnchorID == "" {
					break
				}
				located++
				anchors[hit.Locator.AnchorID] = struct{}{}
				chars += float64(hit.Locator.RuneEnd - hit.Locator.RuneStart)
				if strings.Contains(l.readback(citation, hit.Locator.AnchorID), marker) {
					readable++
				}
				break
			}
		}
		// One document must stay one result per section, never two for one section.
		var hybridResults, hybridMax, hybridUnplaced float64
		for i := 0; i < len(doc.markers); i += max(1, len(doc.markers)/samples) {
			count := 0.0
			for _, hit := range l.searchMode(doc.markers[i], "hybrid", "section").Results {
				if path.Base(hit.Path) == doc.name {
					count++
					if hit.Locator == nil {
						hybridUnplaced++
					}
				}
			}
			hybridResults += count
			hybridMax = max(hybridMax, count)
		}
		g["hybrid_section_results_per_query"] = evalkit.Round(hybridResults / queried)
		g["hybrid_section_results_max"] = hybridMax
		g["hybrid_section_results_without_locator"] = hybridUnplaced
		g["queries"], g["document_found"], g["hit_with_locator"], g["locator_reads_back_to_word"] = queried, found, located, readable
		g["distinct_anchors_cited"] = float64(len(anchors))
		if located > 0 {
			g["mean_cited_section_chars"] = evalkit.Round(chars / located)
		}
	}
	result.Report(t)

	if evalkit.Legacy() {
		return
	}
	for _, doc := range docs {
		g := result.Groups["doc/"+doc.name]
		require.InDelta(t, g["queries"], g["document_found"], 0, "%s: every sampled word finds its document", doc.name)
		require.InDelta(t, g["queries"], g["hit_with_locator"], 0, "%s: every hit names a section", doc.name)
		require.InDelta(t, g["queries"], g["locator_reads_back_to_word"], 0, "%s: every locator reads back to text holding the word", doc.name)
		if strings.HasPrefix(doc.name, "unheaded") {
			require.Greater(t, g["sections"], 1.0, "%s: a long unheaded document is more than one section", doc.name)
			require.LessOrEqual(t, g["mean_cited_section_chars"], 16000.0, "%s: a cited part fits one read", doc.name)
		}
	}
}

func paths(rep report) []string {
	out := make([]string, len(rep.Results))
	for i, hit := range rep.Results {
		out[i] = path.Base(hit.Path)
	}
	return out
}
