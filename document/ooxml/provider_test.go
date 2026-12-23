package ooxml

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/media/mediatest"
)

func renderWith(ctx context.Context, t *testing.T, profile Profile, data []byte, name, family, mediaType string,
	adjust func(*document.RenditionAuthorization),
) (document.RenditionResult, error) {
	t.Helper()
	p, err := New(profile)
	require.NoError(t, err)
	upload := mediatest.NewUpload(data, document.AuthorizedUploadMetadata{Filename: name, MediaFamily: family, MediaType: mediaType})
	authorization := mediatest.Authorization(p.Descriptor(), upload.Metadata())
	if adjust != nil {
		adjust(&authorization)
	}
	return document.RenderRendition(ctx, p, upload, authorization)
}

func render(t *testing.T, data []byte, name, family, mediaType string) (document.RenditionResult, error) {
	t.Helper()
	return renderWith(t.Context(), t, Profile{MaxDocumentBytes: 8 << 20, MaxUnits: 1000}, data, name, family, mediaType, nil)
}

func renderDocx(t *testing.T, data []byte) (document.RenditionResult, error) {
	t.Helper()
	return render(t, data, "a.docx", "word", docxType)
}

func renderXlsx(t *testing.T, data []byte) (document.RenditionResult, error) {
	t.Helper()
	return render(t, data, "a.xlsx", "spreadsheet", xlsxType)
}

func renderPptx(t *testing.T, data []byte) (document.RenditionResult, error) {
	t.Helper()
	return render(t, data, "a.pptx", "presentation", pptxType)
}

func requireClass(t *testing.T, result document.RenditionResult, err error, code document.RenditionErrorCode) {
	t.Helper()
	require.Error(t, err)
	classified, ok := errors.AsType[*document.RenditionProviderError](err)
	require.True(t, ok, "%v", err)
	require.Equal(t, code, classified.Code())
	require.Equal(t, document.RenditionResult{}, result)
}

func unitTexts(result document.RenditionResult) []string {
	texts := make([]string, 0, len(result.Evidence.Units))
	for _, unit := range result.Evidence.Units {
		texts = append(texts, unit.Text)
	}
	return texts
}

func TestDocxReadsHeadingsListsTablesAndSkipsWhatIsNotText(t *testing.T) {
	t.Parallel()
	body := styled("Heading1", "Quarterly basalt report") +
		para("Opening paragraph with a hyperlink") +
		`<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="3"/></w:numPr></w:pPr><w:r><w:t>first item</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>kept </w:t></w:r><w:del><w:r><w:delText>removed secret</w:delText></w:r></w:del><w:ins><w:r><w:t>inserted</w:t></w:r></w:ins></w:p>` +
		`<w:tbl><w:tr><w:tc>` + para("Name") + `</w:tc><w:tc>` + para("Amount") + `</w:tc></w:tr>` +
		`<w:tr><w:tc>` + para("granite") + `</w:tc><w:tc>` + para("a|b") + `</w:tc></w:tr></w:tbl>` +
		`<w:p><w:r><w:t>box:</w:t></w:r><w:r><mc:AlternateContent xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006"><mc:Choice><w:txbxContent>` +
		para("textbox obsidian") + `</w:txbxContent></mc:Choice><mc:Fallback><w:txbxContent>` + para("duplicate fallback") +
		`</w:txbxContent></mc:Fallback></mc:AlternateContent></w:r></w:p>`
	result, err := renderDocx(t, docxPackage(t, body, nil))
	require.NoError(t, err)
	require.Equal(t, document.EvidenceDegradedProvenance, result.Evidence.Completeness)
	require.Contains(t, result.Receipt.Warnings, document.RenditionWarningDegradedProvenance)
	require.Len(t, result.Evidence.Units, 1)
	text := result.Evidence.Units[0].Text
	assert.Contains(t, text, "# Quarterly basalt report")
	assert.Contains(t, text, "- first item")
	assert.Contains(t, text, "kept inserted")
	assert.Contains(t, text, "| Name | Amount |")
	assert.Contains(t, text, `a\|b`, "a pipe inside a cell cannot split the row")
	assert.Contains(t, text, "textbox obsidian")
	assert.NotContains(t, text, "removed secret")
	assert.NotContains(t, text, "duplicate fallback")
}

