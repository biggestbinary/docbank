//go:build docbank_eval

// Package sectionanchors measures how a vault names the sections of retained
// Markdown, black-box, against a built docbank binary.
//
// It imports synthetic Markdown documents (made-up pseudo-words only), turns on
// local text indexing with a stand-in embedding server, and for each document
// reads the outline and every section through the HTTP API. It records:
//
//   - heading sections (the root entry is not counted), and the share of
//     documents whose sections carry a non-empty heading path;
//   - sections that are only the retained envelope (frontmatter read as a heading);
//   - anchor stability: the share of sections whose anchor_id is unchanged after
//     the same bytes are imported again (a re-render), after the document is
//     moved and renamed, and after one sibling section is edited;
//   - content-hash stability: sections keep content_sha256 after a re-render
//     and a move, and only the edited section and its parents change it after a
//     sibling edit;
//   - line-span accuracy: the share of sections whose line_start..line_end
//     reproduce the section's text in the retained Markdown;
//   - lexical segments and units a document produces, and indexing time.
//
// A binary that predates anchors (EVAL_BIN at the base commit) reports no anchor
// or line fields, so those shares are 0: that is the "before". The checkout under
// test must pass every check. Every input is synthetic.
//
//	EVAL_LABEL=after  EVAL_OUT=after.json  go test -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/section-anchors
//	EVAL_LABEL=before EVAL_OUT=before.json EVAL_BIN=/path/to/base/docbank go test -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/section-anchors
//	go run -tags docbank_eval ./scripts/fork-evals/internal/evalkit/cmd/evalcompare before.json after.json
//
// RESULTS.md holds the committed before/after summary. Timing varies per machine.
package sectionanchors

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"

	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

const (
	profile = "local-text"
	settle  = 60 * time.Second
)

// words are made-up pseudo-words; no real term appears in a document.
var words = []string{"bramble", "quillon", "zephyr", "tundra", "lantern", "cobalt", "marlin", "fennel",
	"ottoman", "plinth", "sextant", "vellum", "wicker", "yonder", "gabion", "harrow"}

func word(i int) string { return words[i%len(words)] }

func paragraph(seed int) string {
	return fmt.Sprintf("%s %s %s reading for the anchor eval, %s and %s.", word(seed), word(seed+3), word(seed+5), word(seed+7), word(seed+11))
}

type document struct{ name, text string }

// corpus builds documents with the shapes sectioned text takes: nested
// headings, repeated sibling titles, a preamble, Setext headings, headings in
// code, and text with no heading at all.
func corpus() []document {
	var docs []document
	var handbook strings.Builder
	handbook.WriteString("# Handbook\n\n" + paragraph(0) + "\n\n")
	for part := range 3 {
		fmt.Fprintf(&handbook, "## Part %s\n\n%s\n\n", word(part), paragraph(part+1))
		for _, title := range []string{"Overview", "Notes", "Notes", "Details"} {
			fmt.Fprintf(&handbook, "### %s\n\n%s\n\n", title, paragraph(part*7+len(title)))
		}
	}
	docs = append(docs, document{"handbook.md", handbook.String()})
	docs = append(docs, document{"preamble.md", paragraph(2) + "\n\n" + paragraph(4) + "\n\n# First\n\n" + paragraph(6) + "\n\n# Second\n\n" + paragraph(8) + "\n"})
	// Setext H2 sections whose only content is the underline must keep it.
	docs = append(docs, document{"setext-empty.md", "Overview\n---\n\n## Next\n\n" + paragraph(14) + "\n\nEmpty one\n---\n\n---\n\nEmpty two\n---\n"})
	docs = append(docs, document{"setext.md", "Alpha title\n===========\n\n" + paragraph(9) + "\n\nBeta sub\n--------\n\n" + paragraph(10) + "\n"})
	docs = append(docs, document{"code.md", "# Real\n\n" + paragraph(1) + "\n\n```\n# not a heading\n```\n\n- # not a heading\n\n## Child\n\n" + paragraph(3) + "\n"})
	docs = append(docs, document{"plain.md", paragraph(12) + "\n" + paragraph(13) + "\n" + paragraph(14) + "\n"})
	var many strings.Builder
	for i := range 40 {
		fmt.Fprintf(&many, "## Entry %s %d\n\n%s\n\n", word(i), i%9, paragraph(i))
	}
	docs = append(docs, document{"many.md", "# Register\n\n" + many.String()})
	docs = append(docs, document{"unicode.md", "# Caf\u00e9 notes & \"quotes\"\n\n" + paragraph(5) + "\n\n## \u754c\u306e \u30bf\u30a4\u30c8\u30eb\n\n" + paragraph(6) + "\n\n## !!!\n\n" + paragraph(7) + "\n"})
	return docs
}

