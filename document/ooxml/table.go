package ooxml

import "strings"

// tableOverhead is the exact rune count a GFM table adds around its cell text
// for the given shape, so a caller can refuse before building it. Every row is
// a leading pipe plus " text |" per column and a newline; the separator row
// adds one more; the final newline is trimmed.
func tableOverhead(rows, columns int) int64 {
	if rows == 0 || columns == 0 {
		return 0
	}
	return int64(rows+1)*(3*int64(columns)+2) - 1
}

// renderTable writes a GFM table whose first row is the header. Cells arrive
// escaped and free of line breaks.
func renderTable(rows [][]string, columns int) string {
	var out strings.Builder
	writeRow := func(row []string) {
		out.WriteByte('|')
		for column := range columns {
			out.WriteByte(' ')
			if column < len(row) {
				out.WriteString(row[column])
			}
			out.WriteString(" |")
		}
		out.WriteByte('\n')
	}
	writeRow(rows[0])
	out.WriteByte('|')
	for range columns {
		out.WriteString(" --- |")
	}
	out.WriteByte('\n')
	for _, row := range rows[1:] {
		writeRow(row)
	}
	return strings.TrimSuffix(out.String(), "\n")
}
