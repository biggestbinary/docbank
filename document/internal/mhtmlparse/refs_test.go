package mhtmlparse

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func archiveWithPage(t *testing.T, page string) *Archive {
	t.Helper()
	data := []byte("Content-Type: multipart/related; boundary=B1\r\n\r\n--B1\r\nContent-Type: text/html\r\n\r\n" + page +
		"\r\n--B1\r\nContent-Type: image/png\r\nContent-ID: <logo@example.test>\r\n\r\nPNG\r\n--B1\r\nContent-Type: image/png\r\nContent-Location: https://example.test/archived.png\r\n\r\nPNG\r\n--B1--\r\n")
	archive, err := Parse(data, testLimits, func(mediaType string) bool { return mediaType == "text/html" })
	require.NoError(t, err)
	return archive
}

func TestHasExternalReference(t *testing.T) {
	tests := []struct {
		name string
		page string
		want bool
	}{
		{"stylesheet link", `<link rel="stylesheet" href="https://cdn.example.test/site.css">`, true},
		{"import string", `<style>@import "//cdn.example.test/a.css";</style>`, true},
		{"import url", `<style>@import url(https://cdn.example.test/a.css);</style>`, true},
		{"style element url", `<style>.a{background:url('http://example.test/bg.png')}</style>`, true},
		{"style attribute url", `<p style="background:url(https://example.test/bg.png)">x</p>`, true},
		{"live image", `<img src="https://example.test/live.png">`, true},
		{"srcset candidate", `<img srcset="local.png 1x, //example.test/a.png 2x">`, true},
		{"iframe ftp", `<iframe src="ftp://example.test/f"></iframe>`, true},
		{"css escape hides the function name", `<style>p{background:u\72l(https://example.test/a.png)}</style>`, true},
		{"css escape hides the scheme", `<style>p{background:url("htt\70s://example.test/a.png")}</style>`, true},
		{"comment then real url", `<style>/* url(https://example.test/a.png) */p{background:url(https://example.test/b.png)}</style>`, true},

		{"url in a style comment", `<style>/* url(https://example.test/a.png) */p{margin:0}</style>`, false},
		{"import in a style comment", `<style>/* @import "https://example.test/a.css"; */p{margin:0}</style>`, false},
		{"url in a style attribute comment", `<p style="/* url(https://example.test/a.png) */color:red">x</p>`, false},
		{"url in a CSS string", `<style>p::after{content:"url(https://example.test/a.png)"}</style>`, false},
		{"cid reference", `<img src="cid:logo@example.test"><img src="CID:LOGO@example.test">`, false},
		{"cid in CSS", `<p style="background:url(cid:logo@example.test)">x</p>`, false},
		{"archived location", `<img src="https://example.test/archived.png">`, false},
		{"data uri", `<img src="data:image/png;base64,AAAA">`, false},
		{"relative and unresolved", `<img src="missing.png"><img srcset="local.png 1x">`, false},
		{"anchor is navigation", `<a href="https://example.test/nav">navigation</a>`, false},
		{"unterminated CSS string is not external", `<style>p{content:"https://example.test/a.png}</style>`, false},
		{"empty page", ``, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			archive := archiveWithPage(t, "<html><body>"+test.page+"</body></html>")
			root, ok := archive.Root()
			require.True(t, ok)
			assert.Equal(t, test.want, archive.HasExternalReference(root.Body))
		})
	}
}

func TestHasExternalReferenceBuildsLocatorsOnce(t *testing.T) {
	archive := archiveWithPage(t, `<img src="cid:logo@example.test">`)
	assert.Nil(t, archive.known)
	assert.False(t, archive.HasExternalReference([]byte(`<img src="cid:logo@example.test">`)))
	require.NotNil(t, archive.known)
	archive.known["https://example.test/extra.png"] = true
	assert.False(t, archive.HasExternalReference([]byte(`<img src="https://example.test/extra.png">`)),
		"a second page reuses the locator set built for the first")
}