// section is one outline entry as the API reports it.
type section struct {
	Start         int      `json:"start"`
	End           int      `json:"end"`
	Level         int      `json:"level"`
	Title         string   `json:"title_markdown"`
	AnchorID      string   `json:"anchor_id"`
	HeadingPath   []string `json:"heading_path"`
	ContentSHA256 string   `json:"content_sha256"`
	LineStart     int      `json:"line_start"`
	LineEnd       int      `json:"line_end"`
}

type outlinePage struct {
	Sections   []section `json:"sections"`
	NextOffset *int      `json:"next_offset"`
	Total      int       `json:"total"`
}

type imported struct {
	nodeID    int64
	versionID string
	hash      string
	citation  map[string]any
	markdown  []rune
	sections  []section
	text      map[int]string // section start -> text read through read section
}

type lab struct {
	t   *testing.T
	ctx context.Context
	d   *evalkit.Daemon
}

func (l *lab) post(path string, body any, into any) (int, string) {
	l.t.Helper()
	status, raw, err := l.d.HTTP(l.ctx, http.MethodPost, path, body, nil)
	require.NoError(l.t, err)
	if status == http.StatusOK && into != nil {
		require.NoError(l.t, json.Unmarshal([]byte(raw), into), raw)
	}
	return status, raw
}

// importDoc uploads one document and waits until its text is retained.
func (l *lab) importDoc(name, text string) *imported {
	l.t.Helper()
	status, raw, err := l.d.Upload(l.ctx, name, text, nil)
	require.NoError(l.t, err)
	require.Contains(l.t, []int{http.StatusOK, http.StatusCreated}, status, raw)
	var receipt struct {
		Node struct {
			ID               int64  `json:"id"`
			CurrentVersionID string `json:"current_version_id"`
		} `json:"node"`
	}
	require.NoError(l.t, json.Unmarshal([]byte(raw), &receipt))
	return &imported{nodeID: receipt.Node.ID, versionID: receipt.Node.CurrentVersionID, hash: evalkit.SHA256Hex([]byte(text))}
}

// citation waits for the document's rendition and builds a citation of [0,1).
func (l *lab) openRendition(doc *imported) bool {
	l.t.Helper()
	ctx, cancel := context.WithTimeout(l.ctx, settle)
	defer cancel()
	var window struct {
		VaultID      string `json:"vault_id"`
		AttachmentID string `json:"attachment_id"`
		BuildID      string `json:"build_id"`
		Checksum     string `json:"checksum"`
		Text         string `json:"text"`
		EOF          bool   `json:"eof"`
		NextOffset   int    `json:"next_offset"`
	}
	out := ""
	_ = evalkit.WaitFor(ctx, "rendition", func() bool {
		out, _ = l.d.CLI(l.ctx, "rendition", "window", "id:"+strconv.FormatInt(doc.nodeID, 10), "--json", "--max-chars", "16000")
		return json.Unmarshal([]byte(out), &window) == nil && window.AttachmentID != ""
	})
	if window.AttachmentID == "" {
		return false
	}
	doc.citation = map[string]any{"version": 1, "vault_uid": window.VaultID, "node_id": doc.nodeID,
		"content_version_id": doc.versionID, "content_sha256": doc.hash,
		"rendition_attachment_id": window.AttachmentID, "build_id": window.BuildID,
		"rendition_sha256": window.Checksum, "start": 0, "end": 1}
	text := window.Text
	for !window.EOF {
		out, err := l.d.CLI(l.ctx, "rendition", "window", "id:"+strconv.FormatInt(doc.nodeID, 10), "--json",
			"--max-chars", "16000", "--offset", strconv.Itoa(window.NextOffset), "--attachment", window.AttachmentID)
		require.NoError(l.t, err, out)
		var next = window
		next.Text = ""
		require.NoError(l.t, json.Unmarshal([]byte(out), &next), out)
		text += next.Text
		window = next
	}
	doc.markdown = []rune(text)
	return true
}

// readOutline fetches every outline page and then every section's text.
func (l *lab) readOutline(doc *imported) bool {
	l.t.Helper()
	doc.sections, doc.text = nil, map[int]string{}
	for offset := 0; ; {
		var page outlinePage
		status, raw := l.post("/api/v1/text-citations/outline", map[string]any{"citation": doc.citation, "offset": offset}, &page)
		if status != http.StatusOK {
			l.t.Logf("outline %d: HTTP %d %s", doc.nodeID, status, raw)
			return false
		}
		doc.sections = append(doc.sections, page.Sections...)
		if page.NextOffset == nil {
			break
		}
		offset = *page.NextOffset
	}
	for _, s := range doc.sections {
		var page struct {
			Text string `json:"text"`
		}
		status, raw := l.post("/api/v1/text-citations/section", map[string]any{"citation": doc.citation,
			"section": map[string]any{"start": s.Start, "end": s.End}, "offset": 0, "max_chars": 16000}, &page)
		if status != http.StatusOK {
			l.t.Logf("section %d [%d,%d): HTTP %d %s", doc.nodeID, s.Start, s.End, status, raw)
			return false
		}
		doc.text[s.Start] = page.Text
	}
	return true
}