func TestXlsxReadsOneUnitPerSheetWithCachedValuesOnly(t *testing.T) {
	t.Parallel()
	shared := `<si><t>granite</t></si><si><r><t>rich </t></r><r><t>basalt</t></r><rPh><t>ignored</t></rPh></si>`
	first := `<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1"><v>42</v></c></row>` +
		`<row r="2"><c r="A2" t="s"><v>1</v></c><c r="C2"><f>SUM(B1:B1)+999</f><v>43</v></c><c r="D2" t="b"><v>1</v></c></row>` +
		`<row r="3"><c r="A3" t="inlineStr"><is><t>inline pumice</t></is></c></row>`
	second := `<row r="1"><c r="A1" t="str"><v>second sheet slate</v></c></row>`
	result, err := renderXlsx(t, xlsxPackage(t, [][2]string{{"Inventory", first}, {"Notes", second}}, shared, nil))
	require.NoError(t, err)
	require.Equal(t, document.EvidenceComplete, result.Evidence.Completeness)
	require.Equal(t, document.EvidenceUnitSheet, result.Evidence.UnitKind)
	require.Len(t, result.Evidence.Units, 2)
	for index, name := range []string{"Inventory", "Notes"} {
		locator := result.Evidence.Units[index].Locator
		assert.Equal(t, document.EvidenceLocatorSheet, locator.Kind)
		assert.Equal(t, name, locator.Name)
		assert.Equal(t, int64(index+1), locator.Start)
	}
	texts := unitTexts(result)
	for _, want := range []string{"granite", "rich basalt", "42", "43", "TRUE", "inline pumice"} {
		assert.Contains(t, texts[0], want)
	}
	assert.NotContains(t, texts[0], "ignored", "phonetic runs are not text")
	assert.NotContains(t, texts[0], "SUM", "formulas are never read, only their cached value")
	assert.NotContains(t, texts[0], "999")
	assert.Contains(t, texts[1], "second sheet slate")
}

func TestPptxReadsSlidesInPresentationOrder(t *testing.T) {
	t.Parallel()
	slides := []string{
		titleShape("Opening onyx") + shape("first body"),
		shape("second marble") + `<p:graphicFrame><a:graphic><a:graphicData><a:tbl><a:tr><a:tc><a:txBody>` +
			`<a:p><a:r><a:t>cell jade</a:t></a:r></a:p></a:txBody></a:tc></a:tr></a:tbl></a:graphicData></a:graphic></p:graphicFrame>` +
			`<p:grpSp>` + shape("grouped quartz") + `</p:grpSp>`,
	}
	result, err := renderPptx(t, pptxPackage(t, slides, nil))
	require.NoError(t, err)
	require.Equal(t, document.EvidenceComplete, result.Evidence.Completeness)
	require.Equal(t, document.EvidenceUnitSlide, result.Evidence.UnitKind)
	require.Len(t, result.Evidence.Units, 2)
	texts := unitTexts(result)
	assert.Contains(t, texts[0], "# Opening onyx")
	assert.Contains(t, texts[0], "first body")
	for _, want := range []string{"second marble", "cell jade", "grouped quartz"} {
		assert.Contains(t, texts[1], want)
	}
	for index, unit := range result.Evidence.Units {
		assert.Equal(t, document.EvidenceLocatorSlide, unit.Locator.Kind)
		assert.Equal(t, int64(index+1), unit.Locator.Start)
	}
}

