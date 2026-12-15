//go:build docbank_eval

package mhtmleval

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"
)

// sample is one synthetic input with the ground truth the eval scores against.
type sample struct {
	Name string
	Data []byte
	// Kind is decided from the bytes alone: "ole2" starts with the compound-file
	// magic, "mime" starts with a MIME header, "other" is neither.
	Kind string
	// Archive marks inputs that are well-formed RFC 2557 archives with HTML.
	Archive bool
	// Sentinel is the visible word the extractor must keep.
	Sentinel string
	// External and Inline count the resource references the HTML contains that
	// a renderer would fetch (External) or resolve inside the archive (Inline).
	// An external reference in a CSS comment is not a reference.
	External, Inline int
	// ExternalURLs must never appear in extracted text.
	ExternalURLs []string
}

var ole2Magic = []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}

func kindOf(data []byte) string {
	switch {
	case bytes.HasPrefix(data, ole2Magic):
		return "ole2"
	case bytes.HasPrefix(data, []byte("MIME-Version:")) || bytes.HasPrefix(data, []byte("From:")) ||
		bytes.HasPrefix(data, []byte("Date:")) || bytes.HasPrefix(data, []byte("Content-Type:")):
		return "mime"
	default:
		return "other"
	}
}

// page returns synthetic HTML with the given counts of external and inline
// references, plus the URLs the external references use.
func page(word string, external, inline int) (string, []string) {
	var body strings.Builder
	var urls []string
	body.WriteString("<html><head><title>hidden-title</title><script>var hiddenScript=1;</script><style>p{margin:0}</style></head><body>")
	fmt.Fprintf(&body, "<h1>%s heading</h1><p>%s paragraph text.</p>", word, word)
	for i := range external {
		url := fmt.Sprintf("https://assets%d.example.test/r%d", i, i)
		urls = append(urls, url)
		switch i % 4 {
		case 0:
			fmt.Fprintf(&body, `<img src="%s.png">`, url)
		case 1:
			fmt.Fprintf(&body, `<link rel="stylesheet" href="%s.css">`, url)
		case 2:
			fmt.Fprintf(&body, `<p style="background:url(%s.gif)">styled</p>`, url)
		default:
			fmt.Fprintf(&body, `<img srcset="%s.png 1x" alt="alt%d">`, url, i)
		}
	}
	for i := range inline {
		fmt.Fprintf(&body, `<img src="cid:img%d@example.test" alt="inline%d">`, i, i)
	}
	body.WriteString("</body></html>")
	return body.String(), urls
}

func qp(text string) string {
	var out strings.Builder
	for _, b := range []byte(text) {
		if b == '=' || b > 126 {
			fmt.Fprintf(&out, "=%02X", b)
		} else {
			out.WriteByte(b)
		}
	}
	return out.String()
}

func imagePart(index int) string {
	payload := base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf("SYNTHETICPNG%d", index)))
	return fmt.Sprintf("Content-Type: image/png\r\nContent-Transfer-Encoding: base64\r\nContent-ID: <img%d@example.test>\r\n\r\n%s", index, payload)
}

type archiveOptions struct {
	word             string
	external, inline int
	charsetLatin1    bool
	quotedPrintable  bool
	nested           bool
	confluenceHeader bool
	extraParts       int
	// html replaces the generated page. The caller states its reference counts.
	html string
}

// cssPage wraps style text and body markup in a page that keeps a visible word.
func cssPage(word, style, body string) string {
	return fmt.Sprintf("<html><head><style>%s</style></head><body><h1>%s heading</h1>%s</body></html>", style, word, body)
}

func buildArchive(options archiveOptions) sample {
	html, urls := page(options.word, options.external, options.inline)
	if options.html != "" {
		html, urls = options.html, nil
	}
	contentType := "text/html; charset=utf-8"
	transfer := "8bit"
	body := html
	switch {
	case options.charsetLatin1:
		contentType = "text/html; charset=iso-8859-1"
		body = strings.NewReplacer("heading", "caf\xe9 heading").Replace(html)
	case options.quotedPrintable:
		transfer = "quoted-printable"
		body = qp(html)
	}
	parts := []string{fmt.Sprintf("Content-Type: %s\r\nContent-Transfer-Encoding: %s\r\nContent-Location: https://wiki.example.test/page\r\n\r\n%s", contentType, transfer, body)}
	for i := range options.inline {
		parts = append(parts, imagePart(i))
	}
	for i := range options.extraParts {
		parts = append(parts, fmt.Sprintf("Content-Type: text/css\r\nContent-Location: https://wiki.example.test/s%d.css\r\n\r\np{color:red}", i))
	}
	header := "MIME-Version: 1.0\r\nContent-Type: multipart/related; type=\"text/html\"; boundary=\"----=_Part_9_1\"\r\n\r\n"
	if options.confluenceHeader {
		header = "Date: Mon, 01 Jan 2024 00:00:00 +0000\r\nSubject: Synthetic export\r\n" + header
	}
	var out strings.Builder
	out.WriteString(header)
	if options.nested {
		out.WriteString("------=_Part_9_1\r\nContent-Type: multipart/alternative; boundary=\"----=_Alt_1\"\r\n\r\n")
		out.WriteString("------=_Alt_1\r\n" + parts[0] + "\r\n------=_Alt_1--\r\n")
		for _, part := range parts[1:] {
			out.WriteString("------=_Part_9_1\r\n" + part + "\r\n")
		}
	} else {
		for _, part := range parts {
			out.WriteString("------=_Part_9_1\r\n" + part + "\r\n")
		}
	}
	out.WriteString("------=_Part_9_1--\r\n")
	data := []byte(out.String())
	return sample{Data: data, Kind: kindOf(data), Archive: true, Sentinel: options.word,
		External: options.external, Inline: options.inline, ExternalURLs: urls}
}

