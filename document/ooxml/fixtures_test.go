package ooxml

import (
	"archive/zip"
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	docxType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	xlsxType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	pptxType = "application/vnd.openxmlformats-officedocument.presentationml.presentation"

	nsWord  = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`
	nsSheet = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	nsSlide = `xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	relNS   = `xmlns="http://schemas.openxmlformats.org/package/2006/relationships"`
)

// zipParts builds a synthetic package. Overrides replace or (with "") remove a part.
func zipParts(t *testing.T, base [][2]string, overrides map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	seen := map[string]bool{}
	write := func(name, body string) {
		file, err := writer.Create(name)
		require.NoError(t, err)
		_, err = file.Write([]byte(body))
		require.NoError(t, err)
	}
	for _, part := range base {
		seen[part[0]] = true
		body := part[1]
		if replaced, ok := overrides[part[0]]; ok {
			if replaced == "" {
				continue
			}
			body = replaced
		}
		write(part[0], body)
	}
	for name, body := range overrides {
		if !seen[name] && body != "" {
			write(name, body)
		}
	}
	require.NoError(t, writer.Close())
	return buffer.Bytes()
}

func contentTypes(partName, contentType string) string {
	return `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="` +
		partName + `" ContentType="` + contentType + `"/></Types>`
}

func docxPackage(t *testing.T, body string, overrides map[string]string) []byte {
	t.Helper()
	return zipParts(t, [][2]string{
		{"[Content_Types].xml", contentTypes("/word/document.xml", "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml")},
		{"word/document.xml", `<w:document ` + nsWord + `><w:body>` + body + `</w:body></w:document>`},
	}, overrides)
}

func para(text string) string { return `<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p>` }

func styled(style, text string) string {
	return `<w:p><w:pPr><w:pStyle w:val="` + style + `"/></w:pPr><w:r><w:t>` + text + `</w:t></w:r></w:p>`
}

func xlsxPackage(t *testing.T, sheets [][2]string, sharedStrings string, overrides map[string]string) []byte {
	t.Helper()
	var workbook, rels strings.Builder
	parts := [][2]string{{"[Content_Types].xml", contentTypes("/xl/workbook.xml", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml")}}
	for index, sheet := range sheets {
		id := fmt.Sprintf("rId%d", index+1)
		fmt.Fprintf(&workbook, `<sheet name="%s" sheetId="%d" r:id="%s"/>`, sheet[0], index+1, id)
		fmt.Fprintf(&rels, `<Relationship Id="%s" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet%d.xml"/>`, id, index+1)
		parts = append(parts, [2]string{fmt.Sprintf("xl/worksheets/sheet%d.xml", index+1),
			`<worksheet ` + nsSheet + `><sheetData>` + sheet[1] + `</sheetData></worksheet>`})
	}
	if sharedStrings != "" {
		rels.WriteString(`<Relationship Id="rIdS" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/sharedStrings" Target="sharedStrings.xml"/>`)
		parts = append(parts, [2]string{"xl/sharedStrings.xml", `<sst ` + nsSheet + `>` + sharedStrings + `</sst>`})
	}
	parts = append(parts,
		[2]string{"xl/workbook.xml", `<workbook ` + nsSheet + `><sheets>` + workbook.String() + `</sheets></workbook>`},
		[2]string{"xl/_rels/workbook.xml.rels", `<Relationships ` + relNS + `>` + rels.String() + `</Relationships>`})
	return zipParts(t, parts, overrides)
}

func pptxPackage(t *testing.T, slides []string, overrides map[string]string) []byte {
	t.Helper()
	var list, rels strings.Builder
	parts := [][2]string{{"[Content_Types].xml", contentTypes("/ppt/presentation.xml", "application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml")}}
	// The list order differs from the file numbering, so order must come from the list.
	for index := range slices.Backward(slides) {
		id := fmt.Sprintf("rId%d", index+1)
		fmt.Fprintf(&rels, `<Relationship Id="%s" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slide" Target="slides/slide%d.xml"/>`, id, 10-index)
		parts = append(parts, [2]string{fmt.Sprintf("ppt/slides/slide%d.xml", 10-index),
			`<p:sld ` + nsSlide + `><p:cSld><p:spTree>` + slides[index] + `</p:spTree></p:cSld></p:sld>`})
	}
	for index := range slides {
		fmt.Fprintf(&list, `<p:sldId id="%d" r:id="rId%d"/>`, 256+index, index+1)
	}
	parts = append(parts,
		[2]string{"ppt/presentation.xml", `<p:presentation ` + nsSlide + `><p:sldIdLst>` + list.String() + `</p:sldIdLst></p:presentation>`},
		[2]string{"ppt/_rels/presentation.xml.rels", `<Relationships ` + relNS + `>` + rels.String() + `</Relationships>`})
	return zipParts(t, parts, overrides)
}

func shape(text string) string {
	return `<p:sp><p:txBody><a:p><a:r><a:t>` + text + `</a:t></a:r></a:p></p:txBody></p:sp>`
}

func titleShape(text string) string {
	return `<p:sp><p:nvSpPr><p:nvPr><p:ph type="title"/></p:nvPr></p:nvSpPr><p:txBody><a:p><a:r><a:t>` + text + `</a:t></a:r></a:p></p:txBody></p:sp>`
}
