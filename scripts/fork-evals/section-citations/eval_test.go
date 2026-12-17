//go:build docbank_eval

// Package sectioncitations measures what happens to a saved section citation
// when the document is rendered again, black-box, against a built docbank binary.
//
// A consumer saves, for each section of a synthetic document, its anchor_id (or
// unambiguous heading_slug alias) and its content_sha256, as the outline
// reports them. It then imports a re-rendered variant of the document, takes the
// variant's own citation, and reads each saved section back by anchor. The
// variants are an identical re-render, CRLF line endings, a preface that shifts
// every line, one edited sibling section, a renamed heading, a removed section,
// and a new section that makes a saved leaf alias ambiguous.
//
// The truth for each saved citation comes from the variant's own outline and
// range reads, not from the code under test: its section is unchanged, changed,
// or missing, comparing text with CRLF and trailing separators ignored. The eval
// counts, per class:
//
//   - unchanged sections that still resolve to their text;
//   - changed sections that fail closed instead of returning new text under the
//     old citation (a wrong section);
//   - missing or ambiguous anchors that fail closed, and how many do so with the
//     typed section_missing status.
//
// The binary under test sends expected_content_sha256 with every read. A binary
// that predates it (EVAL_BIN at the base commit) cannot be given the hash, so
// the eval reads by anchor alone, which is what a consumer could do there: that
// is the "before". The checkout under test must pass every check.
//
//	EVAL_LABEL=after  EVAL_OUT=after.json  go test -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/section-citations
//	EVAL_LABEL=before EVAL_OUT=before.json EVAL_BIN=/path/to/base/docbank go test -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/section-citations
//	go run -tags docbank_eval ./scripts/fork-evals/internal/evalkit/cmd/evalcompare before.json after.json
//
// RESULTS.md holds the committed before/after summary. Every input is synthetic.
package sectioncitations

import (
	"context"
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

	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

const settle = 60 * time.Second

// words are made-up pseudo-words; no real term appears in a document.
var words = []string{"bramble", "quillon", "zephyr", "tundra", "lantern", "cobalt", "marlin", "fennel",
	"ottoman", "plinth", "sextant", "vellum", "wicker", "yonder", "gabion", "harrow"}

func word(i int) string { return words[i%len(words)] }

func paragraph(seed int) string {
	return fmt.Sprintf("%s %s %s reading for the citation eval, %s and %s.", word(seed), word(seed+3), word(seed+5), word(seed+7), word(seed+11))
}

type document struct{ name, text string }

// corpus has nested headings with repeated sibling titles, a long flat register,
// and a preamble with Unicode titles.
func corpus() []document {
	var handbook strings.Builder
	handbook.WriteString("# Handbook\n\n" + paragraph(0) + "\n\n")
	for part := range 3 {
		fmt.Fprintf(&handbook, "## Part %s\n\n%s\n\n", word(part), paragraph(part+1))
		for _, title := range []string{"Overview", "Notes", "Notes", "Details"} {
			fmt.Fprintf(&handbook, "### %s\n\n%s\n\n", title, paragraph(part*7+len(title)))
		}
	}
	var register strings.Builder
	for i := range 12 {
		fmt.Fprintf(&register, "## Entry %s %d\n\n%s\n\n", word(i), i%9, paragraph(i))
	}
	return []document{
		{"handbook.md", handbook.String()},
		{"register.md", "# Register\n\n" + register.String()},
		{"notes.md", paragraph(2) + "\n\n# Caf\u00e9 notes\n\n" + paragraph(6) + "\n\n## \u754c\u306e \u30bf\u30a4\u30c8\u30eb\n\n" + paragraph(7) + "\n\n## Closing\n\n" + paragraph(8) + "\n"},
	}
}

// variant is a re-render of a document.
type variant struct {
	name  string
	apply func(text string) string
}

func variants() []variant {
	return []variant{
		{"same_bytes", func(s string) string { return s }},
		{"crlf", func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }},
		{"shifted_lines", func(s string) string { return "A preface the extractor now emits.\n\n\n" + s }},
		{"sibling_edited", editSecondSection},
		{"heading_renamed", func(s string) string {
			if strings.Contains(s, "### Overview") {
				return strings.Replace(s, "### Overview", "### Summary", 1)
			}
			return strings.Replace(s, "## Closing", "## Epilogue", 1)
		}},
		{"section_removed", dropLastSection},
		{"alias_collision", func(s string) string {
			return s + "\n### Part Bramble\n\n" + paragraph(4) + "\n\n## Closing\n\n" + paragraph(5) + "\n"
		}},
	}
}

