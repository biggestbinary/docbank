package ooxml

import (
	"context"
	"encoding/xml"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.kenn.io/docbank/document"
)

const (
	sheetNS      = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	workbookPart = "xl/workbook.xml"
	// maxParts bounds sheets and slides one package can list.
	maxParts = 10_000
	// maxSharedStrings bounds the shared string table.
	maxSharedStrings = 4 << 20
	maxColumns       = 16_384
	// maxCellBytes bounds one cell's text. Excel itself stops at 32,767
	// characters, so a larger cell is not from a spreadsheet application.
	maxCellBytes = 128 << 10
)

type sheetRef struct{ name, part string }

// workbook lists the sheets in workbook order and the shared strings.
func readWorkbook(ctx context.Context, files *archive) ([]sheetRef, []string, error) {
	data, err := files.part(workbookPart)
	if err != nil {
		return nil, nil, err
	}
	rels, err := files.relationships(workbookPart)
	if err != nil {
		return nil, nil, err
	}
	var sheets []sheetRef
	err = walkXML(ctx, data, xml.Name{Space: sheetNS, Local: "workbook"}, func(token xml.Token) error {
		start, ok := token.(xml.StartElement)
		if !ok || start.Name != (xml.Name{Space: sheetNS, Local: "sheet"}) {
			return nil
		}
		rel, found := rels[relID(start)]
		if !found {
			return errMalformed
		}
		if len(sheets) >= maxParts {
			return errLimit
		}
		// A chart or dialog sheet holds no cells. It keeps its place and name.
		if hasType(rel, "chartsheet") || hasType(rel, "dialogsheet") {
			sheets = append(sheets, sheetRef{name: attr(start, "name")})
			return nil
		}
		if !hasType(rel, "worksheet") {
			return errMalformed
		}
		part, err := target(workbookPart, rel)
		if err != nil {
			return err
		}
		sheets = append(sheets, sheetRef{name: attr(start, "name"), part: part})
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	var shared []string
	for _, rel := range rels {
		if !hasType(rel, "sharedStrings") {
			continue
		}
		if shared != nil {
			return nil, nil, errMalformed
		}
		part, err := target(workbookPart, rel)
		if err != nil {
			return nil, nil, err
		}
		if shared, err = readSharedStrings(ctx, files, part); err != nil {
			return nil, nil, err
		}
		if shared == nil {
			shared = []string{}
		}
	}
	return sheets, shared, nil
}

// readSharedStrings reads each string's visible text. Phonetic guides are not
// part of it.
func readSharedStrings(ctx context.Context, files *archive, part string) ([]string, error) {
	data, err := files.part(part)
	if err != nil {
		return nil, err
	}
	var result []string
	var current strings.Builder
	inText, phonetic := false, 0
	err = walkXML(ctx, data, xml.Name{Space: sheetNS, Local: "sst"}, func(token xml.Token) error {
		switch typed := token.(type) {
		case xml.StartElement:
			switch {
			case typed.Name == (xml.Name{Space: sheetNS, Local: "si"}):
				if len(result) >= maxSharedStrings {
					return errLimit
				}
				current.Reset()
			case typed.Name == (xml.Name{Space: sheetNS, Local: "rPh"}):
				phonetic++
			case typed.Name == (xml.Name{Space: sheetNS, Local: "t"}):
				inText = true
			}
		case xml.EndElement:
			switch typed.Name {
			case xml.Name{Space: sheetNS, Local: "si"}:
				if current.Len() > maxCellBytes {
					return errLimit
				}
				result = append(result, current.String())
			case xml.Name{Space: sheetNS, Local: "rPh"}:
				phonetic--
			case xml.Name{Space: sheetNS, Local: "t"}:
				inText = false
			}
		case xml.CharData:
			if inText && phonetic == 0 {
				current.Write(typed)
			}
		}
		return nil
	})
	return result, err
}

type sheetCell struct {
	column int
	text   string
}

// readSheet returns one worksheet as a Markdown table of its non-empty
// columns. Cells hold what the file cached; formulas are never evaluated.
func readSheet(ctx context.Context, files *archive, part string, shared []string, maxRunes int64) (string, error) {
	if part == "" {
		return "", nil
	}
	data, err := files.part(part)
	if err != nil {
		return "", err
	}
	writer := newBlockWriter(maxRunes)
	var rows [][]sheetCell
	var row []sheetCell
	var cell struct {
		column int
		kind   string
		value  strings.Builder
		inline strings.Builder
		open   bool
	}
	next, charged := 0, int64(0)
	field := ""
	phonetic := 0
	err = walkXML(ctx, data, xml.Name{Space: sheetNS, Local: "worksheet"}, func(token xml.Token) error {
		switch typed := token.(type) {
		case xml.StartElement:
			if typed.Name.Space != sheetNS {
				return nil
			}
			switch typed.Name.Local {
			case "row":
				row, next = nil, 0
			case "c":
				column, ok := columnOf(attr(typed, "r"), next)
				if !ok {
					return errMalformed
				}
				cell.column, cell.kind, cell.open = column, attr(typed, "t"), true
				cell.value.Reset()
				cell.inline.Reset()
				next = column + 1
			case "v":
				field = "v"
			case "t":
				if cell.open && phonetic == 0 {
					field = "t"
				}
			case "rPh":
				phonetic++
			}
		case xml.EndElement:
			if typed.Name.Space != sheetNS {
				return nil
			}
			switch typed.Name.Local {
			case "v", "t":
				field = ""
			case "rPh":
				phonetic--
			case "c":
				cell.open = false
				text, err := cellText(cell.kind, cell.value.String(), cell.inline.String(), shared)
				if err != nil || text == "" {
					return err
				}
				text = strings.Join(strings.Fields(document.EscapeRenditionText(text)), " ")
				cost := int64(utf8.RuneCountInString(text)) + 3
				if err := writer.charge(cost); err != nil {
					return err
				}
				charged += cost
				row = append(row, sheetCell{cell.column, text})
			case "row":
				if len(row) > 0 {
					if err := writer.charge(2); err != nil {
						return err
					}
					charged += 2
					rows = append(rows, row)
				}
				row = nil
			}
		case xml.CharData:
			if !cell.open {
				return nil
			}
			switch field {
			case "v":
				cell.value.Write(typed)
			case "t":
				cell.inline.Write(typed)
			}
		}
		return nil
	})
	if err != nil || len(rows) == 0 {
		return "", err
	}
	var used []int
	for _, r := range rows {
		for _, c := range r {
			used = append(used, c.column)
		}
	}
	slices.Sort(used)
	used = slices.Compact(used)
	index := make(map[int]int, len(used))
	for position, column := range used {
		index[column] = position
	}
	// Charge the padding of empty cells and the separator row before building.
	if err := writer.charge(tableOverhead(len(rows), len(used)) - charged); err != nil {
		return "", err
	}
	table := make([][]string, len(rows))
	for r, source := range rows {
		table[r] = make([]string, len(used))
		for _, c := range source {
			table[r][index[c.column]] = c.text
		}
	}
	return renderTable(table, len(used)), nil
}

// cellText is the text a cell shows: its cached value, or the string it names.
func cellText(kind, value, inline string, shared []string) (string, error) {
	if len(value) > maxCellBytes || len(inline) > maxCellBytes {
		return "", errLimit
	}
	switch kind {
	case "s":
		index, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || index < 0 || index >= len(shared) {
			return "", errMalformed
		}
		return shared[index], nil
	case "inlineStr":
		return inline, nil
	case "b":
		if strings.TrimSpace(value) == "1" {
			return "TRUE", nil
		}
		return "FALSE", nil
	default:
		return strings.TrimSpace(value), nil
	}
}

// columnOf reads the column of a cell reference such as "AB12". A cell without
// a reference follows the previous one.
func columnOf(reference string, next int) (int, bool) {
	if reference == "" {
		return next, next < maxColumns
	}
	column := 0
	for index := range len(reference) {
		letter := reference[index]
		if letter < 'A' || letter > 'Z' {
			if index == 0 {
				return 0, false
			}
			break
		}
		if column = column*26 + int(letter-'A') + 1; column > maxColumns {
			return 0, false
		}
	}
	return column - 1, true
}
