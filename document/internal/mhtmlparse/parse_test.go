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