func (l *lab) load(name, text string) *imported {
	l.t.Helper()
	doc := l.importDoc(name, text)
	require.True(l.t, l.openRendition(doc), "rendition for %s", name)
	require.True(l.t, l.readOutline(doc), "outline for %s", name)
	return doc
}

// lineText returns lines [start, end] (1-based, inclusive) of the body after the
// retained envelope, joined with LF.
func lineText(markdown []rune, start, end int) string {
	lines := strings.Split(strings.ReplaceAll(string(markdown), "\r\n", "\n"), "\n")
	if strings.HasPrefix(string(markdown), "---\ndocbank:") {
		for i := 1; i < len(lines); i++ {
			if lines[i] == "---" {
				lines = lines[i+1:]
				break
			}
		}
	}
	if start < 1 || end < start || end > len(lines) {
		return "\x00invalid"
	}
	return strings.Join(lines[start-1:end], "\n")
}

// trimmed is the expected side of a line-span check: trailing whitespace goes,
// and so does a "---" unit separator, which stands on a line of its own after a
// blank line. A "---" straight under a text line is a Setext underline and
// stays. It is written out here and does not call the code under test.
func trimmed(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	for {
		text = strings.TrimRight(text, " \t\r\n")
		if text == "---" {
			return ""
		}
		if !strings.HasSuffix(text, "\n\n---") {
			return text
		}
		text = strings.TrimSuffix(text, "---")
	}
}

func anchors(doc *imported) map[string]section {
	result := map[string]section{}
	for _, s := range doc.sections {
		if s.Level > 0 && s.AnchorID != "" {
			result[s.AnchorID] = s
		}
	}
	return result
}

func share(part, whole int) float64 {
	if whole == 0 {
		return 0
	}
	return evalkit.Round(100 * float64(part) / float64(whole))
}

// editSibling changes the text of the second level-2 section of a document.
func editSibling(text string) string {
	first := strings.Index(text, "\n## ")
	second := strings.Index(text[first+1:], "\n## ")
	if first < 0 || second < 0 {
		return text + "\nedited"
	}
	at := first + 1 + second
	next := strings.Index(text[at+1:], "\n")
	return text[:at+1+next] + "\n\nan added sentence about " + word(9) + " and " + word(2) + "." + text[at+1+next:]
}

