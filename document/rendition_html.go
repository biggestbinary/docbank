package document

import (
	"bytes"
	"errors"
	"io"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/net/html"
)

// RenditionMarkdownFromHTML converts one complete UTF-8 HTML document to
// bounded Markdown. It reads text only: script, style, SVG, frames, forms and
// other active elements contribute nothing, images contribute their alt text,
// and the converter never resolves or fetches any resource reference.
func RenditionMarkdownFromHTML(source []byte, maxRunes int) (string, error) {
	if maxRunes < 0 || len(source) > 100<<20 {
		return "", ErrRenditionXHTMLBudget
	}
	if !utf8.Valid(source) || bytes.IndexByte(source, 0) >= 0 {
		return "", errors.New("HTML must be safe UTF-8")
	}
	maxRunes = min(maxRunes, maxEvidenceTextBytes)
	inlineAllocation := int64(unsafe.Sizeof(renditionInline{}))
	budget := min(int64(100<<20), int64(len(source))+(int64(maxRunes)+1)*(4*inlineAllocation+4))
	writer := renditionHTMLWriter{maxLinkChars: renditionMaxLinkChars, work: &renditionXHTMLWork{remaining: budget}}
	tokenizer := html.NewTokenizer(bytes.NewReader(bytes.TrimPrefix(source, []byte{0xef, 0xbb, 0xbf})))
	tokenizer.SetMaxBuf(int(min(int64(len(source))+1, 100<<20)))
	inHead, depth := false, 0
	for {
		tokenType := tokenizer.Next()
		if tokenType == html.ErrorToken {
			if errors.Is(tokenizer.Err(), io.EOF) {
				break
			}
			return "", errors.New("HTML cannot be tokenized")
		}
		if !writer.charge(1) {
			return "", ErrRenditionXHTMLBudget
		}
		switch tokenType {
		case html.StartTagToken, html.SelfClosingTagToken:
			token := tokenizer.Token()
			if tokenType == html.StartTagToken && !isHTMLVoidElement(token.Data) {
				depth++
				if depth > 4*maxRenditionInlineDepth {
					return "", ErrRenditionXHTMLBudget
				}
			}
			switch token.Data {
			case "head":
				inHead = true
			case "body":
				inHead = false
			}
			if inHead || token.Data == "html" || token.Data == "head" || token.Data == "body" {
				continue
			}
			for _, attr := range token.Attr {
				if !writer.charge(int64(len(attr.Key)) + int64(len(attr.Val)) + 2*int64(unsafe.Sizeof(html.Attribute{}))) {
					return "", ErrRenditionXHTMLBudget
				}
			}
			writer.startTag(token, 0, false)
			if tokenType == html.SelfClosingTagToken {
				writer.endTag(token.Data)
			}
		case html.EndTagToken:
			tag := tokenizer.Token().Data
			if tag == "head" {
				inHead = false
			}
			if !isHTMLVoidElement(tag) {
				depth = max(depth-1, 0)
			}
			if inHead || tag == "html" || tag == "head" || tag == "body" {
				continue
			}
			writer.endTag(tag)
		case html.TextToken:
			if inHead || writer.skipDepth > 0 {
				continue
			}
			text := tokenizer.Text()
			if !writer.charge(int64(len(text))) {
				return "", ErrRenditionXHTMLBudget
			}
			writer.writeText(canonicalEvidenceString(string(text)))
		case html.CommentToken, html.DoctypeToken:
			// Not searchable evidence.
		}
		if writer.work.exceeded || writer.linkDepthTruncated {
			return "", ErrRenditionXHTMLBudget
		}
	}
	return finishRenditionMarkup(&writer, budget, maxRunes)
}
