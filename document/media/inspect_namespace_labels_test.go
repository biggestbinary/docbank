package media_test

import (
	"bytes"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document/media"
)

const (
	drawingNS   = "http://schemas.openxmlformats.org/drawingml/2006/main"
	customXMLNS = "http://schemas.openxmlformats.org/officeDocument/2006/customXml"
	xsdNS       = "http://www.w3.org/2001/XMLSchema"
	docxMedia   = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
)

func inspectPackage(t *testing.T, name, mediaType string, entries []zipEntry) media.CapabilityRecord {
	t.Helper()
	data := zipBytes(t, entries)
	policy := inspectionPolicy(data, name, mediaType)
	policy.NativeOffice, policy.LocalOffice = true, true
	record, err := media.InspectCapability(t.Context(), bytes.NewReader(data), policy)
	require.NoError(t, err)
	return record
}

func labelDocx(extra ...zipEntry) []zipEntry {
	entries := []zipEntry{{name: "[Content_Types].xml", body: `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`}}
	if !slices.ContainsFunc(extra, func(entry zipEntry) bool { return entry.name == "word/document.xml" }) {
		entries = append(entries, zipEntry{name: "word/document.xml", body: `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"/>`})
	}
	return append(entries, extra...)
}

func slideWithAction(action string) string {
	return `<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="` + drawingNS + `"><p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:rPr>` +
		`<a:hlinkClick action="` + action + `"/></a:rPr><a:t>jump</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`
}

const xsdOpen = `<xs:schema xmlns:xs="` + xsdNS + `" targetNamespace="urn:example:invalid:data">`

func TestNamespaceLabelsDoNotRefuseAnOfficeFile(t *testing.T) {
	t.Parallel()
	graphic := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:a="` + drawingNS + `"><w:body><w:p><w:r><w:drawing>` +
		`<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/chart"/></a:graphic></w:drawing></w:r></w:p></w:body></w:document>`
	schemaRef := `<ds:datastoreItem xmlns:ds="` + customXMLNS + `" ds:itemID="{00000000-0000-0000-0000-000000000000}"><ds:schemaRefs>` +
		`<ds:schemaRef ds:uri="http://example.invalid/schema"/></ds:schemaRefs></ds:datastoreItem>`
	xsd := xsdOpen + `<xs:import namespace="http://example.invalid/ns" schemaLocation="http://example.invalid/ns.xsd"/></xs:schema>`
	for name, test := range map[string]struct {
		extra []zipEntry
		pptx  bool
	}{
		"graphicData uri":             {extra: []zipEntry{{name: "word/document.xml", body: graphic}}},
		"customXml schemaRef uri":     {extra: []zipEntry{{name: "customXml/itemProps1.xml", body: schemaRef}}},
		"customXml schema namespaces": {extra: []zipEntry{{name: "customXml/item1.xml", body: xsd}}},
		"slide jump":                  {extra: []zipEntry{{name: "ppt/slides/slide1.xml", body: slideWithAction("ppaction://hlinksldjump")}}, pptx: true},
		"show jump":                   {extra: []zipEntry{{name: "ppt/slides/slide1.xml", body: slideWithAction("ppaction://hlinkshowjump?jump=nextslide")}}, pptx: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var record media.CapabilityRecord
			if test.pptx {
				record = inspectPackage(t, "a.pptx", pptxMediaType, validPPTXEntries(test.extra...))
			} else {
				record = inspectPackage(t, "a.docx", docxMedia, labelDocx(test.extra...))
			}
			assert.True(t, record.Eligible, "%+v", record)
		})
	}
}

const contentTypeSchema = `<ct:contentTypeSchema xmlns:ct="http://schemas.microsoft.com/office/2006/metadata/contentType">` + xsdOpen

// Saved Office files carry these values. No reader opens any of them.
func TestOfficeMetadataDoesNotRefuseAnOfficeFile(t *testing.T) {
	t.Parallel()
	const sheet = `<x xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`
	for name, entry := range map[string]zipEntry{
		"workbook save folder": {name: "xl/workbook.xml", body: sheet + `<a:absPath xmlns:a="http://schemas.microsoft.com/office/spreadsheetml/2010/11/ac" url="https://example.invalid/team/"/></x>`},
		"shown link text":      {name: "xl/worksheets/sheet1.xml", body: sheet + `<hyperlink ref="A1" display="https://example.invalid/page"/></x>`},
		"filter value":         {name: "xl/worksheets/sheet1.xml", body: sheet + `<filter val="https://example.invalid/page"/></x>`},
		"comment link": {name: "xl/threadedComments/threadedComment1.xml", body: `<ThreadedComments xmlns="http://schemas.microsoft.com/office/spreadsheetml/2018/threadedcomments" xmlns:t="http://schemas.microsoft.com/office/spreadsheetml/2020/threadedcomments2">` +
			`<t:hyperlink startIndex="0" length="4" url="https://example.invalid/page"/></ThreadedComments>`},
		"alt text": {name: "word/document.xml", body: `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing">` +
			`<wp:docPr id="1" name="Picture 1" descr="https://example.invalid/page"/></w:document>`},
		"SharePoint schema wrapper": {name: "customXml/item1.xml", body: contentTypeSchema + `<xs:import namespace="http://example.invalid/ns" schemaLocation="http://example.invalid/ns.xsd"/></xs:schema></ct:contentTypeSchema>`},
		"diagram version":           {name: "word/diagrams/data1.xml", body: `<d:dataModelExt xmlns:d="http://schemas.microsoft.com/office/drawing/2008/diagram" minVer="http://schemas.openxmlformats.org/drawingml/2006/diagram"/>`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			record := inspectPackage(t, "a.docx", docxMedia, labelDocx(entry))
			assert.True(t, record.Eligible, "%+v", record)
		})
	}
}

