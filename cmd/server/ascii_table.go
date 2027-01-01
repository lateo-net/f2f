//go:build linux

package main

import (
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// asciiTableFallbackWidth is the terminal width used when the output size is unknown.
// 80 is the usual console width, and a multiple of 8.
const asciiTableFallbackWidth = 80

// asciiTableMinCol is the smallest wrapped column, wide enough for a short label.
const asciiTableMinCol = 8

// asciiTable renders headers and rows as a terminal table.
// Long cells wrap so the drawing stays inside the current output width.
func asciiTable(headers []string, rows [][]string) string {
	return asciiTableWidth(headers, rows, asciiOutputWidth())
}

// asciiTableWidth renders the same table for a known maximum width.
func asciiTableWidth(headers []string, rows [][]string, maxWidth int) string {
	if len(headers) == 0 {
		return ""
	}
	if maxWidth <= 0 {
		maxWidth = asciiTableFallbackWidth
	}
	flatRows := make([][]string, len(rows))
	for i, row := range rows {
		flatRows[i] = make([]string, len(headers))
		for j := range headers {
			if j < len(row) {
				flatRows[i][j] = flattenASCIICell(row[j])
			}
		}
	}
	flatHeaders := make([]string, len(headers))
	for i, header := range headers {
		flatHeaders[i] = flattenASCIICell(header)
	}
	widths := asciiColumnWidths(flatHeaders, flatRows, maxWidth)
	var b strings.Builder
	rule := asciiRule(widths)
	b.WriteString(rule)
	b.WriteByte('\n')
	writeASCIIRow(&b, flatHeaders, widths)
	b.WriteString(rule)
	b.WriteByte('\n')
	for _, row := range flatRows {
		writeASCIIRow(&b, row, widths)
	}
	b.WriteString(rule)
	return b.String()
}

// asciiOutputWidth reads COLUMNS, then the terminal width, then the fallback.
// COLUMNS wins so a redirected command can still choose a stable width.
func asciiOutputWidth() int {
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("COLUMNS"))); err == nil && n > 0 {
		return n
	}
	if ws, err := unix.IoctlGetWinsize(int(os.Stdout.Fd()), unix.TIOCGWINSZ); err == nil && ws.Col > 0 {
		return int(ws.Col)
	}
	return asciiTableFallbackWidth
}

// flattenASCIICell keeps one cell on a single logical line before wrapping.
func flattenASCIICell(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

// asciiColumnWidths keeps natural widths when they fit, then shrinks the widest cells.
func asciiColumnWidths(headers []string, rows [][]string, maxWidth int) []int {
	widths := make([]int, len(headers))
	for i, header := range headers {
		widths[i] = utf8.RuneCountInString(header)
	}
	for _, row := range rows {
		for i := range headers {
			if n := utf8.RuneCountInString(row[i]); n > widths[i] {
				widths[i] = n
			}
		}
	}
	overhead := 3*len(headers) + 1
	total := overhead
	for _, width := range widths {
		total += width
	}
	for total > maxWidth {
		shrunk := false
		for i := len(widths) - 1; i >= 0 && total > maxWidth; i-- {
			min := utf8.RuneCountInString(headers[i])
			if min < asciiTableMinCol {
				min = asciiTableMinCol
			}
			for widths[i] > min && total > maxWidth {
				widths[i]--
				total--
				shrunk = true
			}
		}
		if !shrunk {
			break
		}
	}
	return widths
}

// asciiRule draws one horizontal border for the current column widths.
func asciiRule(widths []int) string {
	var b strings.Builder
	b.WriteByte('+')
	for _, width := range widths {
		b.WriteString(strings.Repeat("-", width+2))
		b.WriteByte('+')
	}
	return b.String()
}

// writeASCIIRow writes one logical row, wrapping any cell that exceeds its column.
func writeASCIIRow(b *strings.Builder, row []string, widths []int) {
	wrapped := make([][]string, len(widths))
	height := 1
	for i, width := range widths {
		wrapped[i] = wrapASCIICell(row[i], width)
		if len(wrapped[i]) > height {
			height = len(wrapped[i])
		}
	}
	for line := 0; line < height; line++ {
		b.WriteByte('|')
		for i, width := range widths {
			cell := ""
			if line < len(wrapped[i]) {
				cell = wrapped[i][line]
			}
			b.WriteByte(' ')
			b.WriteString(cell)
			b.WriteString(strings.Repeat(" ", width-utf8.RuneCountInString(cell)))
			b.WriteString(" |")
		}
		b.WriteByte('\n')
	}
}

// wrapASCIICell splits one flattened cell to the column width.
// A break prefers the last space that still fits.
func wrapASCIICell(text string, width int) []string {
	if width < 1 {
		width = 1
	}
	if text == "" {
		return []string{""}
	}
	runes := []rune(text)
	var lines []string
	for len(runes) > 0 {
		if len(runes) <= width {
			lines = append(lines, string(runes))
			break
		}
		cut := width
		for i := width; i > 0; i-- {
			if runes[i-1] == ' ' {
				cut = i - 1
				break
			}
		}
		if cut == 0 {
			cut = width
		}
		lines = append(lines, strings.TrimRight(string(runes[:cut]), " "))
		runes = []rune(strings.TrimLeft(string(runes[cut:]), " "))
	}
	return lines
}
