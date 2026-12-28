package markdown

import "strings"

// Table renders headers and rows as a Markdown pipe table.
// Cells are flattened to one line and pipes are escaped so a value cannot add a column.
func Table(headers []string, rows [][]string) string {
	if len(headers) == 0 {
		return ""
	}
	var b strings.Builder
	writeRow := func(row []string) {
		b.WriteByte('|')
		for i := range headers {
			b.WriteByte(' ')
			if i < len(row) {
				b.WriteString(cleanCell(row[i]))
			}
			b.WriteByte(' ')
			b.WriteByte('|')
		}
		b.WriteByte('\n')
	}
	writeRow(headers)
	separator := make([]string, len(headers))
	for i := range separator {
		separator[i] = "---"
	}
	writeRow(separator)
	for _, row := range rows {
		writeRow(row)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// cleanCell makes one value safe to place in a single table cell.
func cleanCell(value string) string {
	value = strings.Join(strings.Fields(value), " ")
	return strings.ReplaceAll(value, "|", "\\|")
}
