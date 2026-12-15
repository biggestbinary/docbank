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
)

// Parse failures. Callers classify them with errors.Is.
var (
	// ErrNotArchive means the bytes are not a well-formed RFC 2557 archive with
	// an HTML body.
	ErrNotArchive = errors.New("not an MHTML archive")
	// ErrPartLimit means the archive has more MIME parts than allowed.
	ErrPartLimit = errors.New("MHTML archive exceeds its part limit")
	// ErrDepthLimit means multipart containers nest deeper than allowed.
	ErrDepthLimit = errors.New("MHTML archive exceeds its nesting limit")
	// ErrByteLimit means one decoded part exceeds its byte limit.
	ErrByteLimit = errors.New("MHTML part exceeds its decoded byte limit")
	// ErrExpandedLimit means the decoded parts together exceed their byte limit.
	ErrExpandedLimit = errors.New("MHTML archive exceeds its expanded byte limit")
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
	Body []byte
	// Undecodable marks a part whose transfer encoding is unknown or malformed.
	Undecodable bool
}

// Archive is a parsed MHTML file.
type Archive struct {
	Header textproto.MIMEHeader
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
			if archive.Parts[index].ContentID == archive.Start && isHTML(archive.Parts[index].MediaType) {
				return &archive.Parts[index], true
			}
		}
	}
	if len(archive.Parts) > 0 && isHTML(archive.Parts[0].MediaType) {
		return &archive.Parts[0], true
	}
	for index := range archive.Parts {
		if isHTML(archive.Parts[index].MediaType) {
			return &archive.Parts[index], true
		}
	}
	return nil, false
}

func isHTML(mediaType string) bool {
	return mediaType == "text/html" || mediaType == "application/xhtml+xml"
}

// Parse reads an RFC 2557 archive from memory. It keeps decoded bytes only
// for parts that keep reports true for, and it fails closed on any limit.
// It performs no I/O beyond the supplied bytes.
func Parse(data []byte, limits Limits, keep func(mediaType string) bool) (*Archive, error) {
	if limits.MaxParts < 1 || limits.MaxDepth < 1 || limits.MaxPartBytes < 1 || limits.MaxExpandedBytes < 1 {
		return nil, errors.New("MHTML limits must be positive")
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
	archive := &Archive{Header: header, Start: strings.Trim(strings.TrimSpace(params["start"]), "<>")}
	walker := walker{archive: archive, limits: limits, keep: keep}
	if err := walker.multipart(reader.R, params["boundary"], header.Get("Content-Transfer-Encoding"), 1); err != nil {
		return nil, err
	}
	if _, found := archive.Root(); !found {
		return nil, fmt.Errorf("%w: no HTML part", ErrNotArchive)
	}
	return archive, nil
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
		ContentID:       strings.Trim(strings.TrimSpace(part.Header.Get("Content-Id")), "<>"),
		ContentLocation: strings.TrimSpace(part.Header.Get("Content-Location")),
	}
	decoded, err := transferReader(part, part.Header.Get("Content-Transfer-Encoding"))
	if err != nil {
		leaf.Undecodable = true
		_, _ = io.Copy(io.Discard, part)
		w.archive.Parts = append(w.archive.Parts, leaf)
		return nil
	}
	remaining := w.limits.MaxExpandedBytes - w.archive.ExpandedBytes
	limit := min(w.limits.MaxPartBytes, remaining)
	var buffer bytes.Buffer
	keepBody := w.keep != nil && w.keep(mediaType)
	var sink io.Writer = io.Discard
	if keepBody {
		sink = &buffer
	}
	written, copyErr := io.Copy(sink, io.LimitReader(decoded, limit+1))
	if written > limit {
		if written > w.limits.MaxPartBytes {
			return ErrByteLimit
		}
		return ErrExpandedLimit
	}
	if copyErr != nil {
		// A malformed encoding inside a leaf loses only that leaf.
		leaf.Undecodable = true
		buffer.Reset()
	}
	if err := drain(part); err != nil {
		return fmt.Errorf("%w: %w", ErrNotArchive, err)
	}
	leaf.Size = written
	if keepBody && !leaf.Undecodable {
		leaf.Body = buffer.Bytes()
	}
	w.archive.ExpandedBytes += written
	w.archive.MaxPartBytes = max(w.archive.MaxPartBytes, written)
	w.archive.Parts = append(w.archive.Parts, leaf)
	return nil
}

func drain(reader io.Reader) error {
	_, err := io.Copy(io.Discard, reader)
	return err
}

func transferReader(body io.Reader, encoding string) (io.Reader, error) {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "", "7bit", "8bit", "binary":
		return body, nil
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, &lineStripper{reader: body}), nil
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
	if limits.MaxParts < 1 || limits.MaxDepth < 1 || limits.MaxPartBytes < 1 || limits.MaxExpandedBytes < 1 {
		return nil, errors.New("MIME limits must be positive")
	}
	reader := textproto.NewReader(bufio.NewReader(bytes.NewReader(data)))
	header, err := reader.ReadMIMEHeader()
	if err != nil && !errors.Is(err, io.EOF) {
		return &Archive{}, nil
	}
	mediaType, params, err := mime.ParseMediaType(header.Get("Content-Type"))
	if err != nil || !strings.HasPrefix(mediaType, "multipart/") || params["boundary"] == "" {
		return &Archive{Header: header}, nil
	}
	archive := &Archive{Header: header}
	walker := walker{archive: archive, limits: limits}
	if err := walker.multipart(reader.R, params["boundary"], header.Get("Content-Transfer-Encoding"), 1); err != nil && !errors.Is(err, ErrNotArchive) {
		return nil, err
	}
	return archive, nil
}
