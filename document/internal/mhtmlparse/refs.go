package mhtmlparse

import (
	"bytes"
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

// RefKind classifies one resource reference found in HTML.
type RefKind int

const (
	// RefInline names a part inside the archive, by cid: or Content-Location.
	RefInline RefKind = iota
	// RefExternal names a resource outside the archive that a browser would fetch.
	RefExternal
	// RefUnresolved is a relative or opaque reference that matches no part.
	RefUnresolved
)

// References counts resource references in one HTML document.
type References struct {
	Inline     int
	External   int
	Unresolved int
}

var (
	cssURL    = regexp.MustCompile(`(?i)url\(\s*(?:"([^"]*)"|'([^']*)'|([^)\s]*))\s*\)`)
	cssImport = regexp.MustCompile(`(?i)@import\s+(?:"([^"]*)"|'([^']*)')`)
)

// Classify counts every reference in html that would make a renderer fetch or
// embed a resource: src, srcset, data, poster, background, link and base
// href, SVG href, stylesheet url() and @import. Anchor hrefs are navigation,
// not fetches, and are not counted. Classification never performs I/O.
func (archive *Archive) Classify(source []byte) References {
	known := archive.knownLocators()
	var counts References
	count := func(value string) {
		switch classify(value, known) {
		case RefInline:
			counts.Inline++
		case RefExternal:
			counts.External++
		default:
			counts.Unresolved++
		}
	}
	tokenizer := html.NewTokenizer(bytes.NewReader(source))
	inStyle := false
	for {
		switch tokenizer.Next() {
		case html.ErrorToken:
			return counts
		case html.StartTagToken, html.SelfClosingTagToken:
			token := tokenizer.Token()
			inStyle = token.Data == "style"
			for _, attr := range token.Attr {
				key := strings.ToLower(attr.Key)
				switch {
				case key == "style":
					for _, ref := range cssReferences(attr.Val) {
						count(ref)
					}
				case key == "srcset":
					for _, candidate := range strings.Split(attr.Val, ",") {
						if fields := strings.Fields(candidate); len(fields) > 0 {
							count(fields[0])
						}
					}
				case isResourceAttribute(token.Data, key):
					if strings.TrimSpace(attr.Val) != "" {
						count(attr.Val)
					}
				}
			}
		case html.EndTagToken:
			inStyle = false
		case html.TextToken:
			if inStyle {
				for _, ref := range cssReferences(string(tokenizer.Text())) {
					count(ref)
				}
			}
		}
	}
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

func cssReferences(css string) []string {
	var refs []string
	for _, match := range cssURL.FindAllStringSubmatch(css, -1) {
		refs = append(refs, firstNonEmpty(match[1:]...))
	}
	for _, match := range cssImport.FindAllStringSubmatch(css, -1) {
		refs = append(refs, firstNonEmpty(match[1:]...))
	}
	return refs
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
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

func classify(reference string, known map[string]bool) RefKind {
	reference = strings.TrimSpace(reference)
	if strings.HasPrefix(strings.ToLower(reference), "cid:") {
		if known["cid:"+strings.ToLower(reference[len("cid:"):])] {
			return RefInline
		}
		return RefUnresolved
	}
	if known[reference] {
		return RefInline
	}
	parsed, err := url.Parse(reference)
	if err != nil {
		return RefUnresolved
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https", "ftp", "ftps", "file", "ws", "wss":
		return RefExternal
	case "":
		if strings.HasPrefix(reference, "//") || parsed.Host != "" {
			return RefExternal
		}
	case "data":
		return RefInline
	default:
		return RefExternal
	}
	return RefUnresolved
}
