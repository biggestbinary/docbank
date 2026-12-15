package mhtmlparse

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClassifySeparatesInlineExternalAndUnresolvedReferences(t *testing.T) {
	page := `<html><head><link rel="stylesheet" href="https://cdn.example.test/site.css"><style>@import "//cdn.example.test/a.css"; .a{background:url('http://example.test/bg.png')}</style></head>` +
		`<body style="background:url(cid:logo@example.test)"><img src="cid:logo@example.test"><img src="CID:LOGO@example.test">` +
		`<img src="https://example.test/archived.png"><img src="https://example.test/live.png" srcset="//example.test/a.png 1x, local.png 2x">` +
		`<img src="data:image/png;base64,AAAA"><a href="https://example.test/nav">navigation</a><img src="missing.png"><iframe src="ftp://example.test/f"></iframe></body></html>`
	data := []byte("Content-Type: multipart/related; boundary=B1\r\n\r\n--B1\r\nContent-Type: text/html\r\n\r\n" + page +
		"\r\n--B1\r\nContent-Type: image/png\r\nContent-ID: <logo@example.test>\r\n\r\nPNG\r\n--B1\r\nContent-Type: image/png\r\nContent-Location: https://example.test/archived.png\r\n\r\nPNG\r\n--B1--\r\n")
	archive, err := Parse(data, testLimits, func(mediaType string) bool { return mediaType == "text/html" })
	require.NoError(t, err)
	root, ok := archive.Root()
	require.True(t, ok)

	got := archive.Classify(root.Body)
	// Inline: three cid references, the archived https image, one data URI.
	assert.Equal(t, 5, got.Inline)
	// External: stylesheet link, @import, CSS url, live image, srcset 1x, iframe.
	assert.Equal(t, 6, got.External)
	// Unresolved: srcset local.png and missing.png.
	assert.Equal(t, 2, got.Unresolved)
}
