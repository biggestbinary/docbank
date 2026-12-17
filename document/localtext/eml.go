package localtext

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"slices"
	"strconv"
	"strings"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/internal/providerutil"
	"go.kenn.io/docbank/internal/recordtime"
	"golang.org/x/net/html/charset"
)

const (
	emlProviderID = "eml.in-process-v1"
	emlProvider   = providerutil.Provider("eml")
	// Changes to admission, selection, budgets or counting need a new version.
	emlPolicyVersion = "eml/v1:headers+best-text-body;attachments-excluded;html-to-text;no-network;" +
		"depth=8;parts=1000"
	emlMaxDepth = 8
	emlMaxParts = 1000
	// emlMaxHeaderChars bounds the rendered header block.
	emlMaxHeaderChars = 8 << 10
)

var errEMLLimit = errors.New("email exceeds its bounds")

// emlRenderer reads one RFC 5322 message in memory. It keeps the header lines
// that identify the message and the best text body, and ignores attachments.
type emlRenderer struct {
	descriptor       document.RenditionDescriptor
	maxDocumentBytes int64
}

func newEMLRenderer(maxDocumentBytes int64) (*emlRenderer, error) {
	identity := emlPolicyVersion + "\x00" + strconv.FormatInt(maxDocumentBytes, 10)
	descriptor, err := document.NewRenditionDescriptor(document.RenditionDescriptor{
		ID: emlProviderID, ContractVersion: document.RenditionProviderContractVersion,
		PolicyFingerprint: providerutil.SHA256Hex([]byte(identity)), TrustBoundary: document.RenditionTrustLocalProcess,
		SupportedFormats: []document.RenditionFormatCapability{{
			MediaFamily: "mail", MediaType: "message/rfc822", InputKind: document.RenditionInputOriginalFile,
		}},
		ReturnsStructured: true, ArtifactRoles: []document.EvidenceArtifactRole{document.EvidenceArtifactStructured},
	})
	if err != nil {
		return nil, fmt.Errorf("eml: descriptor: %w", err)
	}
	return &emlRenderer{descriptor: descriptor, maxDocumentBytes: maxDocumentBytes}, nil
}

func (r *emlRenderer) Descriptor() document.RenditionDescriptor {
	return providerutil.CloneDescriptor(r.descriptor)
}

func (r *emlRenderer) Render(ctx context.Context, upload document.AuthorizedUpload, authorization document.RenditionAuthorization) (document.RenditionResult, error) {
	metadata := upload.Metadata()
	if metadata.ByteLength < 1 || metadata.ByteLength > r.maxDocumentBytes {
		return document.RenditionResult{}, emlProvider.Classified(document.RenditionErrorPolicyRejected,
			"email exceeds the byte limit", nil)
	}
	started := recordtime.Now().UTC()
	data, err := providerutil.ReadAuthorizedUpload(ctx, upload, metadata, string(emlProvider))
	if err != nil {
		return document.RenditionResult{}, err
	}
	text, err := renderEMLText(ctx, data, authorization.MaxTotalResultBytes)
	switch {
	case errors.Is(err, errEMLLimit), errors.Is(err, document.ErrRenditionXHTMLBudget):
		return document.RenditionResult{}, emlProvider.Classified(document.RenditionErrorPolicyRejected,
			"email exceeds its bounds", err)
	case err != nil:
		if ctxErr := ctx.Err(); ctxErr != nil {
			return document.RenditionResult{}, emlProvider.Canceled(ctxErr)
		}
		return document.RenditionResult{}, emlProvider.Classified(document.RenditionErrorUnsupportedInput,
			"email is malformed or has no readable text", err)
	}
	evidence := document.SourceEvidenceV1{
		ContractVersion: document.SourceEvidenceContractV1, Family: "mail",
		UnitKind: document.EvidenceUnitMessage, Completeness: document.EvidenceComplete,
		Units: []document.SourceEvidenceUnitV1{{Order: 0, Text: text, Locator: document.SourceEvidenceLocatorV1{
			Kind: document.EvidenceLocatorMessage, IndexOrigin: document.EvidenceIndexOriginNone}}},
	}
	receipt, err := providerutil.NewReceipt(emlProvider, providerutil.Receipt{
		Descriptor: r.descriptor, Authorization: authorization, SourceSHA256: metadata.SHA256,
		OperationID: "eml-" + authorization.RenditionRequestFingerprint, StartedAt: started, CompletedAt: recordtime.Now().UTC(),
		Usage: document.RenditionUsage{Requests: 1, InputBytes: int64(len(data)),
			OutputBytes: int64(len(text)), Units: max(1, providerutil.VirtualUnits(text))},
	})
	if err != nil {
		return document.RenditionResult{}, err
	}
	return document.RenditionResult{Evidence: evidence, Receipt: receipt}, nil
}

// renderEMLText returns the identifying headers followed by the chosen body.
func renderEMLText(ctx context.Context, data []byte, budget int) (string, error) {
	message, err := mail.ReadMessage(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("reading email message: %w", err)
	}
	var header strings.Builder
	for _, name := range []string{"From", "To", "Cc", "Subject", "Date"} {
		if value := decodeHeader(message.Header.Get(name)); value != "" {
			header.WriteString(document.EscapeRenditionText(name + ": " + singleLine(value)))
			header.WriteByte('\n')
		}
	}
	if header.Len() > emlMaxHeaderChars {
		return "", errEMLLimit
	}
	walker := &emlWalker{ctx: ctx, budget: budget}
	body, err := walker.entity(textproto.MIMEHeader(message.Header), message.Body, 1)
	if err != nil {
		return "", err
	}
	body = strings.TrimSpace(body)
	if body == "" {
		return "", errors.New("email has no text body")
	}
	text := strings.TrimSpace(header.String()) + "\n\n" + body
	if len(text) > budget {
		return "", errEMLLimit
	}
	return text, nil
}