func TestEmptySheetsAndSlidesKeepTheirPlace(t *testing.T) {
	t.Parallel()
	result, err := renderXlsx(t, xlsxPackage(t, [][2]string{{"Blank", ``}, {"Data", `<row><c t="inlineStr"><is><t>agate</t></is></c></row>`}}, "", nil))
	require.NoError(t, err)
	require.Len(t, result.Evidence.Units, 2)
	assert.Empty(t, result.Evidence.Units[0].Text)
	assert.Contains(t, result.Evidence.Units[1].Text, "agate")
}

func TestUnreadableDocumentsFailClosed(t *testing.T) {
	t.Parallel()
	validDocx := docxPackage(t, para("text"), nil)
	sheet := [][2]string{{"S", `<row><c t="inlineStr"><is><t>x</t></is></c></row>`}}
	cases := []struct {
		name   string
		render func() (document.RenditionResult, error)
		code   document.RenditionErrorCode
	}{
		{"no text at all", func() (document.RenditionResult, error) { return renderDocx(t, docxPackage(t, `<w:p/>`, nil)) }, document.RenditionErrorUnsupportedInput},
		{"truncated main part", func() (document.RenditionResult, error) {
			return renderDocx(t, docxPackage(t, para("text"), map[string]string{"word/document.xml": `<w:document ` + nsWord + `><w:body><w:p>`}))
		}, document.RenditionErrorUnsupportedInput},
		{"document type declaration", func() (document.RenditionResult, error) {
			return renderDocx(t, docxPackage(t, para("text"), map[string]string{"word/document.xml": `<!DOCTYPE w:document [<!ENTITY x "boom">]><w:document ` + nsWord + `><w:body>` + para("&x;") + `</w:body></w:document>`}))
		}, document.RenditionErrorUnsupportedInput},
		{"wrong root element", func() (document.RenditionResult, error) {
			return renderDocx(t, docxPackage(t, para("text"), map[string]string{"word/document.xml": `<w:other ` + nsWord + `/>`}))
		}, document.RenditionErrorUnsupportedInput},
		{"bytes are not the declared format", func() (document.RenditionResult, error) {
			return render(t, validDocx, "a.xlsx", "spreadsheet", xlsxType)
		}, document.RenditionErrorUnsupportedInput},
		{"not a package", func() (document.RenditionResult, error) { return renderDocx(t, []byte("PK not really")) }, document.RenditionErrorUnsupportedInput},
		{"sheet part missing", func() (document.RenditionResult, error) {
			return renderXlsx(t, xlsxPackage(t, sheet, "", map[string]string{"xl/worksheets/sheet1.xml": ""}))
		}, document.RenditionErrorUnsupportedInput},
		{"sheet relationship leaves the package", func() (document.RenditionResult, error) {
			return renderXlsx(t, xlsxPackage(t, sheet, "", map[string]string{"xl/_rels/workbook.xml.rels": `<Relationships ` + relNS + `><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="https://example.test/sheet.xml" TargetMode="External"/></Relationships>`}))
		}, document.RenditionErrorUnsupportedInput},
		{"sheet relationship escapes the package", func() (document.RenditionResult, error) {
			return renderXlsx(t, xlsxPackage(t, sheet, "", map[string]string{"xl/_rels/workbook.xml.rels": `<Relationships ` + relNS + `><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="../../x.xml"/></Relationships>`}))
		}, document.RenditionErrorUnsupportedInput},
		{"shared string index out of range", func() (document.RenditionResult, error) {
			return renderXlsx(t, xlsxPackage(t, [][2]string{{"S", `<row><c t="s"><v>7</v></c></row>`}}, `<si><t>one</t></si>`, nil))
		}, document.RenditionErrorUnsupportedInput},
		{"slide part missing", func() (document.RenditionResult, error) {
			return renderPptx(t, pptxPackage(t, []string{shape("x")}, map[string]string{"ppt/slides/slide10.xml": ""}))
		}, document.RenditionErrorUnsupportedInput},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result, err := tc.render()
			requireClass(t, result, err, tc.code)
		})
	}
}

