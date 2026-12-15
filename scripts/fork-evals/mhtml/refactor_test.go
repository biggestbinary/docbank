//go:build docbank_eval && !mhtml_eval_before

package mhtmleval

// This file measures the MHTML and EPUB refactor of the local_only catalog
// flag and the shared rendition budget. It uses only APIs that exist on the
// base commit, so the same file runs before and after the change:
//
//	EVAL_OUT=after.json go test -tags "fts5 docbank_eval" -run TestRefactorEval ./scripts/fork-evals/mhtml
//	python3 scripts/fork-evals/mhtml/compare_refactor.py before.json after.json
//
// It writes its own result shape, so use compare_refactor.py, not evalcompare.
//
// Every input is synthetic.

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/epub"
	"go.kenn.io/docbank/document/media"
	"go.kenn.io/docbank/document/media/mediatest"
	"go.kenn.io/docbank/document/mhtml"
	"go.kenn.io/docbank/document/mistral"
	"go.kenn.io/docbank/internal/ingest"
	"go.kenn.io/docbank/internal/processing"
	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

// RefactorResult is the JSON document one run writes.
type RefactorResult struct {
	// MistralFormats lists the formats a hosted Mistral probe may cover.
	MistralFormats []string `json:"mistral_formats"`
	// CatalogLocalOnly lists catalog rows that only local providers extract.
	CatalogLocalOnly []string `json:"catalog_local_only"`
	// Catalog holds every catalog row without its local_only flag.
	Catalog []string `json:"catalog"`
	// Coverage holds the format-coverage row for each refactored format.
	Coverage map[string]json.RawMessage `json:"coverage"`
	// Detected maps each synthetic web archive to the format admitted for it.
	Detected map[string]string `json:"detected"`
	// Budget holds one outcome per provider, part layout and limit pair.
	Budget map[string]BudgetOutcome `json:"budget"`
}

// BudgetOutcome is one rendering under one limit pair.
type BudgetOutcome struct {
	Error       string `json:"error,omitempty"`
	Units       int64  `json:"units"`
	OutputBytes int64  `json:"output_bytes"`
	Sections    int    `json:"sections"`
	Text        string `json:"text_sha256,omitempty"`
}

