package formatdetect

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const syntheticMHTMLHeader = "From: <Saved by Synthetic Exporter>\r\nSubject: Synthetic page\r\nDate: Mon, 01 Jan 2024 00:00:00 +0000\r\nMIME-Version: 1.0\r\nContent-Type: multipart/related;\r\n\ttype=\"text/html\";\r\n\tboundary=\"----=_Part_0_1\"\r\n\r\n"

func syntheticMHTML(extra string) []byte {
	return []byte(syntheticMHTMLHeader +
		"------=_Part_0_1\r\nContent-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\nContent-Location: https://example.test/page\r\n\r\n<html><body><p>synthetic body</p></body></html>\r\n" +
		extra + "------=_Part_0_1--\r\n")
}

func TestDetectFormatRecognizesMHTMLByContent(t *testing.T) {
	mhtml := syntheticMHTML("")
	for _, test := range []struct {
		name      string
		content   []byte
		mediaType string
		wantID    string
		wantErr   string
	}{
		{name: "multipart related archive", content: mhtml, mediaType: "multipart/related", wantID: "mhtml"},
		{name: "x-mimearchive header", content: bytes.Replace(mhtml, []byte("multipart/related"), []byte("application/x-mimearchive"), 1), mediaType: "multipart/related", wantID: "mhtml"},
		{name: "not msword", content: mhtml, mediaType: "application/msword", wantErr: "no supported signature"},
		{name: "plain text is not an archive", content: []byte("hello\n"), mediaType: "multipart/related", wantErr: "invalid"},
	} {
		t.Run(test.name, func(t *testing.T) {
			format, err := DetectFormat(bytes.NewReader(test.content), int64(len(test.content)), test.mediaType)
			if test.wantErr != "" {
				require.ErrorContains(t, err, test.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.wantID, format.ID)
		})
	}
}

func TestDetectFormatRejectsMalformedMHTML(t *testing.T) {
	for name, content := range map[string]string{
		"missing boundary parameter": strings.Replace(syntheticMHTMLHeader, "boundary=\"----=_Part_0_1\"", "charset=utf-8", 1) + "------=_Part_0_1\r\nContent-Type: text/html\r\n\r\n<p>x</p>\r\n",
		"boundary never appears":     syntheticMHTMLHeader + "no delimiter here but Content-Type: text/html\r\n",
		"no html part":               syntheticMHTMLHeader + "------=_Part_0_1\r\nContent-Type: image/png\r\nContent-Transfer-Encoding: base64\r\n\r\niVBORw0K\r\n------=_Part_0_1--\r\n",
		"header only":                strings.TrimRight(syntheticMHTMLHeader, "\r\n"),
		"truncated before type":      "Date: Mon, 01 Jan 2024 00:00:00 +0000\r\nSubject: x",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := DetectFormat(strings.NewReader(content), int64(len(content)), "multipart/related")
			require.Error(t, err)
		})
	}
}

func TestDetectFormatAcceptsBinaryTransferParts(t *testing.T) {
	content := syntheticMHTML("------=_Part_0_1\r\nContent-Type: application/octet-stream\r\nContent-Transfer-Encoding: binary\r\n\r\n\x00\xff\xfe raw\r\n")
	format, err := DetectFormat(bytes.NewReader(content), int64(len(content)), "multipart/related")
	require.NoError(t, err)
	assert.Equal(t, "mhtml", format.ID)
}
