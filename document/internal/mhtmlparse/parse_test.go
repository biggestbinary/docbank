package mhtmlparse

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testLimits = Limits{MaxParts: 20, MaxDepth: 4, MaxPartBytes: 1 << 20, MaxExpandedBytes: 4 << 20}

func archive(parts ...string) []byte {
	return []byte("MIME-Version: 1.0\r\nSubject: Synthetic\r\nContent-Type: multipart/related; type=\"text/html\"; boundary=\"B1\"\r\n\r\n--B1\r\n" +
		strings.Join(parts, "\r\n--B1\r\n") + "\r\n--B1--\r\n")
}

func htmlPart(body string) string {
	return "Content-Type: text/html; charset=utf-8\r\nContent-Location: https://example.test/page\r\n\r\n" + body
}

func TestParseDecodesTransferEncodingsAndKeepsSelectedBodies(t *testing.T) {
	logo := base64.StdEncoding.EncodeToString([]byte("PNGDATA"))
	data := archive(
		"Content-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n<p>caf=C3=A9 =3D ok</p>",
		"Content-Type: image/png\r\nContent-Transfer-Encoding: base64\r\nContent-ID: <logo@example.test>\r\n\r\n"+logo[:4]+"\r\n"+logo[4:],
	)
	got, err := Parse(data, testLimits, func(mediaType string) bool { return mediaType == "text/html" })
	require.NoError(t, err)
	require.Len(t, got.Parts, 2)
	assert.Equal(t, "<p>café = ok</p>", string(got.Parts[0].Body))
	assert.Nil(t, got.Parts[1].Body)
	assert.Equal(t, int64(len("PNGDATA")), got.Parts[1].Size)
	assert.Equal(t, "logo@example.test", got.Parts[1].ContentID)
	root, ok := got.Root()
	require.True(t, ok)
	assert.Equal(t, 0, root.Index)
}

func TestParseRootPrefersStartParameter(t *testing.T) {
	data := []byte("Content-Type: multipart/related; boundary=B1; start=\"<two@example.test>\"\r\n\r\n--B1\r\nContent-Type: text/html\r\nContent-ID: <one@example.test>\r\n\r\n<p>one</p>\r\n--B1\r\nContent-Type: text/html\r\nContent-ID: <two@example.test>\r\n\r\n<p>two</p>\r\n--B1--\r\n")
	got, err := Parse(data, testLimits, nil)
	require.NoError(t, err)
	root, ok := got.Root()
	require.True(t, ok)
	assert.Equal(t, 1, root.Index)
}

func TestParseWalksNestedMultipartAndEnforcesLimits(t *testing.T) {
	nested := "Content-Type: multipart/alternative; boundary=\"B2\"\r\n\r\n--B2\r\n" + htmlPart("<p>x</p>") + "\r\n--B2--"
	got, err := Parse(archive(nested), testLimits, nil)
	require.NoError(t, err)
	assert.Len(t, got.Parts, 1)

	limits := testLimits
	limits.MaxDepth = 1
	_, err = Parse(archive(nested), limits, nil)
	assert.ErrorIs(t, err, ErrDepthLimit)

	limits = testLimits
	limits.MaxParts = 1
	_, err = Parse(archive(htmlPart("a"), htmlPart("b")), limits, nil)
	assert.ErrorIs(t, err, ErrPartLimit)

	limits = testLimits
	limits.MaxPartBytes = 4
	_, err = Parse(archive(htmlPart("0123456789")), limits, nil)
	assert.ErrorIs(t, err, ErrByteLimit)

	limits = testLimits
	limits.MaxExpandedBytes = 12
	_, err = Parse(archive(htmlPart("0123456"), htmlPart("0123456")), limits, nil)
	assert.ErrorIs(t, err, ErrExpandedLimit)
}

func TestParseRejectsMalformedArchives(t *testing.T) {
	for name, data := range map[string]string{
		"not mime":           "plain text only",
		"wrong type":         "Content-Type: multipart/mixed; boundary=B1\r\n\r\n--B1\r\n\r\nx\r\n--B1--\r\n",
		"no boundary":        "Content-Type: multipart/related\r\n\r\n",
		"no parts":           "Content-Type: multipart/related; boundary=B1\r\n\r\nnothing\r\n",
		"no html":            "Content-Type: multipart/related; boundary=B1\r\n\r\n--B1\r\nContent-Type: image/png\r\n\r\nx\r\n--B1--\r\n",
		"nested no boundary": "Content-Type: multipart/related; boundary=B1\r\n\r\n--B1\r\nContent-Type: multipart/alternative\r\n\r\nx\r\n--B1--\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(data), testLimits, nil)
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrNotArchive), "%v", err)
		})
	}
}