type emlWalker struct {
	ctx    context.Context
	budget int
	parts  int
	// traversalLimit is set when depth or part bounds trip; it ends the message.
	traversalLimit bool
}

func (w *emlWalker) entity(header textproto.MIMEHeader, body io.Reader, depth int) (string, error) {
	if err := w.ctx.Err(); err != nil {
		return "", err
	}
	if depth > emlMaxDepth {
		w.traversalLimit = true
		return "", errEMLLimit
	}
	w.parts++
	if w.parts > emlMaxParts {
		w.traversalLimit = true
		return "", errEMLLimit
	}
	mediaType, params, err := mime.ParseMediaType(header.Get("Content-Type"))
	if err != nil {
		mediaType, params = "text/plain", nil
	}
	if disposition, _, _ := mime.ParseMediaType(header.Get("Content-Disposition")); disposition == "attachment" {
		return "", nil
	}
	if strings.HasPrefix(mediaType, "multipart/") {
		return w.multipart(mediaType, params, body, depth)
	}
	if mediaType != "text/plain" && mediaType != "text/html" {
		return "", nil
	}
	raw, err := w.decodeText(header, params["charset"], body)
	if err != nil {
		return "", err
	}
	if mediaType == "text/plain" {
		return document.EscapeRenditionText(string(raw)), nil
	}
	return document.RenditionMarkdownFromHTML(raw, w.budget)
}

func (w *emlWalker) multipart(mediaType string, params map[string]string, body io.Reader, depth int) (string, error) {
	boundary := params["boundary"]
	if boundary == "" {
		return "", errors.New("multipart email has no boundary")
	}
	reader := multipart.NewReader(body, boundary)
	type child struct {
		text, contentID string
		err             error
	}
	var children []child
	for {
		part, err := reader.NextRawPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("reading multipart part: %w", err)
		}
		text, err := w.entity(part.Header, part, depth+1)
		// Cancellation and the traversal bounds end the whole message.
		if err != nil && (w.ctx.Err() != nil || w.traversalLimit) {
			return "", err
		}
		children = append(children, child{text: text, err: err,
			contentID: strings.Trim(strings.TrimSpace(part.Header.Get("Content-Id")), "<>")})
	}
	switch mediaType {
	case "multipart/alternative":
		// Pick the richest readable alternative; a discarded one may be undecodable.
		var firstErr error
		for index := range slices.Backward(children) {
			if children[index].err == nil && strings.TrimSpace(children[index].text) != "" {
				return children[index].text, nil
			}
			if firstErr == nil {
				firstErr = children[index].err
			}
		}
		return "", firstErr
	case "multipart/related":
		// The root is the start part, else the first; the rest are resources.
		root := 0
		if start := strings.Trim(params["start"], "<> "); start != "" {
			for index, c := range children {
				if c.contentID == start {
					root = index
				}
			}
		}
		if len(children) == 0 {
			return "", nil
		}
		return children[root].text, children[root].err
	}
	var texts []string
	for _, c := range children {
		if c.err != nil {
			return "", c.err
		}
		if strings.TrimSpace(c.text) != "" {
			texts = append(texts, c.text)
		}
	}
	return strings.Join(texts, "\n\n"), nil
}

// decodeText undoes the transfer and character encodings, bounded by the budget.
func (w *emlWalker) decodeText(header textproto.MIMEHeader, charsetLabel string, body io.Reader) ([]byte, error) {
	switch strings.ToLower(strings.TrimSpace(header.Get("Content-Transfer-Encoding"))) {
	case "quoted-printable":
		body = quotedprintable.NewReader(body)
	case "base64":
		body = base64.NewDecoder(base64.StdEncoding, &whitespaceStripper{reader: body})
	}
	if charsetLabel != "" {
		decoded, err := charset.NewReaderLabel(charsetLabel, body)
		if err != nil {
			return nil, fmt.Errorf("decoding charset %q: %w", charsetLabel, err)
		}
		body = decoded
	}
	raw, err := io.ReadAll(io.LimitReader(body, int64(w.budget)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > w.budget {
		return nil, errEMLLimit
	}
	text := strings.ToValidUTF8(string(raw), "\uFFFD")
	return []byte(strings.ReplaceAll(text, "\x00", "")), nil
}

type whitespaceStripper struct{ reader io.Reader }

func (s *whitespaceStripper) Read(p []byte) (int, error) {
	count, err := s.reader.Read(p)
	kept := p[:0]
	for _, b := range p[:count] {
		if b != '\r' && b != '\n' && b != ' ' && b != '\t' {
			kept = append(kept, b)
		}
	}
	return len(kept), err
}

func decodeHeader(value string) string {
	decoder := mime.WordDecoder{CharsetReader: charset.NewReaderLabel}
	decoded, err := decoder.DecodeHeader(value)
	if err != nil {
		return value
	}
	return strings.ToValidUTF8(decoded, "\uFFFD")
}

func singleLine(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

var _ document.RenditionProvider = (*emlRenderer)(nil)