func TestOversizedInputIsRejectedNotTruncated(t *testing.T) {
	t.Parallel()
	big := strings.Repeat("granite ", 200_000)
	data := docxPackage(t, para(big), nil)
	t.Run("output budget", func(t *testing.T) {
		t.Parallel()
		result, err := renderWith(t.Context(), t, Profile{MaxDocumentBytes: 8 << 20, MaxUnits: 1000}, data, "a.docx", "word", docxType,
			func(a *document.RenditionAuthorization) { a.MaxTotalResultBytes = 64 << 10 })
		requireClass(t, result, err, document.RenditionErrorPolicyRejected)
	})
	t.Run("virtual unit budget", func(t *testing.T) {
		t.Parallel()
		result, err := renderWith(t.Context(), t, Profile{MaxDocumentBytes: 8 << 20, MaxUnits: 3}, data, "a.docx", "word", docxType,
			func(a *document.RenditionAuthorization) { a.MaxTotalResultBytes = 8 << 20 })
		requireClass(t, result, err, document.RenditionErrorPolicyRejected)
	})
	t.Run("source bytes", func(t *testing.T) {
		t.Parallel()
		result, err := renderWith(t.Context(), t, Profile{MaxDocumentBytes: 1 << 10, MaxUnits: 1000}, data, "a.docx", "word", docxType, nil)
		requireClass(t, result, err, document.RenditionErrorPolicyRejected)
	})
	t.Run("sheet output budget", func(t *testing.T) {
		t.Parallel()
		sheet := `<row><c t="inlineStr"><is><t>` + big + `</t></is></c></row>`
		result, err := renderWith(t.Context(), t, Profile{MaxDocumentBytes: 8 << 20, MaxUnits: 1000},
			xlsxPackage(t, [][2]string{{"S", sheet}}, "", nil), "a.xlsx", "spreadsheet", xlsxType,
			func(a *document.RenditionAuthorization) { a.MaxTotalResultBytes = 64 << 10 })
		requireClass(t, result, err, document.RenditionErrorPolicyRejected)
	})
}

func TestNestedElementsBeyondTheDepthLimitAreRejected(t *testing.T) {
	t.Parallel()
	deep := strings.Repeat(`<w:sdt>`, 400) + para("text") + strings.Repeat(`</w:sdt>`, 400)
	result, err := renderDocx(t, docxPackage(t, deep, nil))
	requireClass(t, result, err, document.RenditionErrorPolicyRejected)
}

func TestCanceledRenderReportsCancellation(t *testing.T) {
	t.Parallel()
	p, err := New(Profile{MaxDocumentBytes: 8 << 20, MaxUnits: 1000})
	require.NoError(t, err)
	upload := mediatest.NewUpload(docxPackage(t, para("text"), nil), document.AuthorizedUploadMetadata{Filename: "a.docx", MediaFamily: "word", MediaType: docxType})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result, err := p.Render(ctx, upload, mediatest.Authorization(p.Descriptor(), upload.Metadata()))
	requireClass(t, result, err, document.RenditionErrorCanceled)
}

func TestDescriptorDeclaresOnlyTheThreeFormats(t *testing.T) {
	t.Parallel()
	p, err := New(Profile{MaxDocumentBytes: 1 << 20, MaxUnits: 10})
	require.NoError(t, err)
	descriptor := p.Descriptor()
	assert.Equal(t, document.RenditionTrustLocalProcess, descriptor.TrustBoundary)
	assert.Len(t, descriptor.SupportedFormats, 3)
	for _, format := range []struct{ family, mediaType string }{{"word", docxType}, {"spreadsheet", xlsxType}, {"presentation", pptxType}} {
		assert.True(t, descriptor.Supports(document.RenditionFormatCapability{MediaFamily: format.family, MediaType: format.mediaType, InputKind: document.RenditionInputOriginalFile}))
	}
	_, err = New(Profile{})
	require.Error(t, err)
}

