//go:build docbank_eval

// Package localtexteval measures which document formats the built-in
// local-text profile can turn into searchable text, and whether each result
// carries the right provenance warnings.
//
// Every input is synthetic and generated here. Run it on the PR base commit and
// on the branch, then compare the JSON results:
//
//	LOCAL_TEXT_EVAL_OUT=after.json go test -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/local-text
//	LOCAL_TEXT_EVAL_OUT=before.json go test -tags "fts5 docbank_eval local_text_eval_before" -run TestEval ./scripts/fork-evals/local-text
//	python3 scripts/fork-evals/local-text/compare.py before.json after.json
//
// The local_text_eval_before tag swaps in the plaintext-only provider the base
// commit used, so the same package compiles on both commits. Office formats
// need a sandboxed LibreOffice, so the eval counts only whether the profile
// admits them; the render path is covered by the document/renderpdf tests.
package localtexteval

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/media/mediatest"
)

type sample struct {
	Name, Family, MediaType, Query string
	Data                           []byte
	// Warnings are the provenance tokens a consumer should see for this format.
	Warnings []string
	// RenderPath is false for formats that need a runtime this eval omits.
	RenderPath bool
}

// Result is the JSON document one run writes.
type Result struct {
	Label   string         `json:"label"`
	Samples []SampleResult `json:"samples"`
}

// SampleResult is one document's outcome.
type SampleResult struct {
	Name     string `json:"name"`
	Format   string `json:"format"`
	Admitted bool   `json:"admitted"`
	// Searchable means the rendition text contains the document's query term.
	Searchable bool `json:"searchable"`
	// WarningsOK means the receipt carries exactly the expected tokens.
	WarningsOK bool `json:"warnings_ok"`
	RenderPath bool `json:"render_path"`
}

func epub(t *testing.T, word string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, entry := range [][2]string{
		{"mimetype", "application/epub+zip"},
		{"META-INF/container.xml", `<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OPS/b.opf"/></rootfiles></container>`},
		{"OPS/b.opf", `<package xmlns="http://www.idpf.org/2007/opf"><manifest><item id="a" href="a.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="a"/></spine></package>`},
		{"OPS/a.xhtml", `<html xmlns="http://www.w3.org/1999/xhtml"><body><p>synthetic ` + word + ` chapter</p></body></html>`},
	} {
		file, err := writer.Create(entry[0])
		require.NoError(t, err)
		_, err = file.Write([]byte(entry[1]))
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	return buffer.Bytes()
}

func corpus(t *testing.T) []sample {
	t.Helper()
	const (
		docx = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
		xlsx = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	)
	var samples []sample
	add := func(name, family, mediaType, query string, data []byte, render bool, warnings ...string) {
		samples = append(samples, sample{Name: name, Family: family, MediaType: mediaType, Query: query,
			Data: data, Warnings: warnings, RenderPath: render})
	}
	for i, word := range []string{"alder", "birch", "cedar"} {
		n := string(rune('a' + i))
		add("note-"+n+".md", "text", "text/markdown", word, []byte("# Note\n\nsynthetic "+word+" text"), true, "degraded_provenance")
		add("mail-"+n+".eml", "mail", "message/rfc822", word, []byte("From: A <a@example.test>\r\nTo: B <b@example.test>\r\nSubject: Synthetic\r\nDate: Tue, 2 Jan 2024 03:04:05 -0700\r\nContent-Type: text/plain\r\n\r\nsynthetic "+word+" reading\r\n"), true)
		add("page-"+n+".mhtml", "text", document.MHTMLMediaType, word, []byte("MIME-Version: 1.0\r\nContent-Type: multipart/related; boundary=B1\r\n\r\n--B1\r\nContent-Type: text/html\r\n\r\n<p>synthetic "+word+" page</p>\r\n--B1--\r\n"), true)
		add("book-"+n+".epub", "ebook", "application/epub+zip", word, epub(t, word), true)
		add("report-"+n+".pdf", "pdf", "application/pdf", word, mediatest.PDFTextPages([]string{"synthetic " + word + " page"}, false), true)
	}
	add("memo.docx", "word", docx, "", []byte("PK"), false, "converted_format", "degraded_provenance")
	add("memo.doc", "word", "application/msword", "", []byte("D0CF"), false, "converted_format", "degraded_provenance")
	add("memo.odt", "word", "application/vnd.oasis.opendocument.text", "", []byte("PK"), false, "converted_format", "degraded_provenance")
	add("memo.rtf", "word", "application/rtf", "", []byte("{\\rtf1}"), false, "converted_format", "degraded_provenance")
	add("sheet.xlsx", "spreadsheet", xlsx, "", []byte("PK"), false, "converted_format", "degraded_provenance")
	add("drawing.vsdx", "drawing", "application/vnd.ms-visio.drawing.main+xml", "", []byte("PK"), false, "converted_format", "degraded_provenance")
	return samples
}

func evaluate(t *testing.T, s sample, provider document.RenditionProvider, descriptor document.RenditionDescriptor) SampleResult {
	t.Helper()
	out := SampleResult{Name: s.Name, Format: s.Name[strings.LastIndex(s.Name, ".")+1:], RenderPath: s.RenderPath}
	out.Admitted = descriptor.Supports(document.RenditionFormatCapability{
		MediaFamily: s.Family, MediaType: s.MediaType, InputKind: document.RenditionInputOriginalFile})
	if !out.Admitted || !s.RenderPath {
		return out
	}
	upload := mediatest.NewUpload(s.Data, document.AuthorizedUploadMetadata{Filename: s.Name, MediaFamily: s.Family, MediaType: s.MediaType})
	authorization := mediatest.Authorization(provider.Descriptor(), upload.Metadata())
	authorization.DiscloseFilename = true
	authorization.MaxArtifacts, authorization.MaxArtifactBytes = 0, 0
	result, err := document.RenderRendition(t.Context(), provider, upload, authorization)
	if err != nil {
		return out
	}
	var text strings.Builder
	for _, unit := range result.Evidence.Units {
		text.WriteString(unit.Text)
		text.WriteByte('\n')
	}
	out.Searchable = strings.Contains(text.String(), s.Query)
	got := slices.Clone(result.Receipt.Warnings)
	// Completeness is the source of degraded_provenance in a build.
	if result.Evidence.Completeness == document.EvidenceDegradedProvenance && !slices.Contains(got, "degraded_provenance") {
		got = append(got, "degraded_provenance")
	}
	want := slices.Clone(s.Warnings)
	slices.Sort(got)
	slices.Sort(want)
	out.WarningsOK = slices.Equal(got, want)
	return out
}

func TestEval(t *testing.T) {
	provider, descriptor, err := newProvider()
	require.NoError(t, err)
	result := Result{Label: label}
	for _, s := range corpus(t) {
		result.Samples = append(result.Samples, evaluate(t, s, provider, descriptor))
	}
	encoded, err := json.MarshalIndent(result, "", "  ")
	require.NoError(t, err)
	if path := os.Getenv("LOCAL_TEXT_EVAL_OUT"); path != "" {
		require.NoError(t, os.WriteFile(path, encoded, 0o600))
	}
	t.Log(string(encoded))
}