func oleDocument(size int) []byte {
	return append(append([]byte{}, ole2Magic...), make([]byte, size)...)
}

// corpus builds the same inputs on every run. Words are made-up pseudo-words.
func corpus() []sample {
	var samples []sample
	add := func(name string, s sample) {
		s.Name = name
		samples = append(samples, s)
	}
	words := []string{"zorvik", "plenth", "quomar", "drevil", "sanbro", "tulgex", "wimbar", "yarnop"}
	variants := []archiveOptions{
		{external: 0, inline: 0},
		{external: 3, inline: 1},
		{external: 5, inline: 2, quotedPrintable: true},
		{external: 2, inline: 0, charsetLatin1: true},
		{external: 4, inline: 3, nested: true},
		{external: 1, inline: 1, extraParts: 6},
		{external: 8, inline: 0, confluenceHeader: true},
		{external: 2, inline: 2, confluenceHeader: true, quotedPrintable: true},
	}
	for index, variant := range variants {
		variant.word = words[index]
		for _, extension := range []string{".mhtml", ".mht", ".doc"} {
			if extension == ".doc" && !variant.confluenceHeader && index%2 == 1 {
				continue
			}
			add(fmt.Sprintf("archive-%d%s", index, extension), buildArchive(variant))
		}
	}
	// Confluence-style .doc exports always carry a leading Date header.
	for index := range 3 {
		variant := archiveOptions{word: words[index], external: 2 + index, inline: index, confluenceHeader: true}
		add(fmt.Sprintf("export-%d.doc", index), buildArchive(variant))
	}

	// CSS reference cases. Only a reference that is code counts: url() and
	// @import inside a CSS comment name nothing, and a CSS escape cannot hide a
	// real reference. External counts what a renderer would fetch.
	const asset = "https://assets.example.test/a"
	cssCases := []struct {
		name            string
		style, body     string
		external, inlin int
	}{
		{name: "css-comment-url", style: "/* url(" + asset + ".png) */p{margin:0}"},
		{name: "css-comment-import", style: `/* @import "` + asset + `.css"; */p{margin:0}`},
		{name: "css-attr-comment", body: `<p style="/* url(` + asset + `.png) */color:red">styled</p>`},
		{name: "css-escape-url", style: `p{background:u\rl(` + asset + `.png)}`, external: 1},
		{name: "css-escape-hex", style: `p{background:url("htt\70s://assets.example.test/b.png")}`, external: 1},
		{name: "css-real-url", style: "p{background:url(" + asset + ".png)}", external: 1},
		{name: "css-real-import", style: `@import "` + asset + `.css";p{margin:0}`, external: 1},
		{name: "css-real-import-url", style: `@import url(` + asset + `.css);p{margin:0}`, external: 1},
		{name: "css-real-attr", body: `<p style="background:url(` + asset + `.png)">styled</p>`, external: 1},
		{name: "css-comment-and-real", style: "/* url(" + asset + ".png) */p{background:url(" + asset + ".gif)}", external: 1},
		{name: "css-cid", style: "p{background:url(cid:img0@example.test)}", inlin: 1},
	}
	for index, c := range cssCases {
		word := fmt.Sprintf("cssword%c", rune('a'+index))
		variant := archiveOptions{word: word, inline: c.inlin, html: cssPage(word, c.style, c.body)}
		built := buildArchive(variant)
		built.External = c.external
		add(c.name+".mhtml", built)
	}

	// True compound-file Word documents must keep their Word identity.
	for index, size := range []int{512, 4096} {
		data := oleDocument(size)
		add(fmt.Sprintf("word-%d.doc", index), sample{Data: data, Kind: kindOf(data)})
	}

	// Negative inputs: none may be admitted as a web archive.
	mail := []byte("From: a@example.test\r\nDate: Mon, 01 Jan 2024 00:00:00 +0000\r\nContent-Type: multipart/mixed; boundary=\"M\"\r\n\r\n--M\r\nContent-Type: text/plain\r\n\r\nplain mail body\r\n--M--\r\n")
	add("mail-as-mht.mht", sample{Data: mail, Kind: kindOf(mail)})
	noHTML := []byte("MIME-Version: 1.0\r\nContent-Type: multipart/related; boundary=\"B\"\r\n\r\n--B\r\nContent-Type: image/png\r\n\r\nx\r\n--B--\r\n")
	add("no-html.mht", sample{Data: noHTML, Kind: kindOf(noHTML)})
	truncated := buildArchive(archiveOptions{word: "truncword", external: 1})
	cut := truncated.Data[:len(truncated.Data)/3]
	add("truncated.mhtml", sample{Data: cut, Kind: kindOf(cut)})
	headerOnly := []byte("MIME-Version: 1.0\r\nContent-Type: multipart/related; boundary=\"B\"\r\n\r\n")
	add("header-only.mht", sample{Data: headerOnly, Kind: kindOf(headerOnly)})
	garbage := bytes.Repeat([]byte{0x00, 0xff, 0x13, 0x7f}, 256)
	add("garbage.doc", sample{Data: garbage, Kind: kindOf(garbage)})
	return samples
}
