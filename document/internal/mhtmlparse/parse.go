package mhtmlparse

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/textproto"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html/charset"
	"golang.org/x/text/transform"
)

// Parse failures. Callers classify them with errors.Is.
var (
	// ErrNotArchive means the bytes are not a well-formed RFC 2557 archive with
	// an HTML body.
	ErrNotArchive = errors.New("not an MHTML archive")
	// ErrLimit means the archive exceeds a part, depth or byte bound. Each
	// specific limit below wraps it, so a caller that does not care which bound
	// tripped tests only this one.
	ErrLimit = errors.New("MHTML archive exceeds a bound")
	// ErrPartLimit means the archive has more MIME parts than allowed.
	ErrPartLimit = fmt.Errorf("%w: more parts than allowed", ErrLimit)
	// ErrDepthLimit means multipart containers nest deeper than allowed.
	ErrDepthLimit = fmt.Errorf("%w: containers nest deeper than allowed", ErrLimit)
	// ErrByteLimit means one decoded part exceeds its byte limit.
	ErrByteLimit = fmt.Errorf("%w: a part exceeds its decoded byte limit", ErrLimit)
	// ErrExpandedLimit means the decoded parts together exceed their byte limit.
	ErrExpandedLimit = fmt.Errorf("%w: the parts exceed their expanded byte limit", ErrLimit)
)

// Limits bound one parse. Every field must be positive.
type Limits struct {
	MaxParts         int
	MaxDepth         int
	MaxPartBytes     int64
	MaxExpandedBytes int64
}

// Part is one leaf of the MIME tree, in document order.
type Part struct {
	Index           int
	MediaType       string
	Params          map[string]string
	ContentID       string
	ContentLocation string
	// Size counts decoded bytes, including those not kept in Body.
	Size int64
	// Body holds the decoded bytes of a part that the keep callback selected.
	// For an HTML part those bytes are text: its declared character set is
	// applied once and the result is valid UTF-8 without NUL bytes.
	Body []byte
	// Undecodable marks a part whose transfer encoding is unknown or malformed.
	// A kept HTML part is also undecodable when its declared character set is
	// unknown or its text is not safe UTF-8.
	Undecodable bool
}

// Archive is a parsed MHTML file.
type Archive struct {
	// Start is the declared root Content-ID, when present.
	Start         string
	Parts         []Part
	ExpandedBytes int64
	MaxPartBytes  int64

	// known caches the part locators for HasExternalReference.
	known map[string]bool
}

// Root returns the HTML body part: the part named by the start parameter,
// else the first part, else the first HTML part.
func (archive *Archive) Root() (*Part, bool) {
	if archive.Start != "" {
		for index := range archive.Parts {
			if archive.Parts[index].ContentID == archive.Start && IsHTML(archive.Parts[index].MediaType) {
				return &archive.Parts[index], true
			}
		}
	}
	for index := range archive.Parts {
		if IsHTML(archive.Parts[index].MediaType) {
			return &archive.Parts[index], true
		}
	}
	return nil, false
}

// IsHTML reports whether mediaType is one of the media types the archive reader
// treats as an HTML page.
func IsHTML(mediaType string) bool {
	return mediaType == "text/html" || mediaType == "application/xhtml+xml"
}

// Parse reads an RFC 2557 archive from memory. It keeps decoded bytes only
// for parts that keep reports true for, and it fails closed on any limit.
// It performs no I/O beyond the supplied bytes.
func Parse(data []byte, limits Limits, keep func(mediaType string) bool) (*Archive, error) {
	if err := validLimits(limits); err != nil {
		return nil, err
	}
	reader := textproto.NewReader(bufio.NewReader(bytes.NewReader(data)))
	header, err := reader.ReadMIMEHeader()
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: header: %w", ErrNotArchive, err)
	}
	mediaType, params, err := mime.ParseMediaType(header.Get("Content-Type"))
	if err != nil || (mediaType != MediaType && mediaType != "application/x-mimearchive") || params["boundary"] == "" {
		return nil, fmt.Errorf("%w: top-level content type", ErrNotArchive)
	}
	archive := &Archive{Start: TrimContentID(params["start"])}
	walker := walker{archive: archive, limits: limits, keep: keep}
	if err := walker.multipart(reader.R, params["boundary"], header.Get("Content-Transfer-Encoding"), 1); err != nil {
		return nil, err
	}
	if _, found := archive.Root(); !found {
		return nil, fmt.Errorf("%w: no HTML part", ErrNotArchive)
	}
	return archive, nil
}

