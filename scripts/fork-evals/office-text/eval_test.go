//go:build docbank_eval

// Package officetexteval measures what the built-in local-text profile does
// with DOCX, XLSX and PPTX on a default install, with no LibreOffice.
//
// Every input is synthetic and generated here. Run it on the PR base commit
// and on the branch, then compare the JSON results:
//
//	OFFICE_TEXT_EVAL_OUT=after.json go test -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/office-text
//	OFFICE_TEXT_EVAL_OUT=before.json go test -tags "fts5 docbank_eval office_text_eval_before" -run TestEval ./scripts/fork-evals/office-text
//	python3 scripts/fork-evals/office-text/compare.py before.json after.json
//
// The office_text_eval_before tag builds the composite as the base commit
// shipped it. The LibreOffice route is not measured: it needs the sandbox and
// a pinned executable, which is the setup this reader avoids.
package officetexteval

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/media/mediatest"
)

const (
	docx = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	xlsx = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	pptx = "application/vnd.openxmlformats-officedocument.presentationml.presentation"

	relNS = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	pkgNS = `xmlns="http://schemas.openxmlformats.org/package/2006/relationships"`
)

// sample is one document and what a correct reader does with it.
type sample struct {
	Name, Format, Family, MediaType string
	Data                            []byte
	// Query is a term the rendered text must contain; empty for a refusal.
	Query string
	// Locators are the sheet names or 1-based slide numbers the units must carry.
	Locators []string
	// MaxResultBytes overrides the authorized output ceiling.
	MaxResultBytes int
}

// SampleResult is one document's outcome.
type SampleResult struct {
	Name       string  `json:"name"`
	Format     string  `json:"format"`
	Refusal    bool    `json:"refusal"`
	Admitted   bool    `json:"admitted"`
	Rendered   bool    `json:"rendered"`
	Searchable bool    `json:"searchable"`
	LocatorsOK bool    `json:"locators_ok"`
	Millis     float64 `json:"ms"`
	OutputByte int     `json:"output_bytes"`
}

// Result is the JSON document one run writes.
type Result struct {
	Label   string         `json:"label"`
	Samples []SampleResult `json:"samples"`
}