func TestParseMarksUnknownTransferEncodingUndecodable(t *testing.T) {
	got, err := Parse(archive(htmlPart("<p>ok</p>"), "Content-Type: image/png\r\nContent-Transfer-Encoding: uuencode\r\n\r\nzz"), testLimits, func(string) bool { return true })
	require.NoError(t, err)
	assert.False(t, got.Parts[0].Undecodable)
	assert.True(t, got.Parts[1].Undecodable)
}

func TestMeasureCountsAnyMultipartTree(t *testing.T) {
	data := []byte("Content-Type: multipart/mixed; boundary=M\r\n\r\n--M\r\nContent-Type: text/plain\r\n\r\nhello\r\n--M\r\nContent-Type: application/pdf\r\n\r\n%PDF\r\n--M--\r\n")
	got, err := Measure(data, testLimits)
	require.NoError(t, err)
	assert.Len(t, got.Parts, 2)

	flat, err := Measure([]byte("Subject: x\r\n\r\nbody"), testLimits)
	require.NoError(t, err)
	assert.Empty(t, flat.Parts)

	limits := testLimits
	limits.MaxParts = 1
	_, err = Measure(data, limits)
	assert.ErrorIs(t, err, ErrPartLimit)
}

func TestParseDecodesHTMLCharsetOnceAndLeavesOtherPartsRaw(t *testing.T) {
	utf16Body := base64.StdEncoding.EncodeToString([]byte{'<', 0, 'p', 0, '>', 0, 0xe9, 0, '<', 0, '/', 0, 'p', 0, '>', 0})
	got, err := Parse(archive(
		"Content-Type: text/html; charset=utf-16le\r\nContent-Transfer-Encoding: base64\r\n\r\n"+utf16Body,
		"Content-Type: text/html; charset=iso-8859-1\r\nContent-Transfer-Encoding: 8bit\r\n\r\n<p>caf\xe9</p>",
		"Content-Type: text/plain; charset=iso-8859-1\r\nContent-Transfer-Encoding: 8bit\r\n\r\ncaf\xe9",
	), testLimits, func(string) bool { return true })
	require.NoError(t, err)
	assert.Equal(t, "<p>é</p>", string(got.Parts[0].Body))
	assert.Equal(t, "<p>café</p>", string(got.Parts[1].Body))
	assert.Equal(t, "caf\xe9", string(got.Parts[2].Body), "only HTML parts are converted")
	for _, part := range got.Parts {
		assert.False(t, part.Undecodable)
	}
}

func TestParseMarksHTMLPartsThatAreNotSafeUTF8Undecodable(t *testing.T) {
	for name, part := range map[string]string{
		"unknown charset":     "Content-Type: text/html; charset=x-synthetic-unknown\r\n\r\n<p>ok</p>",
		"invalid, no charset": "Content-Type: text/html\r\nContent-Transfer-Encoding: 8bit\r\n\r\n<p>\xc3\x28</p>",
		"NUL byte":            "Content-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n" + base64.StdEncoding.EncodeToString([]byte("<p>a\x00b</p>")),
		"meta charset only":   "Content-Type: text/html\r\nContent-Transfer-Encoding: 8bit\r\n\r\n<meta charset=\"iso-8859-1\"><p>caf\xe9</p>",
	} {
		t.Run(name, func(t *testing.T) {
			got, err := Parse(archive(htmlPart("<p>root</p>"), part), testLimits, IsHTML)
			require.NoError(t, err)
			assert.False(t, got.Parts[0].Undecodable)
			assert.True(t, got.Parts[1].Undecodable)
			assert.Nil(t, got.Parts[1].Body)
		})
	}
}

func TestParseBoundsTheDecodedTextOfAnHTMLPart(t *testing.T) {
	limits := testLimits
	limits.MaxPartBytes = 8
	// One Windows-1252 byte becomes three UTF-8 bytes.
	body := strings.Repeat("\x80", 6)
	_, err := Parse(archive("Content-Type: text/html; charset=windows-1252\r\nContent-Transfer-Encoding: 8bit\r\n\r\n"+body), limits, IsHTML)
	assert.ErrorIs(t, err, ErrByteLimit)
}

func TestIsHTMLNamesTheHTMLMediaTypes(t *testing.T) {
	assert.True(t, IsHTML("text/html"))
	assert.True(t, IsHTML("application/xhtml+xml"))
	assert.False(t, IsHTML("text/plain"))
}