func TestEval(t *testing.T) {
	bin := evalkit.Binary(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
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

	result := evalkit.NewResult()
	docs := corpus()
	loaded := make([]*imported, len(docs))
	started := time.Now()
	for i, doc := range docs {
		loaded[i] = l.load(doc.name, doc.text)
	}
	indexSeconds := time.Since(started).Seconds()

	shape, spans, ids := result.Group("shape"), result.Group("line_spans"), result.Group("ids")
	for i, doc := range loaded {
		withPath := false
		for _, s := range doc.sections {
			// The root entry covers the whole text and is no heading section.
			if s.Level == 0 {
				continue
			}
			shape["sections"]++
			if strings.HasPrefix(s.Title, "docbank:") || strings.Contains(s.Title, "docbank-sanitized-markdown") ||
				s.Level > 0 && strings.HasPrefix(strings.TrimSpace(s.Title), "contract:") {
				shape["envelope_sections"]++
			}
			if len(s.HeadingPath) > 0 {
				withPath = true
				shape["sections_with_heading_path"]++
			}
			if s.AnchorID != "" {
				ids["sections_with_anchor"]++
			}
			if s.LineStart > 0 {
				spans["with_line_span"]++
				if trimmed(lineText(doc.markdown, s.LineStart, s.LineEnd)) == trimmed(doc.text[s.Start]) {
					spans["exact"]++
				}
			}
		}
		shape["documents"]++
		if withPath {
			shape["documents_with_heading_path"]++
		}
		_ = i
	}
	shape["pct_documents_with_heading_path"] = share(int(shape["documents_with_heading_path"]), int(shape["documents"]))
	spans["sections"] = shape["sections"]
	spans["pct_exact"] = share(int(spans["exact"]), int(spans["sections"]))
	ids["sections"] = shape["sections"]
	ids["pct_with_anchor"] = share(int(ids["sections_with_anchor"]), int(ids["sections"]))

	stability := func(group string, build func(i int, doc document) *imported) {
		g := result.Group(group)
		for i, doc := range docs {
			again := build(i, doc)
			before := anchors(loaded[i])
			now := anchors(again)
			for id := range before {
				g["anchored_sections"]++
				if _, ok := now[id]; ok {
					g["anchor_unchanged"]++
				}
			}
			for _, s := range loaded[i].sections {
				if s.Level == 0 {
					continue
				}
				g["sections"]++
				if s.AnchorID != "" {
					if match, ok := now[s.AnchorID]; ok && match.ContentSHA256 == s.ContentSHA256 {
						g["content_unchanged"]++
					}
				}
			}
		}
		g["pct_anchor_unchanged"] = share(int(g["anchor_unchanged"]), int(g["sections"]))
		g["pct_content_hash_unchanged"] = share(int(g["content_unchanged"]), int(g["sections"]))
	}
	stability("stability/re_render", func(_ int, doc document) *imported { return l.load("again-"+doc.name, doc.text) })
	stability("stability/move_rename", func(i int, doc document) *imported {
		target := "/eval/renamed-" + doc.name
		out, err := d.CLI(ctx, "document", "move", "id:"+strconv.FormatInt(loaded[i].nodeID, 10), target)
		require.NoError(t, err, out)
		moved := *loaded[i]
		require.True(t, l.readOutline(&moved))
		return &moved
	})
	stability("stability/sibling_edit", func(_ int, doc document) *imported {
		return l.load("edited-"+doc.name, editSibling(doc.text))
	})
	edit := result.Group("stability/sibling_edit")
	// An edit changes the hash of the edited section and its parents only.
	edit["sections_with_changed_hash"] = edit["sections"] - edit["content_unchanged"]

	// Anchor reads: pick every anchor and read the section by it.
	reads := result.Group("read_by_anchor")
	for _, doc := range loaded {
		for _, s := range doc.sections {
			if s.Level == 0 || s.AnchorID == "" {
				continue
			}
			reads["attempted"]++
			var page struct {
				Text string `json:"text"`
			}
			status, _ := l.post("/api/v1/text-citations/section", map[string]any{"citation": doc.citation,
				"anchor_id": s.AnchorID, "offset": 0, "max_chars": 16000}, &page)
			if status == http.StatusOK && page.Text == doc.text[s.Start] {
				reads["matched"]++
			}
		}
	}

	require.NoError(t, d.Stop(ctx))
	db, err := sql.Open("sqlite", filepath.Join(d.Home, "docbank.db"))
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	index := result.Group("indexing")
	var units, segments, builds int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM rendition_units`).Scan(&units))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM rendition_lexical_segments`).Scan(&segments))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM rendition_builds`).Scan(&builds))
	index["builds"], index["units"], index["lexical_segments"] = float64(builds), float64(units), float64(segments)
	index["import_to_outline_seconds"] = evalkit.Round(indexSeconds)
	var pathed int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM rendition_units WHERE heading_path_json <> '[]'`).Scan(&pathed))
	index["units_with_heading_path"] = float64(pathed)
	index["lexical_segments_with_heading_path"] = float64(countPathedSegments(t, ctx, db))
	result.Report(t)

	if evalkit.Legacy() {
		return
	}
	require.Zero(t, shape["envelope_sections"], "the retained envelope is never a section")
	require.EqualValues(t, 100, spans["pct_exact"], "every line span reproduces its section")
	require.EqualValues(t, 100, ids["pct_with_anchor"])
	for _, group := range []string{"stability/re_render", "stability/move_rename"} {
		require.EqualValues(t, 100, result.Groups[group]["pct_anchor_unchanged"], group)
		require.EqualValues(t, 100, result.Groups[group]["pct_content_hash_unchanged"], group)
	}
	require.EqualValues(t, 100, edit["pct_anchor_unchanged"], "an edit keeps every anchor")
	require.Positive(t, edit["sections_with_changed_hash"], "an edit changes the edited section's hash")
	require.Less(t, edit["sections_with_changed_hash"], edit["sections"], "an edit leaves other sections' hashes alone")
	require.Equal(t, reads["attempted"], reads["matched"], "every anchor reads its own section")
}

// countPathedSegments counts lexical segments whose unit has a heading path.
func countPathedSegments(t *testing.T, ctx context.Context, db *sql.DB) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM rendition_lexical_segments s
		JOIN rendition_units u ON u.build_id=s.build_id AND u.unit_id=s.unit_id WHERE u.heading_path_json <> '[]'`).Scan(&n))
	return n
}
