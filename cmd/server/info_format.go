//go:build linux

package main

import (
	"strings"

	"f2f/internal/markdown"
)

// statusRows turns the existing colon-delimited status blocks into table rows.
// Indented continuation lines stay with the preceding value, notably the
// permanent-index hint. Headings without a value are omitted.
func statusRows(text string) [][]string {
	var rows [][]string
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if len(rows) > 0 && len(raw) > 0 && (raw[0] == ' ' || raw[0] == '\t') {
			last := rows[len(rows)-1]
			last[1] = strings.TrimSpace(last[1] + " " + line)
			continue
		}
		if colon := strings.Index(line, ":"); colon > 0 {
			label := strings.TrimSpace(line[:colon])
			value := strings.TrimSpace(line[colon+1:])
			if value != "" {
				rows = append(rows, []string{label, value})
			}
			continue
		}
		if len(rows) > 0 {
			last := rows[len(rows)-1]
			last[1] = strings.TrimSpace(last[1] + " " + line)
			continue
		}
		rows = append(rows, []string{"Détail", line})
	}
	return rows
}

// hostOutputTable converts the fixed df and free readings into Markdown tables.
// The command name and arguments are selected by botInfo, never by the chat text.
func hostOutputTable(name, text string) string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	if len(lines) == 1 {
		return rawOutputTable(lines[0])
	}

	var headers []string
	var rows [][]string
	switch name {
	case "df":
		headers = []string{"Système de fichiers", "Taille", "Utilisé", "Disponible", "Utilisation", "Montage"}
		rows = dfOutputRows(lines)
	case "free":
		headers = []string{"Type", "Total", "Utilisé", "Libre", "Partagé", "Tampons/cache", "Disponible"}
		rows = freeOutputRows(lines)
	default:
		return rawOutputTable(strings.Join(lines, " "))
	}
	if len(rows) == 0 {
		return rawOutputTable(strings.Join(lines, " "))
	}
	return markdown.Table(headers, rows)
}

// rawOutputTable keeps an unparsed reading in a two-column table. The client
// renderer requires at least two columns before it recognizes a Markdown table.
func rawOutputTable(text string) string {
	return markdown.Table([]string{"Indicateur", "Valeur"}, [][]string{{"Résultat", text}})
}

// dfOutputRows reads the six POSIX df columns, joining a mount point that
// contains spaces into the final column.
func dfOutputRows(lines []string) [][]string {
	var rows [][]string
	// df -hP always prints a header; the one-line fallback is handled above.
	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		row := append([]string{}, fields[:5]...)
		row = append(row, strings.Join(fields[5:], " "))
		rows = append(rows, row)
	}
	return rows
}

// freeOutputRows reads the label and values printed by free -h.
func freeOutputRows(lines []string) [][]string {
	const columns = 7 // Type followed by the six columns in free -h.
	var rows [][]string
	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if len(fields) > columns {
			row := append([]string{}, fields[:columns-1]...)
			row = append(row, strings.Join(fields[columns-1:], " "))
			rows = append(rows, row)
			continue
		}
		rows = append(rows, fields)
	}
	return rows
}

// temperatureRows splits a sensor reading at its last colon, leaving labels
// containing colons intact and keeping the unit with the value.
func temperatureRows(lines []string) [][]string {
	rows := make([][]string, 0, len(lines))
	for _, line := range lines {
		if colon := strings.LastIndex(line, ":"); colon >= 0 {
			rows = append(rows, []string{strings.TrimSpace(line[:colon]), strings.TrimSpace(line[colon+1:])})
			continue
		}
		rows = append(rows, []string{"Capteur", strings.TrimSpace(line)})
	}
	return rows
}
