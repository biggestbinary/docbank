//go:build docbank_eval

package sectionsearch

import (
	"fmt"
	"net/http"
	"path"
	"strings"

	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

// hardDoc is a document whose raw Markdown is awkward for section placement.
// Every section carries one marker word in each of its sentences, so any chunk
// of it names its section.
type hardDoc struct {
	docSpec
	kind    string
	markers []string // the query words, one per section that holds text
	// placeable is true when the section locator of a hit on this document is
	// expected whenever a stored rendition piece can be proven.
	sample int // query every sample-th marker
}

var hardMarker int

func nextMarker() string { hardMarker++; return pseudo(30000 + hardMarker) }

// body is one section's text: its marker repeated, longer than an embedding chunk.
func body(marker string) string {
	return strings.Repeat(marker+" keeps the filler reading and the filler notes in order. ", 14)
}

// hardCorpus builds the awkward documents. All words are made up.
func hardCorpus() []hardDoc {
	hardMarker = 0
	var docs []hardDoc
	add := func(kind, text string, markers []string, sample int) {
		docs = append(docs, hardDoc{docSpec: docSpec{name: "hard-" + kind + ".md", text: text}, kind: kind, markers: markers, sample: sample})
	}
	build := func(parts ...string) (string, []string) {
		var text strings.Builder
		var markers []string
		for _, part := range parts {
			if strings.Contains(part, "%MARK%") {
				m := nextMarker()
				markers = append(markers, m)
				part = strings.ReplaceAll(part, "%MARK%", body(m))
			}
			text.WriteString(part)
		}
		return text.String(), markers
	}
	text, m := build("# Dropped ledger\n\n%MARK%\n\n## Alpha\n\n%MARK%\n\n<h2>Hidden</h2>\n\n%MARK%\n\n## Gamma\n\n%MARK%\n")
	add("html-heading", text, m, 1)
	text, m = build("# Promoted ledger\n\n%MARK%\n\n## Real\n\n%MARK%\n\n> ## Quoted\n> quoted line\n\n%MARK%\n\n## After\n\n%MARK%\n")
	add("promoted", text, m, 1)
	text, m = build("# <button>Guide</button>\n\n<form>hidden words</form>\n\n> # Guide\n> quoted line\n\n%MARK%\n\n## Tail\n\n%MARK%\n")
	add("dropped-then-promoted", text, m, 1)
	text, m = build("# Duplicates\n\n%MARK%\n\n## Notes\n\n%MARK%\n\n## Notes\n\n%MARK%\n\n## Notes\n\n%MARK%\n")
	add("duplicate-titles", text, m, 1)
	text, m = build("# The _Formatted_ ledger\n\n%MARK%\n\n## Fish &amp; Chips &copy; 2026\n\n%MARK%\n\n## See <https://example.com/docs>\n\n%MARK%\n\n## [Func](https://example.com/a_(b)_(c)) docs\n\n%MARK%\n")
	add("formatted-headings", text, m, 1)
	text, m = build("# Reference ledger\n\n%MARK%\n\nSee [the appendix][ap] for more.\n\n## Middle\n\n%MARK%\n\n## Appendix\n\n%MARK%\n\n[ap]: https://example.com/appendix\n")
	add("cross-section-reference", text, m, 1)
	text, m = build("# Own reference\n\n%MARK%\n\nSee [the notes][nt].\n\n[nt]: https://example.com/notes\n\n## Second\n\n%MARK%\n")
	add("same-section-reference", text, m, 1)
	var parts []string
	parts = append(parts, "# Large ledger\n\n")
	for i := range 300 {
		parts = append(parts, fmt.Sprintf("## Part %d\n\n%%MARK%%\n\n", i))
	}
	text, m = build(parts...)
	add("large", text, m, 10)
	return docs
}

// hardMetrics measures every hit on the hard corpus at section granularity by
// reading its locator back. A wrong placement names a section whose text does
// not hold the marker the hit matched; a lost locator is a hit with none.
func hardMetrics(l *lab, result *evalkit.Result, docs []hardDoc, loaded []*imported) {
	byName := map[string]*imported{}
	all := map[string]struct{}{}
	for i, doc := range docs {
		byName[doc.name] = loaded[i]
		for _, m := range doc.markers {
			all[m] = struct{}{}
		}
	}
	cache := map[string]string{}
	for _, mode := range []string{"lexical", "hybrid"} {
		for i, doc := range docs {
			g := result.Group("hard/" + doc.kind + "/" + mode)
			var mrr float64
			var queried int
			for index, marker := range doc.markers {
				if index%doc.sample != 0 {
					continue
				}
				status, rep, _ := l.search(marker, mode, "section")
				if status != http.StatusOK {
					g["supported"] = 0
					break
				}
				g["supported"] = 1
				queried++
				rank := 0
				for position, h := range rep.Results {
					if path.Base(h.Path) != doc.name {
						continue
					}
					var held []string
					for m := range all {
						if strings.Contains(h.Excerpt, m) {
							held = append(held, m)
						}
					}
					if len(held) == 0 {
						continue
					}
					g["hits"]++
					if h.Locator == nil {
						g["lost_locators"]++
						continue
					}
					key := doc.name + "#" + h.Locator.AnchorID
					text, ok := cache[key]
					if !ok {
						text = l.readback(loaded[i], h.Locator.AnchorID)
						cache[key] = text
					}
					correct := false
					for _, m := range held {
						correct = correct || strings.Contains(text, m)
					}
					if correct {
						g["placed"]++
						if rank == 0 && strings.Contains(text, marker) {
							rank = position + 1
						}
					} else {
						g["wrong_placements"]++
					}
				}
				if rank > 0 {
					mrr += 1 / float64(rank)
				}
			}
			if queried > 0 {
				g["queries"] = float64(queried)
				g["section_mrr_at_10"] = evalkit.Round(mrr / float64(queried))
			}
			_ = byName
		}
	}
}