func TestStrictDrawingMLLabelsDoNotRefuseAnOfficeFile(t *testing.T) {
	t.Parallel()
	const strictDrawing = "http://purl.oclc.org/ooxml/drawingml/main"
	frame := func(attributes string) string {
		return `<p:sld xmlns:p="http://purl.oclc.org/ooxml/presentationml/main" xmlns:a="` + strictDrawing + `"><p:cSld><p:spTree><p:graphicFrame>` +
			`<a:graphic><a:graphicData uri="http://purl.oclc.org/ooxml/drawingml/chart"` + attributes + `/></a:graphic></p:graphicFrame></p:spTree></p:cSld></p:sld>`
	}
	jump := `<p:sld xmlns:p="http://purl.oclc.org/ooxml/presentationml/main" xmlns:a="` + strictDrawing + `"><p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:rPr>` +
		`<a:hlinkClick action="ppaction://hlinksldjump"/></a:rPr><a:t>jump</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`
	slide := func(body string) media.CapabilityRecord {
		return inspectPackage(t, "a.pptx", pptxMediaType, validPPTXEntries(zipEntry{name: "ppt/slides/slide1.xml", body: body}))
	}
	assert.True(t, slide(frame("")).Eligible)
	assert.True(t, slide(jump).Eligible)
	assert.Equal(t, media.CapabilityReasonExternalReference, slide(frame(` href="http://example.invalid/x"`)).Reason)
}

func TestNamespaceLabelAllowanceKeepsRealResourcesRefused(t *testing.T) {
	t.Parallel()
	const url = "http://example.invalid/x"
	for name, test := range map[string]struct {
		entry zipEntry
		pptx  bool
	}{
		"uri on another element": {entry: zipEntry{name: "word/document.xml",
			body: `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:a="` + drawingNS + `"><a:blip uri="` + url + `"/></w:document>`}},
		"graphicData with a locator": {entry: zipEntry{name: "word/document.xml",
			body: `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:a="` + drawingNS + `"><a:graphicData uri="urn:example:ok" href="` + url + `"/></w:document>`}},
		"schemaRef look-alike": {entry: zipEntry{name: "customXml/itemProps1.xml",
			body: `<ds:datastoreItem xmlns:ds="urn:example:other"><ds:schemaRef ds:uri="` + url + `"/></ds:datastoreItem>`}},
		"schema import outside customXml": {entry: zipEntry{name: "word/document.xml",
			body: xsdOpen + `<xs:import schemaLocation="` + url + `"/></xs:schema>`}},
		"customXml schema source": {entry: zipEntry{name: "customXml/item1.xml",
			body: xsdOpen + `<xs:annotation><xs:documentation source="` + url + `"/></xs:annotation></xs:schema>`}},
		"customXml schema include": {entry: zipEntry{name: "customXml/item1.xml",
			body: xsdOpen + `<xs:include schemaLocation="` + url + `"/></xs:schema>`}},
		"customXml data": {entry: zipEntry{name: "customXml/item1.xml",
			body: `<data xmlns:xs="` + xsdNS + `"><xs:import schemaLocation="` + url + `"/></data>`}},
		"save folder on another element": {entry: zipEntry{name: "xl/workbook.xml",
			body: `<x xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><webPr url="` + url + `"/></x>`}},
		"alt text look-alike": {entry: zipEntry{name: "word/document.xml",
			body: `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:o="urn:example:other"><o:docPr descr="` + url + `"/></w:document>`}},
		"SharePoint schema include": {entry: zipEntry{name: "customXml/item1.xml",
			body: contentTypeSchema + `<xs:include schemaLocation="` + url + `"/></xs:schema></ct:contentTypeSchema>`}},
		"launch a program": {pptx: true, entry: zipEntry{name: "ppt/slides/slide1.xml", body: slideWithAction("ppaction://program")}},
		"open a file":      {pptx: true, entry: zipEntry{name: "ppt/slides/slide1.xml", body: slideWithAction("ppaction://hlinkfile")}},
		"slide jump look-alike": {pptx: true, entry: zipEntry{name: "ppt/slides/slide1.xml",
			body: slideWithAction("ppaction://hlinksldjump@example.invalid")}},
		"jump on a non-link element": {pptx: true, entry: zipEntry{name: "ppt/slides/slide1.xml",
			body: `<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="` + drawingNS + `"><a:blip action="ppaction://hlinksldjump"/></p:sld>`}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var record media.CapabilityRecord
			if test.pptx {
				record = inspectPackage(t, "a.pptx", pptxMediaType, validPPTXEntries(test.entry))
			} else {
				record = inspectPackage(t, "a.docx", docxMedia, labelDocx(test.entry))
			}
			assert.Equal(t, media.CapabilityReasonExternalReference, record.Reason, "%+v", record)
		})
	}
}
