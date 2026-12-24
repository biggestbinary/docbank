package media_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document/media"
)

const (
	relsOpen        = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`
	relTypeBase     = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	relTypeStrict   = "http://purl.oclc.org/ooxml/officeDocument/relationships/"
	pptxMediaType   = "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	slideRelsEntry  = "ppt/slides/_rels/slide1.xml.rels"
	externalExample = "https://example.invalid/target"
)

func relationship(attributes string) string { return `<Relationship Id="r1" ` + attributes + `/>` }

func inspectDeck(t *testing.T, relsBody string, native bool) media.CapabilityRecord {
	t.Helper()
	data := zipBytes(t, validPPTXEntries(zipEntry{name: slideRelsEntry, body: relsBody}))
	policy := inspectionPolicy(data, "deck.pptx", pptxMediaType)
	policy.NativeOffice = native
	record, err := media.InspectCapability(t.Context(), bytes.NewReader(data), policy)
	require.NoError(t, err)
	return record
}

func TestNativeOfficeAcceptsHyperlinkOnlyExternalRelationships(t *testing.T) {
	t.Parallel()
	for name, attributes := range map[string]string{
		"transitional": `Type="` + relTypeBase + `hyperlink" Target="` + externalExample + `" TargetMode="External"`,
		"strict":       `Type="` + relTypeStrict + `hyperlink" Target="` + externalExample + `" TargetMode="External"`,
		"mailto":       `Type="` + relTypeBase + `hyperlink" Target="mailto:someone@example.invalid" TargetMode="External"`,
		"file link":    `Type="` + relTypeBase + `hyperlink" Target="file:///C:/notes.txt" TargetMode="External"`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			record := inspectDeck(t, relsOpen+relationship(attributes)+`</Relationships>`, true)
			assert.True(t, record.Eligible, "%+v", record)
		})
	}
}

func TestNativeOfficeStillRefusesEveryOtherExternalRelationship(t *testing.T) {
	t.Parallel()
	hyperlink := relationship(`Type="` + relTypeBase + `hyperlink" Target="` + externalExample + `" TargetMode="External"`)
	refused := map[string]string{
		"remote image":      `<Relationship Id="r2" Type="` + relTypeBase + `image" Target="` + externalExample + `/x.png" TargetMode="External"/>`,
		"linked object":     `<Relationship Id="r2" Type="` + relTypeBase + `oleObject" Target="file:///C:/book.xlsx" TargetMode="External"/>`,
		"attached template": `<Relationship Id="r2" Type="` + relTypeBase + `attachedTemplate" Target="` + externalExample + `/t.dotm" TargetMode="External"/>`,
		"data connection":   `<Relationship Id="r2" Type="` + relTypeBase + `externalLink" Target="` + externalExample + `/c.xlsx" TargetMode="External"/>`,
		"frame":             `<Relationship Id="r2" Type="` + relTypeBase + `frame" Target="` + externalExample + `/f.html" TargetMode="External"/>`,
		"no type":           `<Relationship Id="r2" Target="` + externalExample + `" TargetMode="External"/>`,
		"lookalike type":    `<Relationship Id="r2" Type="` + relTypeBase + `hyperlinks" Target="` + externalExample + `" TargetMode="External"/>`,
		"case variant":      `<Relationship Id="r2" Type="` + relTypeBase + `Hyperlink" Target="` + externalExample + `" TargetMode="External"/>`,
		"repeated type":     `<Relationship Id="r2" Type="` + relTypeBase + `hyperlink" Type="` + relTypeBase + `image" Target="` + externalExample + `" TargetMode="External"/>`,
		"repeated target":   `<Relationship Id="r2" Type="` + relTypeBase + `hyperlink" Target="a" Target="` + externalExample + `" TargetMode="External"/>`,
		"repeated mode":     `<Relationship Id="r2" Type="` + relTypeBase + `hyperlink" Target="` + externalExample + `" TargetMode="Internal" TargetMode="External"/>`,
		"internal mode":     `<Relationship Id="r2" Type="` + relTypeBase + `hyperlink" Target="` + externalExample + `"/>`,
		"extra locator":     `<Relationship Id="r2" Type="` + relTypeBase + `hyperlink" Target="` + externalExample + `" TargetMode="External" Source="` + externalExample + `"/>`,
	}
	for name, other := range refused {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			alone := inspectDeck(t, relsOpen+other+`</Relationships>`, true)
			assert.Equal(t, media.CapabilityReasonExternalReference, alone.Reason, "%+v", alone)
			beside := inspectDeck(t, relsOpen+hyperlink+other+`</Relationships>`, true)
			assert.Equal(t, media.CapabilityReasonExternalReference, beside.Reason, "a hyperlink beside it must not excuse it: %+v", beside)
		})
	}
}

func TestHyperlinkAllowanceIsOptInAndLimitedToThePackageRelationships(t *testing.T) {
	t.Parallel()
	body := relsOpen + relationship(`Type="`+relTypeBase+`hyperlink" Target="`+externalExample+`" TargetMode="External"`) + `</Relationships>`
	assert.Equal(t, media.CapabilityReasonExternalReference, inspectDeck(t, body, false).Reason,
		"a policy that does not read through the native reader keeps refusing every external relationship")

	data := zipBytes(t, validPPTXEntries(zipEntry{name: "ppt/slides/slide1.xml", body: `<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" href="` + externalExample + `"/>`}))
	policy := inspectionPolicy(data, "deck.pptx", pptxMediaType)
	policy.NativeOffice = true
	record, err := media.InspectCapability(t.Context(), bytes.NewReader(data), policy)
	require.NoError(t, err)
	assert.Equal(t, media.CapabilityReasonExternalReference, record.Reason, "an external locator outside a relationships part is still refused")

	malformed := inspectDeck(t, relsOpen+relationship(`Type="`+relTypeBase+`hyperlink" Target="x" TargetMode="External"`), true)
	assert.Equal(t, media.CapabilityReasonMalformed, malformed.Reason)
}

