package ooxml

import (
	"strings"
	"unicode/utf8"

	"go.kenn.io/docbank/document"
)

const blockSeparator = "\n\n"

// blockWriter turns paragraphs and tables into one unit of Markdown within a
// rune budget. Every rune is charged as it is collected, so a hostile part
// fails at the budget instead of after the allocation.
type blockWriter struct {
	out       strings.Builder
	remaining int64
	blocks    int

	// open holds the paragraphs being read, innermost last. A text box nests a
	// paragraph in a paragraph.
	open []*paragraph

	tableDepth int
	rows       [][]string
	row        []string
	cell       []string
	inCell     bool
	columns    int
	// charged is what the open table has cost so far.
	charged int64
}

type paragraph struct {
	text   strings.Builder
	prefix string
}

func newBlockWriter(maxRunes int64) *blockWriter { return &blockWriter{remaining: maxRunes} }

func (w *blockWriter) charge(runes int64) error {
	if runes > w.remaining {
		return errLimit
	}
	w.remaining -= runes
	return nil
}

func (w *blockWriter) startParagraph() { w.open = append(w.open, new(paragraph)) }

// setPrefix marks the innermost paragraph as a heading or list item.
func (w *blockWriter) setPrefix(prefix string) {
	if len(w.open) > 0 {
		w.open[len(w.open)-1].prefix = prefix
	}
}

// addText appends character data to the innermost paragraph, escaped so it
// cannot form Markdown structure of its own.
func (w *blockWriter) addText(text string) error {
	if len(w.open) == 0 || text == "" {
		return nil
	}
	escaped := document.EscapeRenditionText(text)
	if err := w.charge(int64(utf8.RuneCountInString(escaped))); err != nil {
		return err
	}
	w.open[len(w.open)-1].text.WriteString(escaped)
	return nil
}

// endParagraph closes the innermost paragraph. One inside a table cell joins
// the cell; any other becomes a block.
func (w *blockWriter) endParagraph() error {
	if len(w.open) == 0 {
		return errMalformed
	}
	last := w.open[len(w.open)-1]
	w.open = w.open[:len(w.open)-1]
	text := strings.Join(strings.Fields(last.text.String()), " ")
	if text == "" {
		return nil
	}
	if w.inCell {
		w.cell = append(w.cell, text)
		return nil
	}
	return w.block(last.prefix, text)
}

// block appends a body already charged, charging its prefix and separator.
func (w *blockWriter) block(prefix, body string) error {
	separator := ""
	if w.blocks > 0 {
		separator = blockSeparator
	}
	if err := w.charge(int64(len(prefix) + len(separator))); err != nil {
		return err
	}
	w.out.WriteString(separator)
	w.out.WriteString(prefix)
	w.out.WriteString(body)
	w.blocks++
	return nil
}

func (w *blockWriter) startTable() {
	if w.tableDepth++; w.tableDepth == 1 {
		w.rows, w.row, w.cell, w.inCell, w.columns, w.charged = nil, nil, nil, false, 0, 0
	}
}

func (w *blockWriter) startRow() {
	if w.tableDepth == 1 {
		w.row = nil
	}
}

func (w *blockWriter) startCell() {
	if w.tableDepth == 1 {
		w.cell, w.inCell = nil, true
	}
}

// endCell charges the cell's markup so empty cells cannot grow memory for free.
func (w *blockWriter) endCell() error {
	if w.tableDepth != 1 {
		return nil
	}
	w.row = append(w.row, strings.Join(w.cell, " "))
	w.cell, w.inCell = nil, false
	w.charged += 3
	return w.charge(3)
}

func (w *blockWriter) endRow() error {
	if w.tableDepth != 1 {
		return nil
	}
	w.columns = max(w.columns, len(w.row))
	w.rows = append(w.rows, w.row)
	w.row = nil
	w.charged += 2
	return w.charge(2)
}

func (w *blockWriter) endTable() error {
	if w.tableDepth == 0 {
		return errMalformed
	}
	if w.tableDepth--; w.tableDepth > 0 {
		return nil
	}
	rows, columns := w.rows, w.columns
	w.rows, w.inCell = nil, false
	if len(rows) == 0 || columns == 0 {
		return nil
	}
	// Charge the padding, the separator row and the block separator that the
	// per-cell and per-row charges did not cover.
	separator := ""
	if w.blocks > 0 {
		separator = blockSeparator
	}
	if err := w.charge(tableOverhead(len(rows), columns) - w.charged + int64(len(separator))); err != nil {
		return err
	}
	w.out.WriteString(separator)
	w.out.WriteString(renderTable(rows, columns))
	w.blocks++
	return nil
}

func (w *blockWriter) text() string { return w.out.String() }