func epubArchive(t *testing.T, chapters []string) []byte {
	t.Helper()
	var manifest, spine strings.Builder
	entries := []struct{ name, body string }{{"mimetype", "application/epub+zip"},
		{"META-INF/container.xml", `<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OPS/book.opf"/></rootfiles></container>`}}
	for index, chapter := range chapters {
		id := fmt.Sprintf("c%d", index)
		fmt.Fprintf(&manifest, `<item id="%s" href="%s.xhtml" media-type="application/xhtml+xml"/>`, id, id)
		fmt.Fprintf(&spine, `<itemref idref="%s"/>`, id)
		entries = append(entries, struct{ name, body string }{"OPS/" + id + ".xhtml",
			`<html xmlns="http://www.w3.org/1999/xhtml"><body><p>` + chapter + `</p></body></html>`})
	}
	entries = append(entries, struct{ name, body string }{"OPS/book.opf",
		`<package xmlns="http://www.idpf.org/2007/opf"><manifest>` + manifest.String() + `</manifest><spine>` + spine.String() + `</spine></package>`})
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, entry := range entries {
		file, err := writer.Create(entry.name)
		require.NoError(t, err)
		_, err = file.Write([]byte(entry.body))
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	return buffer.Bytes()
}

func webArchive(sections []string) []byte {
	var out strings.Builder
	out.WriteString("MIME-Version: 1.0\r\nContent-Type: multipart/related; type=\"text/html\"; boundary=\"B\"\r\n\r\n")
	for _, section := range sections {
		out.WriteString("--B\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<html><body><p>" + section + "</p></body></html>\r\n")
	}
	out.WriteString("--B--\r\n")
	return []byte(out.String())
}

type budgetProvider struct {
	name   string
	render func(t *testing.T, data []byte, maxUnits int64, maxBytes int) BudgetOutcome
}

func renderWith(ctx context.Context, t *testing.T, provider document.RenditionProvider, data []byte,
	filename, family, mediaType string, maxBytes int,
) BudgetOutcome {
	t.Helper()
	upload := evalUpload{mediatest.NewUpload(data, document.AuthorizedUploadMetadata{
		Filename: filename, MediaFamily: family, MediaType: mediaType,
	})}
	authorization := mediatest.Authorization(provider.Descriptor(), upload.Metadata())
	authorization.MaxTotalResultBytes = maxBytes
	rendered, err := document.RenderRendition(ctx, provider, upload, authorization)
	if err != nil {
		if coded, ok := errors.AsType[*document.RenditionProviderError](err); ok {
			return BudgetOutcome{Error: string(coded.Code())}
		}
		return BudgetOutcome{Error: "unclassified"}
	}
	var text strings.Builder
	for _, unit := range rendered.Evidence.Units {
		text.WriteString(unit.Text + "\n")
	}
	return BudgetOutcome{
		Units: rendered.Receipt.Usage.Units, OutputBytes: rendered.Receipt.Usage.OutputBytes,
		Sections: len(rendered.Evidence.Units), Text: sha(text.String()),
	}
}

// layouts holds the section text for each budget case. A virtual unit holds 48
// lines of 80 code points, so line counts decide where each limit trips.
func layouts() map[string][]string {
	full := strings.Repeat("a", 80*48) // exactly one virtual unit
	return map[string][]string{
		"one-short":      {"alpha"},
		"one-exact-unit": {full},
		"one-over-unit":  {full + "b"},
		"two-short":      {"alpha", "beta"},
		"two-full-units": {full, full},
		"three-mixed":    {"alpha", full, "gamma"},
		"four-empty-mid": {"alpha", "", "beta", "gamma"},
	}
}

func TestRefactorEval(t *testing.T) {
	ctx := t.Context()
	result := RefactorResult{Coverage: map[string]json.RawMessage{}, Detected: map[string]string{}, Budget: map[string]BudgetOutcome{}}
	for _, format := range mistral.CandidateFormats() {
		result.MistralFormats = append(result.MistralFormats, format.ID)
	}
	for _, format := range document.FormatMetadataCatalog() {
		result.Catalog = append(result.Catalog, fmt.Sprintf("%s|%s|%s|%s|%s|%v", format.ID, format.Family,
			format.QueryFamily, format.MediaType, format.UnitKind, format.Provider))
		if format.LocalOnly {
			result.CatalogLocalOnly = append(result.CatalogLocalOnly, format.ID)
		}
	}
	record, err := processing.ComputeFormatCoverage(nil, processing.SourceMetadataImplementationID)
	require.NoError(t, err)
	for _, format := range record.Formats {
		if format.ID == "mhtml" || format.ID == "epub" {
			encoded, err := json.Marshal(format)
			require.NoError(t, err)
			result.Coverage[format.ID] = encoded
		}
	}

	for _, name := range []string{"page.mhtml", "page.mht", "export.doc"} {
		data := webArchive([]string{"alpha"})
		capability, err := media.InspectCapability(ctx, bytes.NewReader(data),
			evalkit.InspectionPolicy(name, ingest.DetectMIME(name, data), data))
		require.NoError(t, err)
		result.Detected[name] = capability.Format
	}

	providers := []budgetProvider{
		{"epub", func(t *testing.T, data []byte, units int64, maxBytes int) BudgetOutcome {
			t.Helper()
			provider, err := epub.New(epub.Profile{MaxDocumentBytes: 16 << 20, MaxUnits: units})
			require.NoError(t, err)
			return renderWith(ctx, t, provider, data, "book.epub", "ebook", "application/epub+zip", maxBytes)
		}},
		{"mhtml", func(t *testing.T, data []byte, units int64, maxBytes int) BudgetOutcome {
			t.Helper()
			provider, err := mhtml.New(mhtml.Profile{MaxDocumentBytes: 16 << 20, MaxUnits: units})
			require.NoError(t, err)
			return renderWith(ctx, t, provider, data, "page.mhtml", "text", "multipart/related", maxBytes)
		}},
	}
	for _, provider := range providers {
		for layout, sections := range layouts() {
			data := webArchive(sections)
			if provider.name == "epub" {
				data = epubArchive(t, sections)
			}
			for _, units := range []int64{1, 2, 3, 100} {
				for _, maxBytes := range []int{1 << 20, 4000, 100, 5} {
					key := fmt.Sprintf("%s/%s/units=%d/bytes=%d", provider.name, layout, units, maxBytes)
					result.Budget[key] = provider.render(t, data, units, maxBytes)
				}
			}
		}
	}
	encoded, err := json.MarshalIndent(result, "", "  ")
	require.NoError(t, err)
	if out := os.Getenv(evalkit.EnvOut); out != "" {
		require.NoError(t, os.WriteFile(out, append(encoded, '\n'), 0o600))
	}
	// Unit counts and limits must stay consistent whatever the provider.
	for key, outcome := range result.Budget {
		if outcome.Error == "" {
			require.Positive(t, outcome.Sections, key)
		}
	}
	require.NotEmpty(t, result.Coverage["mhtml"])
}

func sha(text string) string {
	digest := sha256.Sum256([]byte(text))
	return hex.EncodeToString(digest[:8])
}