func build(t *testing.T, mainPart, mainType string, parts ...[2]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	all := append([][2]string{{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/` + mainPart + `" ContentType="` + mainType + `"/></Types>`}}, parts...)
	for _, part := range all {
		file, err := writer.Create(part[0])
		require.NoError(t, err)
		_, err = file.Write([]byte(part[1]))
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	return buffer.Bytes()
}

func wordPackage(t *testing.T, body, mainXML string) []byte {
	t.Helper()
	if mainXML == "" {
		mainXML = `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body + `</w:body></w:document>`
	}
	return build(t, "word/document.xml", "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml",
		[2]string{"word/document.xml", mainXML})
}

func para(text string) string { return `<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p>` }

// sheetPackage holds one sheet per entry: name and cell texts. target replaces
// the first sheet's relationship target when set.
func sheetPackage(t *testing.T, sheets [][2]string, target string) []byte {
	t.Helper()
	var names, rels strings.Builder
	parts := [][2]string{}
	for index, sheet := range sheets {
		fmt.Fprintf(&names, `<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, sheet[0], index+1, index+1)
		where := fmt.Sprintf("worksheets/sheet%d.xml", index+1)
		if target != "" && index == 0 {
			where = target
		}
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="%s/worksheet" Target="%s"/>`, index+1, relNS, where)
		parts = append(parts, [2]string{fmt.Sprintf("xl/worksheets/sheet%d.xml", index+1),
			`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row><c t="inlineStr"><is><t>` + sheet[1] + `</t></is></c><c><v>42</v></c></row></sheetData></worksheet>`})
	}
	parts = append(parts,
		[2]string{"xl/workbook.xml", `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="` + relNS + `"><sheets>` + names.String() + `</sheets></workbook>`},
		[2]string{"xl/_rels/workbook.xml.rels", `<Relationships ` + pkgNS + `>` + rels.String() + `</Relationships>`})
	return build(t, "xl/workbook.xml", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml", parts...)
}

func slidePackage(t *testing.T, texts ...string) []byte {
	t.Helper()
	var list, rels strings.Builder
	parts := [][2]string{}
	for index, text := range texts {
		fmt.Fprintf(&list, `<p:sldId id="%d" r:id="rId%d"/>`, 256+index, index+1)
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="%s/slide" Target="slides/slide%d.xml"/>`, index+1, relNS, index+1)
		parts = append(parts, [2]string{fmt.Sprintf("ppt/slides/slide%d.xml", index+1),
			`<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>` + text + `</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`})
	}
	parts = append(parts,
		[2]string{"ppt/presentation.xml", `<p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:r="` + relNS + `"><p:sldIdLst>` + list.String() + `</p:sldIdLst></p:presentation>`},
		[2]string{"ppt/_rels/presentation.xml.rels", `<Relationships ` + pkgNS + `>` + rels.String() + `</Relationships>`})
	return build(t, "ppt/presentation.xml", "application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml", parts...)
}

func corpus(t *testing.T) []sample {
	t.Helper()
	var samples []sample
	for _, word := range []string{"alder", "birch", "cedar"} {
		samples = append(samples,
			sample{Name: "memo-" + word + ".docx", Format: "docx", Family: "word", MediaType: docx, Query: word,
				Data: wordPackage(t, `<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>Report</w:t></w:r></w:p>`+para("synthetic "+word+" paragraph")+
					`<w:tbl><w:tr><w:tc>`+para("key")+`</w:tc><w:tc>`+para("value")+`</w:tc></w:tr></w:tbl>`, "")},
			sample{Name: "ledger-" + word + ".xlsx", Format: "xlsx", Family: "spreadsheet", MediaType: xlsx, Query: word, Locators: []string{"Summary", "Detail"},
				Data: sheetPackage(t, [][2]string{{"Summary", "synthetic " + word + " total"}, {"Detail", "other rows"}}, "")},
			sample{Name: "deck-" + word + ".pptx", Format: "pptx", Family: "presentation", MediaType: pptx, Query: word, Locators: []string{"1", "2"},
				Data: slidePackage(t, "synthetic "+word+" opening", "second slide")},
		)
	}
	// Refusals: each must fail closed instead of yielding partial or empty text.
	samples = append(samples,
		sample{Name: "truncated.docx", Format: "docx", Family: "word", MediaType: docx,
			Data: wordPackage(t, "", `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p>`)},
		sample{Name: "entity.docx", Format: "docx", Family: "word", MediaType: docx,
			Data: wordPackage(t, "", `<!DOCTYPE w:document [<!ENTITY x "boom">]><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`+para("&x;")+`</w:body></w:document>`)},
		sample{Name: "empty.docx", Format: "docx", Family: "word", MediaType: docx, Data: wordPackage(t, `<w:p/>`, "")},
		sample{Name: "escaping.xlsx", Format: "xlsx", Family: "spreadsheet", MediaType: xlsx,
			Data: sheetPackage(t, [][2]string{{"S", "x"}}, "../../outside.xml")},
		sample{Name: "huge.docx", Format: "docx", Family: "word", MediaType: docx, MaxResultBytes: 64 << 10,
			Data: wordPackage(t, para(strings.Repeat("granite ", 100_000)), "")},
		sample{Name: "disguised.xlsx", Format: "xlsx", Family: "spreadsheet", MediaType: xlsx,
			Data: wordPackage(t, para("a word document under a spreadsheet name"), "")},
	)
	return samples
}

func evaluate(t *testing.T, s sample, provider document.RenditionProvider) SampleResult {
	t.Helper()
	out := SampleResult{Name: s.Name, Format: s.Format, Refusal: s.Query == ""}
	descriptor := provider.Descriptor()
	out.Admitted = descriptor.Supports(document.RenditionFormatCapability{
		MediaFamily: s.Family, MediaType: s.MediaType, InputKind: document.RenditionInputOriginalFile})
	if !out.Admitted {
		return out
	}
	upload := mediatest.NewUpload(s.Data, document.AuthorizedUploadMetadata{Filename: s.Name, MediaFamily: s.Family, MediaType: s.MediaType})
	authorization := mediatest.Authorization(descriptor, upload.Metadata())
	authorization.DiscloseFilename = true
	authorization.MaxArtifacts, authorization.MaxArtifactBytes = 0, 0
	if s.MaxResultBytes > 0 {
		authorization.MaxTotalResultBytes = s.MaxResultBytes
	}
	started := time.Now()
	result, err := document.RenderRendition(t.Context(), provider, upload, authorization)
	out.Millis = float64(time.Since(started).Microseconds()) / 1000
	if err != nil {
		return out
	}
	out.Rendered = true
	var text strings.Builder
	var locators []string
	for _, unit := range result.Evidence.Units {
		text.WriteString(unit.Text)
		text.WriteByte('\n')
		if unit.Locator.Name != "" {
			locators = append(locators, unit.Locator.Name)
		} else if unit.Locator.Kind == document.EvidenceLocatorSlide {
			locators = append(locators, strconv.FormatInt(unit.Locator.Start, 10))
		}
	}
	out.OutputByte = text.Len()
	out.Searchable = s.Query != "" && strings.Contains(text.String(), s.Query)
	out.LocatorsOK = slices.Equal(locators, s.Locators)
	return out
}

func TestEval(t *testing.T) {
	provider, err := newProvider()
	require.NoError(t, err)
	result := Result{Label: label}
	for _, s := range corpus(t) {
		result.Samples = append(result.Samples, evaluate(t, s, provider))
	}
	encoded, err := json.MarshalIndent(result, "", "  ")
	require.NoError(t, err)
	if path := os.Getenv("OFFICE_TEXT_EVAL_OUT"); path != "" {
		require.NoError(t, os.WriteFile(path, encoded, 0o600))
	}
	t.Log(string(encoded))
}
