package media_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.kenn.io/docbank/document/media"
)

func syntheticArchive(parts ...string) []byte {
	return []byte("MIME-Version: 1.0\r\nContent-Type: multipart/related; type=\"text/html\"; boundary=\"B1\"\r\n\r\n--B1\r\n" +
		strings.Join(parts, "\r\n--B1\r\n") + "\r\n--B1--\r\n")
}

const syntheticHTMLPart = "Content-Type: text/html; charset=utf-8\r\n\r\n<html><body><p>synthetic</p></body></html>"

func inspectBytes(t *testing.T, data []byte, filename, mediaType string, configure func(*media.InspectionPolicy)) media.CapabilityRecord {
	t.Helper()
	policy := inspectionPolicy(data, filename, mediaType)
	if configure != nil {
		configure(&policy)
	}
	record, err := media.InspectCapability(t.Context(), bytes.NewReader(data), policy)
	require.NoError(t, err)
	return record
}

func TestInspectAdmitsMHTMLByContent(t *testing.T) {
	data := syntheticArchive(syntheticHTMLPart, "Content-Type: image/png\r\nContent-Transfer-Encoding: base64\r\nContent-ID: <a@example.test>\r\n\r\nUE5H")
	for _, test := range []struct{ filename, mediaType string }{
		{"page.mhtml", "multipart/related"},
		{"page.mht", "multipart/related"},
		{"page.doc", "multipart/related"},
		{"page.doc", "application/msword"},
	} {
		t.Run(test.filename+" "+test.mediaType, func(t *testing.T) {
			record := inspectBytes(t, data, test.filename, test.mediaType, nil)
			assert.True(t, record.Eligible, record.Reason)
			assert.Equal(t, "mhtml", record.Format)
			assert.Equal(t, "multipart/related", record.MediaType)
			assert.Equal(t, int64(2), record.Measurements.Entries)
		})
	}
}

func TestInspectKeepsTrueWordDocumentsRefused(t *testing.T) {
	compound := append([]byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}, bytes.Repeat([]byte{0}, 512)...)
	record := inspectBytes(t, compound, "page.doc", "application/msword", nil)
	assert.False(t, record.Eligible)
	assert.Equal(t, media.CapabilityReasonUnboundedFamily, record.Reason)
}

func TestInspectRefusesMHTMLWithoutAWebArchiveName(t *testing.T) {
	data := syntheticArchive(syntheticHTMLPart)
	record := inspectBytes(t, data, "page.txt", "multipart/related", nil)
	assert.False(t, record.Eligible)
	assert.Equal(t, media.CapabilityReasonMalformed, record.Reason)
}

func TestInspectBoundsMHTMLPartsAndBytes(t *testing.T) {
	many := make([]string, 0, 6)
	for range 6 {
		many = append(many, "Content-Type: text/plain\r\n\r\npart")
	}
	data := syntheticArchive(append([]string{syntheticHTMLPart}, many...)...)
	for _, test := range []struct {
		name      string
		configure func(*media.InspectionPolicy)
		want      media.CapabilityReason
	}{
		{"within limits", func(*media.InspectionPolicy) {}, media.CapabilityReasonEligible},
		{"part count", func(p *media.InspectionPolicy) { p.MaxEntries = 3 }, media.CapabilityReasonEntryCount},
		{"part bytes", func(p *media.InspectionPolicy) { p.MaxEntryBytes = 20 }, media.CapabilityReasonEntryBytes},
		{"expanded bytes", func(p *media.InspectionPolicy) { p.MaxExpandedBytes = 60 }, media.CapabilityReasonExpandedBytes},
		{"characters", func(p *media.InspectionPolicy) { p.MaxCharacters = 30 }, media.CapabilityReasonSemanticUnits},
	} {
		t.Run(test.name, func(t *testing.T) {
			record := inspectBytes(t, data, "page.mht", "multipart/related", test.configure)
			assert.Equal(t, test.want, record.Reason)
			assert.Equal(t, test.want == media.CapabilityReasonEligible, record.Eligible)
		})
	}
}

func TestInspectBoundsMHTMLNesting(t *testing.T) {
	inner := syntheticHTMLPart
	for depth := range 20 {
		boundary := fmt.Sprintf("N%d", depth)
		inner = "Content-Type: multipart/alternative; boundary=\"" + boundary + "\"\r\n\r\n--" + boundary + "\r\n" + inner + "\r\n--" + boundary + "--"
	}
	record := inspectBytes(t, syntheticArchive(inner), "deep.mhtml", "multipart/related", nil)
	assert.False(t, record.Eligible)
	assert.Equal(t, media.CapabilityReasonNestedContainer, record.Reason)
}

func TestInspectRefusesMalformedMHTML(t *testing.T) {
	for name, data := range map[string]string{
		"no html part":     string(syntheticArchive("Content-Type: image/png\r\n\r\nx")),
		"boundary missing": "Content-Type: multipart/related; type=\"text/html\"\r\n\r\nbody",
		"empty container":  "Content-Type: multipart/related; boundary=B1\r\n\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			record := inspectBytes(t, []byte(data), "page.mht", "multipart/related", nil)
			assert.False(t, record.Eligible)
			assert.Equal(t, media.CapabilityReasonMalformed, record.Reason)
		})
	}
}

