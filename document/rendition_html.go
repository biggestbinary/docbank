package document

import (
	"bytes"
	"errors"
	"io"
	"slices"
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
	inHead := false
	var open []string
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
				open = openHTMLElement(open, token.Data)
				if len(open) > 4*maxRenditionInlineDepth {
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
			open = closeHTMLElement(open, tag)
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
		case html.ErrorToken:
			// Handled before the switch.
		}
		if writer.work.exceeded || writer.linkDepthTruncated {
			return "", ErrRenditionXHTMLBudget
		}
	}
	return finishRenditionMarkup(&writer, budget, maxRunes)
}

// openHTMLElement pushes a start tag after applying the HTML rules that end an
// open paragraph, list item, definition or table part without an end tag, so
// siblings written without end tags do not count as nesting.
func openHTMLElement(open []string, tag string) []string {
	for len(open) > 0 && impliesEnd(open[len(open)-1], tag) {
		open = open[:len(open)-1]
	}
	return append(open, tag)
}

// impliesEnd reports whether starting next ends the open element without an
// end tag, under the HTML parsing rules for optional end tags.
func impliesEnd(open, next string) bool {
	switch open {
	case "p":
		return endsParagraph(next)
	case "li":
		return next == "li"
	case "dt", "dd":
		return next == "dt" || next == "dd"
	case "option":
		return next == "option"
	case "td", "th":
		return next == "td" || next == "th" || next == "tr" || next == "tbody" || next == "thead" || next == "tfoot"
	case "tr":
		return next == "tr" || next == "tbody" || next == "thead" || next == "tfoot"
	case "thead", "tbody", "tfoot":
		return next == "tbody" || next == "thead" || next == "tfoot"
	}
	return false
}

func endsParagraph(tag string) bool {
	switch tag {
	case "p", "div", "ul", "ol", "dl", "table", "pre", "blockquote", "form", "hr", "address", "article", "aside",
		"section", "header", "footer", "main", "nav", "figure", "h1", "h2", "h3", "h4", "h5", "h6", "li", "dt", "dd":
		return true
	}
	return false
}

// closeHTMLElement pops the nearest open element with the end tag's name,
// together with any element left open inside it. An unmatched end tag changes
// nothing.
func closeHTMLElement(open []string, tag string) []string {
	for index := range slices.Backward(open) {
		if open[index] == tag {
			return open[:index]
		}
	}
	return open
}
