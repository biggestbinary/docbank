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
