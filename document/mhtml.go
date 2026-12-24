package document

import "go.kenn.io/docbank/document/internal/mhtmlparse"

// MHTMLMediaType is the catalog media type of an RFC 2557 web archive.
const MHTMLMediaType = mhtmlparse.MediaType

// LooksLikeMHTML reports whether the leading bytes of a file start an RFC 2557
// web archive. It reads only the top-level header block, so it is a cheap hint
// for MIME selection; format detection still validates the whole archive. The
// extension hint admits a header block that the caller cut off before its
// Content-Type field. A file with the compound-file magic is never MHTML.
func LooksLikeMHTML(head []byte, extensionHint bool) bool {
	return mhtmlparse.LooksLike(head, extensionHint)
}