func validLimits(limits Limits) error {
	if limits.MaxParts < 1 || limits.MaxDepth < 1 || limits.MaxPartBytes < 1 || limits.MaxExpandedBytes < 1 {
		return errors.New("MHTML limits must be positive")
	}
	return nil
}

type walker struct {
	archive *Archive
	limits  Limits
	keep    func(string) bool
}

func (w *walker) multipart(body io.Reader, boundary, transfer string, depth int) error {
	if depth > w.limits.MaxDepth {
		return ErrDepthLimit
	}
	decoded, err := transferReader(body, transfer)
	if err != nil {
		return fmt.Errorf("%w: container encoding", ErrNotArchive)
	}
	parts := multipart.NewReader(decoded, boundary)
	seen := 0
	for {
		part, err := parts.NextRawPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("%w: %w", ErrNotArchive, err)
		}
		seen++
		if err := w.part(part, depth); err != nil {
			return err
		}
	}
	if seen == 0 {
		return fmt.Errorf("%w: no parts", ErrNotArchive)
	}
	return nil
}

func (w *walker) part(part *multipart.Part, depth int) error {
	mediaType, params, err := mime.ParseMediaType(part.Header.Get("Content-Type"))
	if err != nil {
		mediaType, params = "text/plain", map[string]string{}
	}
	if strings.HasPrefix(mediaType, "multipart/") {
		if params["boundary"] == "" {
			return fmt.Errorf("%w: nested multipart without boundary", ErrNotArchive)
		}
		return w.multipart(part, params["boundary"], part.Header.Get("Content-Transfer-Encoding"), depth+1)
	}
	if len(w.archive.Parts) >= w.limits.MaxParts {
		return ErrPartLimit
	}
	leaf := Part{
		Index: len(w.archive.Parts), MediaType: mediaType, Params: params,
		ContentID:       TrimContentID(part.Header.Get("Content-Id")),
		ContentLocation: strings.TrimSpace(part.Header.Get("Content-Location")),
	}
	decoded, err := transferReader(part, part.Header.Get("Content-Transfer-Encoding"))
	if err != nil {
		leaf.Undecodable = true
		// The bytes are discarded, not kept or charged: the source size limit
		// already bounds this work.
		_, _ = io.Copy(io.Discard, part)
		w.archive.Parts = append(w.archive.Parts, leaf)
		return nil //nolint:nilerr // an undecodable part is recorded as such and does not fail the archive
	}
	if err := w.readLeafBody(part, decoded, &leaf); err != nil {
		return err
	}
	w.archive.ExpandedBytes += leaf.Size
	w.archive.MaxPartBytes = max(w.archive.MaxPartBytes, leaf.Size)
	w.archive.Parts = append(w.archive.Parts, leaf)
	return nil
}

// readLeafBody streams one leaf part within the archive byte budgets and marks
// malformed leaf encodings or invalid HTML UTF-8 as undecodable.
func (w *walker) readLeafBody(part *multipart.Part, decoded io.Reader, leaf *Part) error {
	limit := min(w.limits.MaxPartBytes, w.limits.MaxExpandedBytes-w.archive.ExpandedBytes)
	keepBody := w.keep != nil && w.keep(leaf.MediaType)
	var buffer bytes.Buffer
	sink := io.Discard
	if keepBody {
		sink = &buffer
	}
	var oddUTF16 func() bool
	if keepBody && IsHTML(leaf.MediaType) {
		var err error
		if decoded, oddUTF16, err = htmlReader(decoded, leaf.Params["charset"]); err != nil {
			leaf.Undecodable = true
			decoded = strings.NewReader("")
		}
	}
	written, copyErr := io.Copy(sink, io.LimitReader(decoded, limit+1))
	if written > limit {
		if written > w.limits.MaxPartBytes {
			return ErrByteLimit
		}
		return ErrExpandedLimit
	}
	if copyErr != nil {
		leaf.Undecodable = true
	}
	if err := drain(part); err != nil {
		return fmt.Errorf("%w: %w", ErrNotArchive, err)
	}
	if keepBody && IsHTML(leaf.MediaType) && !leaf.Undecodable && !validHTMLUTF8(buffer.Bytes(), oddUTF16) {
		leaf.Undecodable = true
	}
	leaf.Size = written
	if keepBody && !leaf.Undecodable {
		leaf.Body = buffer.Bytes()
	}
	return nil
}

func validHTMLUTF8(body []byte, oddUTF16 func() bool) bool {
	return utf8.Valid(body) && bytes.IndexByte(body, 0) < 0 && !oddUTF16()
}