func editSecondSection(text string) string {
	first := strings.Index(text, "\n## ")
	if first < 0 {
		return text + "\nedited"
	}
	second := strings.Index(text[first+1:], "\n## ")
	if second < 0 {
		return text + "\nedited"
	}
	at := first + 1 + second
	next := strings.Index(text[at+1:], "\n")
	return text[:at+1+next] + "\n\nan added sentence about " + word(9) + " and " + word(2) + "." + text[at+1+next:]
}

func dropLastSection(text string) string {
	at := strings.LastIndex(text, "\n## ")
	if at < 0 {
		return text
	}
	return text[:at+1]
}

// section is one outline entry as the API reports it.
type section struct {
	Start         int    `json:"start"`
	End           int    `json:"end"`
	Level         int    `json:"level"`
	AnchorID      string `json:"anchor_id"`
	HeadingSlug   string `json:"heading_slug"`
	ContentSHA256 string `json:"content_sha256"`
}

type rendered struct {
	citation map[string]any
	sections []section
	text     map[int]string // section start -> text read by range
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

// load imports a document, waits for its rendition, and reads its whole outline.
func (l *lab) load(name, text string) *rendered {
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
	id := strconv.FormatInt(receipt.Node.ID, 10)

	ctx, cancel := context.WithTimeout(l.ctx, settle)
	defer cancel()
	var window struct {
		VaultID      string `json:"vault_id"`
		AttachmentID string `json:"attachment_id"`
		BuildID      string `json:"build_id"`
		Checksum     string `json:"checksum"`
	}
	_ = evalkit.WaitFor(ctx, "rendition", func() bool {
		out, _ := l.d.CLI(l.ctx, "rendition", "window", "id:"+id, "--json", "--max-chars", "1")
		return json.Unmarshal([]byte(out), &window) == nil && window.AttachmentID != ""
	})
	require.NotEmpty(l.t, window.AttachmentID, "rendition for %s", name)
	doc := &rendered{text: map[int]string{}, citation: map[string]any{"version": 1, "vault_uid": window.VaultID,
		"node_id": receipt.Node.ID, "content_version_id": receipt.Node.CurrentVersionID,
		"content_sha256": evalkit.SHA256Hex([]byte(text)), "rendition_attachment_id": window.AttachmentID,
		"build_id": window.BuildID, "rendition_sha256": window.Checksum, "start": 0, "end": 1}}
	for offset := 0; ; {
		var page struct {
			Sections   []section `json:"sections"`
			NextOffset *int      `json:"next_offset"`
		}
		status, raw := l.post("/api/v1/text-citations/outline", map[string]any{"citation": doc.citation, "offset": offset}, &page)
		require.Equal(l.t, http.StatusOK, status, raw)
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
		require.Equal(l.t, http.StatusOK, status, raw)
		doc.text[s.Start] = page.Text
	}
	return doc
}

// normalized reads CRLF as LF and drops trailing whitespace and "---" unit
// separators. It is written out here and does not call the code under test.
func normalized(text string) string {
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

// saved is one citation a consumer kept: how it names the section, the hash,
// and the section's text then.
type saved struct{ ref, hash, text string }

func savedCitations(doc *rendered) []saved {
	var out []saved
	for _, s := range doc.sections {
		if s.Level == 0 || s.AnchorID == "" {
			continue
		}
		out = append(out, saved{s.AnchorID, s.ContentSHA256, normalized(doc.text[s.Start])})
		if s.HeadingSlug != "" {
			out = append(out, saved{s.HeadingSlug, s.ContentSHA256, normalized(doc.text[s.Start])})
		}
	}
	return out
}

const (
	unchanged = "unchanged"
	changed   = "changed"
	missing   = "missing"
)

// truth classifies a saved citation against the variant's own outline: an
// anchor or alias that names no single section is missing.
func truth(c saved, now *rendered) string {
	var found []section
	for _, s := range now.sections {
		if s.Level > 0 && (s.AnchorID == c.ref || s.HeadingSlug == c.ref) {
			found = append(found, s)
		}
	}
	switch {
	case len(found) != 1:
		return missing
	case normalized(now.text[found[0].Start]) == c.text:
		return unchanged
	}
	return changed
}

func share(part, whole float64) float64 {
	if whole == 0 {
		return 0
	}
	return evalkit.Round(100 * part / whole)
}

func TestEval(t *testing.T) {
	bin := evalkit.Binary(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	defer cancel()
	d := evalkit.NewDaemon(t, bin, evalkit.DaemonOptions{})
	d.ServeEmbedder(t)
	require.NoError(t, d.Start(ctx))
	out, err := d.CLI(ctx, "processing", "local", "--server", "local")
	require.NoError(t, err, out)
	require.NoError(t, d.Refresh(ctx))
	covered := filepath.Join(d.Home, "local-text.covered")
	require.NoError(t, evalkit.WaitFor(ctx, "index build", func() bool { _, err := os.Stat(covered); return err == nil }))
	l := &lab{t: t, ctx: ctx, d: d}

	result := evalkit.NewResult()
	total := result.Group("all")
	for _, doc := range corpus() {
		original := l.load("orig-"+doc.name, doc.text)
		citations := savedCitations(original)
		for _, v := range variants() {
			now := l.load(v.name+"-"+doc.name, v.apply(doc.text))
			group := result.Group("variant/" + v.name)
			for _, c := range citations {
				body := map[string]any{"citation": now.citation, "anchor_id": c.ref, "offset": 0, "max_chars": 16000}
				if !evalkit.Legacy() {
					body["expected_content_sha256"] = c.hash
				}
				var page struct {
					Text       string `json:"text"`
					ResolvedBy string `json:"resolved_by"`
				}
				var problem struct {
					Code string `json:"code"`
				}
				status, raw := l.post("/api/v1/text-citations/section", body, &page)
				if status != http.StatusOK {
					_ = json.Unmarshal([]byte(raw), &problem)
				}
				class := truth(c, now)
				for _, g := range []evalkit.Group{group, total} {
					g["saved_citations"]++
					g[class+"_citations"]++
					switch {
					case status == http.StatusOK && normalized(page.Text) != c.text:
						// New text served under the old citation.
						g["wrong_section"]++
					case status == http.StatusOK:
						g["resolved"]++
						g["resolved_by_"+page.ResolvedBy]++
					default:
						g["failed_closed"]++
						if problem.Code == "section_missing" || problem.Code == "section_stale" {
							g["failed_closed_typed"]++
						}
					}
					if class == unchanged && status == http.StatusOK && normalized(page.Text) == c.text {
						g["unchanged_resolved"]++
					}
					if class != unchanged && status != http.StatusOK {
						g["unresolvable_failed_closed"]++
					}
					if class == changed && status != http.StatusOK && problem.Code == "section_stale" {
						g["changed_typed_stale"]++
					}
					if class == missing && status != http.StatusOK && problem.Code == "section_missing" {
						g["missing_typed_missing"]++
					}
				}
			}
		}
	}
	for _, g := range result.Groups {
		g["pct_unchanged_resolved"] = share(g["unchanged_resolved"], g["unchanged_citations"])
		g["pct_unresolvable_failed_closed"] = share(g["unresolvable_failed_closed"], g["changed_citations"]+g["missing_citations"])
		g["pct_failed_closed_typed"] = share(g["failed_closed_typed"], g["failed_closed"])
		g["pct_wrong_section"] = share(g["wrong_section"], g["saved_citations"])
	}
	result.Report(t)

	if evalkit.Legacy() {
		return
	}
	require.NotZero(t, total["changed_citations"], "the corpus must exercise edited sections")
	require.NotZero(t, total["missing_citations"], "the corpus must exercise removed sections")
	require.Zero(t, total["wrong_section"], "no saved citation returns another section's text")
	require.InDelta(t, 100, total["pct_unresolvable_failed_closed"], 0, "changed and missing sections fail closed")
	require.InDelta(t, 100, total["pct_failed_closed_typed"], 0, "every refusal is typed")
	require.InDelta(t, 100, total["pct_unchanged_resolved"], 0, "unchanged sections still resolve")
	require.InDelta(t, total["changed_citations"], total["changed_typed_stale"], 0)
	require.InDelta(t, total["missing_citations"], total["missing_typed_missing"], 0)
}
