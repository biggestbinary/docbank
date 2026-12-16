// Package mhtmlparse reads RFC 2557 MHTML web archives in memory under
// explicit part, depth and byte limits. It never touches the network or disk.
package mhtmlparse

import (
	"bytes"
	"mime"
	"strings"
)

// MediaType is the catalog media type of an RFC 2557 web archive.
const MediaType = "multipart/related"

// LooksLike reports whether the leading bytes of a file start an RFC 2557
// web archive. It reads only the top-level header block, so it is a cheap
// hint for MIME selection; format detection still validates the full archive.
// The extension hint must be true only for a web-archive name (.mht, .mhtml or
// a legacy .doc): it separates an archive from a multipart/related email, and
// it admits a header block that the caller cut off before its Content-Type.
func LooksLike(head []byte, extensionHint bool) bool {
	if bytes.HasPrefix(head, []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}) {
		return false
	}
	fields, sawBlank := leadingHeaderFields(head)
	if len(fields) == 0 {
		return false
	}
	if contentType, found := fields["content-type"]; found {
		mediaType, _, err := mime.ParseMediaType(contentType)
		switch {
		case err != nil:
			return false
		case mediaType == "application/x-mimearchive":
			return true
		default:
			// A multipart/related email is not an archive unless the name says so.
			return mediaType == MediaType && extensionHint
		}
	}
	return extensionHint && !sawBlank
}

// leadingHeaderFields unfolds the first value of each header field before the
// first blank line. It stops at the first line that is not a header field.
func leadingHeaderFields(head []byte) (map[string]string, bool) {
	fields := make(map[string]string)
	var name string
	for index, line := range strings.Split(string(head), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			return fields, true
		}
		if line[0] == ' ' || line[0] == '\t' {
			if name == "" || index == 0 {
				return nil, false
			}
			if _, set := fields[name]; set {
				fields[name] += " " + strings.TrimSpace(line)
			}
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 || strings.ContainsAny(line[:colon], " \t") {
			if index == 0 {
				return nil, false
			}
			return fields, false
		}
		name = strings.ToLower(line[:colon])
		if _, seen := fields[name]; !seen {
			fields[name] = strings.TrimSpace(line[colon+1:])
		} else {
			name = ""
		}
	}
	return fields, false
}