func TestInspectBoundsEmailMIMETree(t *testing.T) {
	var message strings.Builder
	message.WriteString("From: a@example.test\r\nDate: Mon, 01 Jan 2024 00:00:00 +0000\r\nContent-Type: multipart/mixed; boundary=M\r\n\r\n")
	for range 5 {
		message.WriteString("--M\r\nContent-Type: text/plain\r\n\r\nsynthetic\r\n")
	}
	message.WriteString("--M--\r\n")
	data := []byte(message.String())

	record := inspectBytes(t, data, "mail.eml", "message/rfc822", nil)
	assert.True(t, record.Eligible, record.Reason)
	assert.Equal(t, int64(5), record.Measurements.Entries)

	record = inspectBytes(t, data, "mail.eml", "message/rfc822", func(p *media.InspectionPolicy) { p.MaxEntries = 2 })
	assert.Equal(t, media.CapabilityReasonEntryCount, record.Reason)
	record = inspectBytes(t, data, "mail.eml", "message/rfc822", func(p *media.InspectionPolicy) { p.MaxExpandedBytes = 10 })
	assert.Equal(t, media.CapabilityReasonExpandedBytes, record.Reason)

	flat := []byte("From: a@example.test\r\nDate: Mon, 01 Jan 2024 00:00:00 +0000\r\n\r\nbody")
	record = inspectBytes(t, flat, "mail.eml", "message/rfc822", nil)
	assert.True(t, record.Eligible)
	assert.Zero(t, record.Measurements.Entries)
}

func TestInspectMeasuresDecodedMHTMLTextNotTheEncodedContainer(t *testing.T) {
	lines := strings.Repeat("line\n", 400)
	encoded := base64.StdEncoding.EncodeToString([]byte("<pre>" + lines + "</pre>"))
	data := syntheticArchive("Content-Type: text/html\r\nContent-Transfer-Encoding: base64\r\n\r\n" + encoded)
	record := inspectBytes(t, data, "pages.mht", "multipart/related", func(p *media.InspectionPolicy) { p.MaxTextLines = 100 })
	assert.False(t, record.Eligible)
	assert.Equal(t, media.CapabilityReasonSemanticUnits, record.Reason)

	record = inspectBytes(t, data, "pages.mht", "multipart/related", func(p *media.InspectionPolicy) { p.MaxCharacters = 500 })
	assert.Equal(t, media.CapabilityReasonSemanticUnits, record.Reason)

	record = inspectBytes(t, data, "pages.mht", "multipart/related", nil)
	require.True(t, record.Eligible, record.Reason)
	assert.GreaterOrEqual(t, record.Measurements.TextLines, int64(400))
	assert.GreaterOrEqual(t, record.Measurements.Characters, int64(2000))
}

func TestInspectRefusesAnHTMLPartThatCannotBeDecoded(t *testing.T) {
	data := syntheticArchive(syntheticHTMLPart, "Content-Type: text/html\r\nContent-Transfer-Encoding: uuencode\r\n\r\nlost page")
	record := inspectBytes(t, data, "pages.mht", "multipart/related", nil)
	assert.False(t, record.Eligible)
	assert.Equal(t, media.CapabilityReasonMalformed, record.Reason)
}

func TestInspectCountsHTMLCharactersAfterCharsetDecoding(t *testing.T) {
	text := "<p>" + strings.Repeat("a", 100) + "</p>"
	var utf16 []byte
	for _, r := range text {
		utf16 = append(utf16, byte(r), 0)
	}
	data := syntheticArchive("Content-Type: text/html; charset=utf-16le\r\nContent-Transfer-Encoding: base64\r\n\r\n" +
		base64.StdEncoding.EncodeToString(utf16))
	record := inspectBytes(t, data, "pages.mht", "multipart/related", nil)
	require.True(t, record.Eligible, record.Reason)
	assert.Equal(t, int64(len([]rune(text))), record.Measurements.Characters)
}

func TestInspectRefusesHTMLThatTheRendererCouldNotDecode(t *testing.T) {
	for name, part := range map[string]string{
		"unknown charset":     "Content-Type: text/html; charset=x-synthetic-unknown\r\n\r\n<p>text</p>",
		"invalid, no charset": "Content-Type: text/html\r\nContent-Transfer-Encoding: 8bit\r\n\r\n<p>\xc3\x28</p>",
		"meta charset only":   "Content-Type: text/html\r\nContent-Transfer-Encoding: 8bit\r\n\r\n<meta charset=\"iso-8859-1\"><p>caf\xe9</p>",
	} {
		t.Run(name, func(t *testing.T) {
			record := inspectBytes(t, syntheticArchive(part), "pages.mht", "multipart/related", nil)
			assert.False(t, record.Eligible)
			assert.Equal(t, media.CapabilityReasonMalformed, record.Reason)
		})
	}
}