// htmlReader converts an HTML part to UTF-8 as a browser would: a byte order
// mark wins, then the declared Content-Type charset, else UTF-8. A <meta
// charset> in the page is ignored, so inspection and rendering read the same
// text. It fails for an unknown label or one that decodes to U+FFFD only, such
// as iso-2022-kr. UTF-8 passes through unchanged so that invalid bytes stay
// visible to the caller's utf8.Valid check; the returned func reports a UTF-16
// stream that ended mid-unit.
func htmlReader(body io.Reader, label string) (io.Reader, func() bool, error) {
	buffered := bufio.NewReader(body)
	label = stripCharsetBOM(buffered, label)
	notOdd := func() bool { return false }
	if label == "" {
		return buffered, notOdd, nil
	}
	encoding, name := charset.Lookup(label)
	if encoding == nil || name == "replacement" {
		return nil, notOdd, errors.New("unsupported character set " + strconv.Quote(label))
	}
	if name == "utf-8" {
		return buffered, notOdd, nil
	}
	counted := &countingReader{reader: buffered}
	odd := func() bool { return (name == "utf-16le" || name == "utf-16be") && counted.n%2 == 1 }
	return transform.NewReader(counted, encoding.NewDecoder()), odd, nil
}

func stripCharsetBOM(buffered *bufio.Reader, fallback string) string {
	head, _ := buffered.Peek(3)
	for _, bom := range []struct {
		prefix, label string
	}{{"\xef\xbb\xbf", "utf-8"}, {"\xfe\xff", "utf-16be"}, {"\xff\xfe", "utf-16le"}} {
		if bytes.HasPrefix(head, []byte(bom.prefix)) {
			_, _ = buffered.Discard(len(bom.prefix))
			return bom.label
		}
	}
	return fallback
}

type countingReader struct {
	reader io.Reader
	n      int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.reader.Read(p)
	c.n += int64(n)
	return n, err
}

func drain(reader io.Reader) error {
	_, err := io.Copy(io.Discard, reader)
	return err
}

// TrimContentID strips surrounding ASCII whitespace and angle brackets from a
// MIME Content-Id or multipart/related start parameter.
func TrimContentID(value string) string {
	return strings.TrimSpace(strings.Trim(strings.TrimSpace(value), "<>"))
}

// NewBase64Reader decodes a MIME base64 stream after stripping folded ASCII
// whitespace so space-folded or unpadded mail bodies still decode.
func NewBase64Reader(body io.Reader) io.Reader {
	return base64.NewDecoder(base64.StdEncoding, &lineStripper{reader: body})
}

func transferReader(body io.Reader, encoding string) (io.Reader, error) {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "", "7bit", "8bit", "binary":
		return body, nil
	case "base64":
		return NewBase64Reader(body), nil
	case "quoted-printable":
		return quotedprintable.NewReader(body), nil
	default:
		return nil, errors.New("unsupported transfer encoding " + strconv.Quote(encoding))
	}
}

// lineStripper removes the whitespace that base64 mail bodies carry, so a
// padding-free or space-folded body still decodes.
type lineStripper struct{ reader io.Reader }

func (s *lineStripper) Read(p []byte) (int, error) {
	for {
		n, err := s.reader.Read(p)
		out := p[:0]
		for _, b := range p[:n] {
			if b != ' ' && b != '\t' && b != '\r' && b != '\n' {
				out = append(out, b)
			}
		}
		if len(out) > 0 || err != nil || len(p) == 0 {
			return len(out), err
		}
	}
}

// Measure walks the multipart tree of any MIME message under the same limits
// as Parse and keeps no bodies. A message without a multipart top level has
// no parts to measure.
func Measure(data []byte, limits Limits) (*Archive, error) {
	if err := validLimits(limits); err != nil {
		return nil, err
	}
	reader := textproto.NewReader(bufio.NewReader(bytes.NewReader(data)))
	header, err := reader.ReadMIMEHeader()
	if err != nil && !errors.Is(err, io.EOF) {
		return &Archive{}, nil
	}
	mediaType, params, err := mime.ParseMediaType(header.Get("Content-Type"))
	if err != nil || !strings.HasPrefix(mediaType, "multipart/") || params["boundary"] == "" {
		return &Archive{}, nil //nolint:nilerr // a header that is not a multipart archive measures as empty
	}
	archive := &Archive{}
	walker := walker{archive: archive, limits: limits}
	if err := walker.multipart(reader.R, params["boundary"], header.Get("Content-Transfer-Encoding"), 1); err != nil && !errors.Is(err, ErrNotArchive) {
		return nil, err
	}
	return archive, nil
}
