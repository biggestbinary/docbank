package mhtmlparse

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLooksLike(t *testing.T) {
	related := "Date: Mon, 01 Jan 2024 00:00:00 +0000\r\nMIME-Version: 1.0\r\nContent-Type: multipart/related;\r\n\tboundary=\"----=_Part_1\"; type=\"text/html\"\r\n\r\n------=_Part_1\r\n"
	for _, test := range []struct {
		name      string
		head      string
		extension bool
		want      bool
	}{
		{"related with folded content type", related, true, true},
		{"related email without a web-archive name", related, false, false},
		{"mime archive type needs no name", "MIME-Version: 1.0\r\nContent-Type: application/x-mimearchive; boundary=b\r\n\r\n", false, true},
		{"mixed email is not an archive", "From: a@example.test\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n", true, false},
		{"plain text", "hello world\n", true, false},
		{"truncated header needs the extension hint", "Date: Mon, 01 Jan 2024 00:00:00 +0000\r\nSubject: " + "x", true, true},
		{"truncated header without hint", "Date: Mon, 01 Jan 2024 00:00:00 +0000\r\nSubject: x", false, false},
		{"complete header without content type", "From: a@example.test\r\nSubject: x\r\n\r\nbody", true, false},
		{"OLE2 magic", "\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1" + "MIME-Version: 1.0\r\n", true, false},
		{"empty", "", true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, LooksLike([]byte(test.head), test.extension))
		})
	}
}
