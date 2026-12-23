package ooxml

import (
	"context"
	"encoding/xml"
	"regexp"
	"strconv"
	"strings"
)

const (
	wordNS    = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	markupNS  = "http://schemas.openxmlformats.org/markup-compatibility/2006"
	docxMain  = "word/document.xml"
	maxLevels = 6
)

var headingStyle = regexp.MustCompile(`^heading([1-9])$`)

// readDocx returns the body of a Word document as Markdown: headings, list
// items, paragraphs and tables. Headers, footers, notes, comments, deleted
// text and field instructions are not read.
func readDocx(ctx context.Context, files *archive, maxRunes int64) (string, error) {
	data, err := files.part(docxMain)
	if err != nil {
		return "", err
	}
	writer := newBlockWriter(maxRunes)
	var inText bool
	fallback := 0 // depth inside mc:Fallback, whose content repeats mc:Choice
	err = walkXML(ctx, data, xml.Name{Space: wordNS, Local: "document"}, func(token xml.Token) error {
		switch typed := token.(type) {
		case xml.StartElement:
			if fallback > 0 {
				fallback++
				return nil
			}
			if typed.Name == (xml.Name{Space: markupNS, Local: "Fallback"}) {
				fallback = 1
				return nil
			}
			if typed.Name.Space != wordNS {
				return nil
			}
			switch typed.Name.Local {
			case "p":
				writer.startParagraph()
			case "pStyle":
				writer.setPrefix(headingPrefix(attr(typed, "val")))
			case "numPr":
				if len(writer.open) == 0 {
					return errMalformed
				}
				if writer.open[len(writer.open)-1].prefix == "" {
					writer.setPrefix("- ")
				}
			case "t":
				inText = true
			case "noBreakHyphen":
				return writer.addText("\u2011")
			case "tab", "br", "cr":
				return writer.addText(" ")
			case "tbl":
				writer.startTable()
			case "tr":
				writer.startRow()
			case "tc":
				writer.startCell()
			}
		case xml.EndElement:
			if fallback > 0 {
				fallback--
				return nil
			}
			if typed.Name.Space != wordNS {
				return nil
			}
			switch typed.Name.Local {
			case "p":
				return writer.endParagraph()
			case "t":
				inText = false
			case "tbl":
				return writer.endTable()
			case "tr":
				return writer.endRow()
			case "tc":
				return writer.endCell()
			}
		case xml.CharData:
			if inText && fallback == 0 {
				return writer.addText(string(typed))
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return writer.text(), nil
}

// headingPrefix maps a built-in heading style to Markdown. Custom style names
// are plain paragraphs: the text is kept either way.
func headingPrefix(style string) string {
	style = strings.ToLower(style)
	if style == "title" {
		return "# "
	}
	if match := headingStyle.FindStringSubmatch(style); match != nil {
		level, _ := strconv.Atoi(match[1])
		return strings.Repeat("#", min(level, maxLevels)) + " "
	}
	return ""
}

func attr(start xml.StartElement, local string) string {
	for _, a := range start.Attr {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}
