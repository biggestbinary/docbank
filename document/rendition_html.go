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
	cursor := htmlMarkdownCursor{
		writer: renditionHTMLWriter{maxLinkChars: renditionMaxLinkChars, work: &renditionXHTMLWork{remaining: budget}},
	}
	tokenizer := html.NewTokenizer(bytes.NewReader(bytes.TrimPrefix(source, []byte{0xef, 0xbb, 0xbf})))
	tokenizer.SetMaxBuf(int(min(int64(len(source))+1, 100<<20)))
	for {
		tokenType := tokenizer.Next()
		if tokenType == html.ErrorToken {
			if errors.Is(tokenizer.Err(), io.EOF) {
				return finishRenditionMarkup(&cursor.writer, budget, maxRunes)
			}
			return "", errors.New("HTML cannot be tokenized")
		}
		if err := cursor.consume(tokenizer, tokenType); err != nil {
			return "", err
		}
	}
}

type htmlMarkdownCursor struct {
	writer renditionHTMLWriter
	open   []string
	inHead bool
}

func (c *htmlMarkdownCursor) consume(tokenizer *html.Tokenizer, tokenType html.TokenType) error {
	if !c.writer.charge(1) {
		return ErrRenditionXHTMLBudget
	}
	switch tokenType {
	case html.StartTagToken, html.SelfClosingTagToken:
		if err := c.consumeStartTag(tokenizer.Token(), tokenType == html.SelfClosingTagToken); err != nil {
			return err
		}
	case html.EndTagToken:
		c.consumeEndTag(tokenizer.Token().Data)
	case html.TextToken:
		if err := c.consumeText(tokenizer.Text()); err != nil {
			return err
		}
	case html.CommentToken, html.DoctypeToken, html.ErrorToken:
	}
	if c.writer.work.exceeded || c.writer.linkDepthTruncated {
		return ErrRenditionXHTMLBudget
	}
	return nil
}

func (c *htmlMarkdownCursor) consumeStartTag(token html.Token, selfClosing bool) error {
	if !selfClosing && !isHTMLVoidElement(token.Data) {
		c.open = openHTMLElement(c.open, token.Data)
		if len(c.open) > 4*maxRenditionInlineDepth {
			return ErrRenditionXHTMLBudget
		}
	}
	switch token.Data {
	case "head":
		c.inHead = true
	case "body":
		c.inHead = false
	default:
		// An omitted </head> ends at the first element a head cannot hold.
		if c.inHead && !isHTMLHeadElement(token.Data) {
			c.inHead = false
		}
	}
	if c.inHead || isDocumentShellElement(token.Data) {
		return nil
	}
	for _, attr := range token.Attr {
		if !c.writer.charge(int64(len(attr.Key)) + int64(len(attr.Val)) + 2*int64(unsafe.Sizeof(html.Attribute{}))) {
			return ErrRenditionXHTMLBudget
		}
	}
	c.writer.startTag(token, 0, false)
	if selfClosing {
		c.writer.endTag(token.Data)
	}
	return nil
}

func (c *htmlMarkdownCursor) consumeEndTag(tag string) {
	if tag == "head" {
		c.inHead = false
	}
	c.open = closeHTMLElement(c.open, tag)
	if c.inHead || isDocumentShellElement(tag) {
		return
	}
	c.writer.endTag(tag)
}

func (c *htmlMarkdownCursor) consumeText(text []byte) error {
	if c.inHead || c.writer.skipDepth > 0 {
		return nil
	}
	if !c.writer.charge(int64(len(text))) {
		return ErrRenditionXHTMLBudget
	}
	c.writer.writeText(canonicalEvidenceString(string(text)))
	return nil
}

func isHTMLHeadElement(tag string) bool {
	switch tag {
	case "title", "meta", "link", "base", "script", "style", "noscript", "template":
		return true
	}
	return false
}

func isDocumentShellElement(tag string) bool {
	return tag == "html" || tag == "head" || tag == "body"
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