func TestNativeOfficeAdmitsALocallyDeclaredHyperlinkRelationship(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"default namespace on the element": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship xmlns="http://schemas.openxmlformats.org/package/2006/relationships" Id="r1" Type="` + relTypeBase + `hyperlink" Target="` + externalExample + `" TargetMode="External"/></Relationships>`,
		"prefix declared on the element":   `<p:Relationships xmlns:p="http://schemas.openxmlformats.org/package/2006/relationships"><p:Relationship xmlns:q="urn:example:unrelated" Id="r1" Type="` + relTypeBase + `hyperlink" Target="` + externalExample + `" TargetMode="External"/></p:Relationships>`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.True(t, inspectDeck(t, body, true).Eligible)
		})
	}
	lookalike := `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship xmlns="urn:example:other" Id="r1" Type="` + relTypeBase + `hyperlink" Target="` + externalExample + `" TargetMode="External"/></Relationships>`
	assert.Equal(t, media.CapabilityReasonExternalReference, inspectDeck(t, lookalike, true).Reason,
		"an element outside the relationships namespace is not a hyperlink relationship")
}

func TestNativeOfficeAdmitsALinkTooltipButNotARealLocator(t *testing.T) {
	t.Parallel()
	slide := func(attributes string) string {
		return `<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"` +
			` xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:rPr>` +
			`<a:hlinkClick r:id="rId1" ` + attributes + `/></a:rPr><a:t>anchor</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`
	}
	inspect := func(body string) media.CapabilityRecord {
		rels := relsOpen + relationship(`Type="`+relTypeBase+`hyperlink" Target="`+externalExample+`" TargetMode="External"`) + `</Relationships>`
		data := zipBytes(t, validPPTXEntries(zipEntry{name: slideRelsEntry, body: rels}, zipEntry{name: "ppt/slides/slide1.xml", body: body}))
		policy := inspectionPolicy(data, "deck.pptx", pptxMediaType)
		policy.NativeOffice = true
		record, err := media.InspectCapability(t.Context(), bytes.NewReader(data), policy)
		require.NoError(t, err)
		return record
	}
	assert.True(t, inspect(slide(`tooltip="`+externalExample+`/tip"`)).Eligible, "a URL in the tooltip is only text the reader never emits")
	assert.Equal(t, media.CapabilityReasonExternalReference, inspect(slide(`href="`+externalExample+`/x"`)).Reason)
	assert.Equal(t, media.CapabilityReasonExternalReference, inspect(slide(`action="`+externalExample+`/x"`)).Reason)

	other := `<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:spTree><p:pic><p:blipFill><a:blip tooltip="` + externalExample + `"/></p:blipFill></p:pic></p:spTree></p:cSld></p:sld>`
	assert.Equal(t, media.CapabilityReasonExternalReference, inspect(other).Reason, "only a hyperlink element may carry a tooltip")

	word := func(body string) media.CapabilityRecord {
		data := zipBytes(t, []zipEntry{
			{name: "[Content_Types].xml", body: `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`},
			{name: "word/document.xml", body: body},
		})
		policy := inspectionPolicy(data, "a.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document")
		policy.NativeOffice, policy.LocalOffice = true, true
		record, err := media.InspectCapability(t.Context(), bytes.NewReader(data), policy)
		require.NoError(t, err)
		return record
	}
	const w = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`
	assert.True(t, word(`<w:document `+w+`><w:body><w:p><w:hyperlink w:tooltip="`+externalExample+`"><w:r><w:t>x</w:t></w:r></w:hyperlink></w:p></w:body></w:document>`).Eligible)
	assert.Equal(t, media.CapabilityReasonExternalReference, word(`<w:document `+w+`><w:body><w:p><w:hyperlink w:anchor="`+externalExample+`"><w:r><w:t>x</w:t></w:r></w:hyperlink></w:p></w:body></w:document>`).Reason)
}