func TestParagraphPropertiesOutsideAParagraphAreRefusedNotPanicked(t *testing.T) {
	t.Parallel()
	body := para("first") + `<w:numPr><w:numId w:val="1"/></w:numPr>` + para("second")
	result, err := renderDocx(t, docxPackage(t, body, nil))
	requireClass(t, result, err, document.RenditionErrorUnsupportedInput)
}

func TestWorkbookWithAChartSheetKeepsItsWorksheets(t *testing.T) {
	t.Parallel()
	data := xlsxPackage(t, [][2]string{{"Data", `<row><c t="inlineStr"><is><t>basalt total</t></is></c></row>`}, {"Chart", ``}}, "", map[string]string{
		"xl/_rels/workbook.xml.rels": `<Relationships ` + relNS + `><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>` +
			`<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/chartsheet" Target="chartsheets/sheet1.xml"/></Relationships>`,
	})
	result, err := renderXlsx(t, data)
	require.NoError(t, err)
	require.Len(t, result.Evidence.Units, 2)
	assert.Equal(t, "Data", result.Evidence.Units[0].Locator.Name)
	assert.Contains(t, result.Evidence.Units[0].Text, "basalt total")
	assert.Equal(t, "Chart", result.Evidence.Units[1].Locator.Name)
	assert.Empty(t, result.Evidence.Units[1].Text, "a chart sheet has no cell text")
}

// strict rewrites a transitional fixture into the ISO strict namespaces.
func strict(t *testing.T, data []byte) []byte {
	t.Helper()
	replacer := strings.NewReplacer(
		"http://schemas.openxmlformats.org/wordprocessingml/2006/main", "http://purl.oclc.org/ooxml/wordprocessingml/main",
		"http://schemas.openxmlformats.org/spreadsheetml/2006/main", "http://purl.oclc.org/ooxml/spreadsheetml/main",
		"http://schemas.openxmlformats.org/presentationml/2006/main", "http://purl.oclc.org/ooxml/presentationml/main",
		"http://schemas.openxmlformats.org/drawingml/2006/main", "http://purl.oclc.org/ooxml/drawingml/main",
		"http://schemas.openxmlformats.org/officeDocument/2006/relationships", "http://purl.oclc.org/ooxml/officeDocument/relationships",
	)
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	require.NoError(t, err)
	var out bytes.Buffer
	writer := zip.NewWriter(&out)
	for _, file := range reader.File {
		body, err := file.Open()
		require.NoError(t, err)
		content, err := io.ReadAll(body)
		require.NoError(t, err)
		name := file.Name
		text := string(content)
		if name != "[Content_Types].xml" {
			text = replacer.Replace(text)
		}
		entry, err := writer.Create(name)
		require.NoError(t, err)
		_, err = entry.Write([]byte(text))
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	return out.Bytes()
}

func TestStrictPackagesReadLikeTransitionalOnes(t *testing.T) {
	t.Parallel()
	docx, err := renderDocx(t, strict(t, docxPackage(t, para("strict basalt"), nil)))
	require.NoError(t, err)
	assert.Contains(t, docx.Evidence.Units[0].Text, "strict basalt")
	xlsx, err := renderXlsx(t, strict(t, xlsxPackage(t, [][2]string{{"S", `<row><c t="inlineStr"><is><t>strict granite</t></is></c></row>`}}, "", nil)))
	require.NoError(t, err)
	assert.Contains(t, xlsx.Evidence.Units[0].Text, "strict granite")
	pptx, err := renderPptx(t, strict(t, pptxPackage(t, []string{shape("strict marble")}, nil)))
	require.NoError(t, err)
	assert.Contains(t, pptx.Evidence.Units[0].Text, "strict marble")
}

func TestNoBreakHyphenKeepsTheWordWhole(t *testing.T) {
	t.Parallel()
	body := `<w:p><w:r><w:t>non</w:t><w:noBreakHyphen/><w:t>profit</w:t></w:r></w:p>`
	result, err := renderDocx(t, docxPackage(t, body, nil))
	require.NoError(t, err)
	assert.Contains(t, result.Evidence.Units[0].Text, "non\u2011profit")
}