func TestEveryLimitSentinelWrapsErrLimit(t *testing.T) {
	for _, err := range []error{ErrPartLimit, ErrDepthLimit, ErrByteLimit, ErrExpandedLimit} {
		assert.ErrorIs(t, err, ErrLimit)
	}
	assert.NotErrorIs(t, ErrNotArchive, ErrLimit)
}

func TestParseCountsCharsetExpandedHTMLAgainstTheExpandedBudget(t *testing.T) {
	limits := testLimits
	limits.MaxPartBytes, limits.MaxExpandedBytes = 20, 20
	// Six Windows-1252 euro bytes become 18 UTF-8 bytes in each part.
	part := "Content-Type: text/html; charset=windows-1252\r\nContent-Transfer-Encoding: 8bit\r\n\r\n" + strings.Repeat("\x80", 6)
	_, err := Parse(archive(part, part), limits, IsHTML)
	assert.ErrorIs(t, err, ErrExpandedLimit)

	got, err := Parse(archive(part), limits, IsHTML)
	require.NoError(t, err)
	assert.Equal(t, int64(18), got.ExpandedBytes, "the text a provider reads is what counts")
}

func htmlBody(t *testing.T, part string) Part {
	t.Helper()
	got, err := Parse(archive(htmlPart("<p>root</p>"), part), testLimits, IsHTML)
	require.NoError(t, err)
	return got.Parts[1]
}

func b64Part(label string, body []byte) string {
	return "Content-Type: text/html" + label + "\r\nContent-Transfer-Encoding: base64\r\n\r\n" + base64.StdEncoding.EncodeToString(body)
}

func TestParseLetsAByteOrderMarkOverrideTheDeclaredCharset(t *testing.T) {
	utf16le := []byte{0xff, 0xfe, '<', 0, 'p', 0, '>', 0, 0xe9, 0, '<', 0, '/', 0, 'p', 0, '>', 0}
	utf16be := []byte{0xfe, 0xff, 0, '<', 0, 'p', 0, '>', 0, 0xe9, 0, '<', 0, '/', 0, 'p', 0, '>'}
	for name, test := range map[string]struct {
		part string
		want string
	}{
		"utf-16le bom, no label":        {b64Part("", utf16le), "<p>é</p>"},
		"utf-16be bom, no label":        {b64Part("", utf16be), "<p>é</p>"},
		"utf-16le bom beats a label":    {b64Part("; charset=iso-8859-1", utf16le), "<p>é</p>"},
		"utf-8 bom is stripped":         {b64Part("; charset=utf-8", append([]byte{0xef, 0xbb, 0xbf}, "<p>é</p>"...)), "<p>é</p>"},
		"utf-8 bom beats another label": {b64Part("; charset=iso-8859-1", append([]byte{0xef, 0xbb, 0xbf}, "<p>é</p>"...)), "<p>é</p>"},
	} {
		t.Run(name, func(t *testing.T) {
			part := htmlBody(t, test.part)
			require.False(t, part.Undecodable)
			assert.Equal(t, test.want, string(part.Body))
		})
	}
}

func TestParseRefusesCharsetsThatDecodeToReplacementText(t *testing.T) {
	for name, part := range map[string]string{
		"utf-8 label, invalid bytes": b64Part("; charset=utf-8", []byte("<p>\xc3\x28</p>")),
		"utf-8 label, lone 0xff":     b64Part("; charset=utf-8", []byte("<p>\xff</p>")),
		"iso-2022-kr":                b64Part("; charset=iso-2022-kr", []byte("<p>x</p>")),
		"hz-gb-2312":                 b64Part("; charset=hz-gb-2312", []byte("<p>x</p>")),
		"replacement":                b64Part("; charset=replacement", []byte("<p>x</p>")),
		"odd-length utf-16":          b64Part("; charset=utf-16le", []byte{'<', 0, 'p', 0, '>'}),
		"odd-length utf-16 with bom": b64Part("", []byte{0xff, 0xfe, '<', 0, 'p'}),
	} {
		t.Run(name, func(t *testing.T) {
			part := htmlBody(t, part)
			assert.True(t, part.Undecodable)
			assert.Nil(t, part.Body)
		})
	}
}

func TestParseBoundsAUTF16PartByItsDecodedText(t *testing.T) {
	limits := testLimits
	limits.MaxPartBytes = 20
	// 30 UTF-16 bytes hold 15 ASCII characters, which fit a 20-byte part.
	var body []byte
	for _, r := range "<p>fifteen chars" {
		body = append(body, byte(r), 0)
	}
	got, err := Parse(archive(b64Part("; charset=utf-16le", body[:30])), limits, IsHTML)
	require.NoError(t, err)
	assert.Equal(t, 15, len(got.Parts[0].Body))
	assert.Equal(t, int64(15), got.Parts[0].Size)
}
