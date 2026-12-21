package mhtmlparse

import (
	"bytes"
	"net/url"
	"slices"
	"strings"

	"golang.org/x/net/html"

	"go.kenn.io/docbank/document/internal/cssrefs"
)

// HasExternalReference reports whether source names a resource outside the
// archive that a renderer would fetch: src, srcset, data, poster, background,
// link and base href, SVG href, stylesheet url() and @import. Anchor hrefs are
// navigation, not fetches. A reference to a part of this archive (cid: or a
// Content-Location), a data: URI, and a relative or opaque value are not
// external. It returns at the first external reference and never performs I/O.
//
// CSS comes from <style> elements and style attributes and is read with a
// lexer, so url() inside a comment is ignored and an escape such as u\rl( is
// seen. CSS the lexer rejects (an unterminated string, an invalid URL) cannot
// be proven free of an external reference, so it counts as one (fail closed).
func (archive *Archive) HasExternalReference(source []byte) bool {
	if archive.known == nil {
		archive.known = archive.knownLocators()
	}
	tokenizer := html.NewTokenizer(bytes.NewReader(source))
	inStyle := false
	for {
		switch tokenizer.Next() {
		case html.ErrorToken:
			return false
		case html.StartTagToken, html.SelfClosingTagToken:
			token := tokenizer.Token()
			inStyle = token.Data == "style"
			if archive.tokenHasExternalReference(token) {
				return true
			}
		case html.EndTagToken:
			inStyle = false
		case html.TextToken:
			if inStyle && archive.cssHasExternalReference(string(tokenizer.Text())) {
				return true
			}
		case html.CommentToken, html.DoctypeToken:
			// Neither names a resource.
		}
	}
}

func (archive *Archive) tokenHasExternalReference(token html.Token) bool {
	for _, attr := range token.Attr {
		key := strings.ToLower(attr.Key)
		switch {
		case key == "style" && archive.cssHasExternalReference(attr.Val):
			return true
		case key == "srcset" && archive.srcsetHasExternalReference(attr.Val):
			return true
		case isResourceAttribute(token.Data, key) && archive.isExternal(attr.Val):
			return true
		}
	}
	return false
}

func (archive *Archive) srcsetHasExternalReference(srcset string) bool {
	for candidate := range strings.SplitSeq(srcset, ",") {
		if fields := strings.Fields(candidate); len(fields) > 0 && archive.isExternal(fields[0]) {
			return true
		}
	}
	return false
}

// cssHasExternalReference reports whether css names an external resource. CSS
// that does not lex cannot be proven free of one, so it counts as external and
// the rendition keeps its external_references_blocked warning (fail closed).
func (archive *Archive) cssHasExternalReference(css string) bool {
	refs, err := cssrefs.References([]byte(css))
	return err != nil || slices.ContainsFunc(refs, archive.isExternal)
}

func isResourceAttribute(element, attribute string) bool {
	switch attribute {
	case "src", "data", "poster", "background", "longdesc", "manifest", "codebase":
		return true
	case "href", "xlink:href":
		return element == "link" || element == "image" || element == "use" || element == "base"
	}
	return false
}

// knownLocators lists the identifiers that name parts of this archive.
func (archive *Archive) knownLocators() map[string]bool {
	known := make(map[string]bool)
	for _, part := range archive.Parts {
		if part.ContentID != "" {
			known["cid:"+strings.ToLower(part.ContentID)] = true
		}
		if part.ContentLocation != "" {
			known[part.ContentLocation] = true
		}
	}
	return known
}

// isExternal reports whether reference leaves the archive: it names a host or
// a scheme that dereferences, and no part of the archive carries that locator.
func (archive *Archive) isExternal(reference string) bool {
	reference = strings.TrimSpace(reference)
	if reference == "" || strings.HasPrefix(strings.ToLower(reference), "cid:") || archive.known[reference] {
		return false
	}
	parsed, err := url.Parse(reference)
	if err != nil {
		return false
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https", "ftp", "ftps", "file", "ws", "wss":
		return true
	case "":
		return strings.HasPrefix(reference, "//") || parsed.Host != ""
	case "data":
		return false
	}
	return true
}
