package ooxml

import (
	"context"
	"encoding/xml"
)

const (
	presentationNS = "http://schemas.openxmlformats.org/presentationml/2006/main"
	drawingNS      = "http://schemas.openxmlformats.org/drawingml/2006/main"
	pptxMain       = "ppt/presentation.xml"
)

// slideOrder returns the slide parts in presentation order. The file numbers
// in the package do not give the order; the slide list does.
func slideOrder(ctx context.Context, files *archive) ([]string, error) {
	data, err := files.part(pptxMain)
	if err != nil {
		return nil, err
	}
	rels, err := files.relationships(pptxMain)
	if err != nil {
		return nil, err
	}
	var parts []string
	err = walkXML(ctx, data, xml.Name{Space: presentationNS, Local: "presentation"}, func(token xml.Token) error {
		start, ok := token.(xml.StartElement)
		if !ok || start.Name != (xml.Name{Space: presentationNS, Local: "sldId"}) {
			return nil
		}
		rel, found := rels[relID(start)]
		if !found || !hasType(rel, "slide") {
			return errMalformed
		}
		if len(parts) >= maxParts {
			return errLimit
		}
		part, err := target(pptxMain, rel)
		if err != nil {
			return err
		}
		parts = append(parts, part)
		return nil
	})
	return parts, err
}

// readSlide returns one slide's text as Markdown: the title as a heading, then
// each text shape and table in drawing order. Notes, charts and pictures are
// not read.
func readSlide(ctx context.Context, files *archive, part string, maxRunes int64) (string, error) {
	data, err := files.part(part)
	if err != nil {
		return "", err
	}
	writer := newBlockWriter(maxRunes)
	var inText, title bool
	fallback := 0
	err = walkXML(ctx, data, xml.Name{Space: presentationNS, Local: "sld"}, func(token xml.Token) error {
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
			switch typed.Name {
			case xml.Name{Space: presentationNS, Local: "sp"}:
				title = false
			case xml.Name{Space: presentationNS, Local: "ph"}:
				kind := attr(typed, "type")
				title = kind == "title" || kind == "ctrTitle"
			case xml.Name{Space: drawingNS, Local: "p"}:
				writer.startParagraph()
				if title {
					writer.setPrefix("# ")
				}
			case xml.Name{Space: drawingNS, Local: "t"}:
				inText = true
			case xml.Name{Space: drawingNS, Local: "br"}:
				return writer.addText(" ")
			case xml.Name{Space: drawingNS, Local: "tbl"}:
				writer.startTable()
			case xml.Name{Space: drawingNS, Local: "tr"}:
				writer.startRow()
			case xml.Name{Space: drawingNS, Local: "tc"}:
				writer.startCell()
			}
		case xml.EndElement:
			if fallback > 0 {
				fallback--
				return nil
			}
			switch typed.Name {
			case xml.Name{Space: drawingNS, Local: "p"}:
				return writer.endParagraph()
			case xml.Name{Space: drawingNS, Local: "t"}:
				inText = false
			case xml.Name{Space: drawingNS, Local: "tbl"}:
				return writer.endTable()
			case xml.Name{Space: drawingNS, Local: "tr"}:
				return writer.endRow()
			case xml.Name{Space: drawingNS, Local: "tc"}:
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

// relID reads the r:id attribute that points an element at a relationship.
func relID(start xml.StartElement) string {
	for _, a := range start.Attr {
		if a.Name.Space == documentRelNS && a.Name.Local == "id" {
			return a.Value
		}
	}
	return ""
}
