package guides

import (
	"strings"

	"f2f/internal/markdown"
)

// Endpoint is one row of the main protocol table.
type Endpoint struct {
	Method string
	Path   string
	Role   string
}

// MainEndpoints reads the "Endpoints principaux" table from PROTOCOL.md.
// Disk wins over the embedded copy, the same way the other guides do.
func MainEndpoints() []Endpoint {
	text, ok := Read("docs/architecture/PROTOCOL.md")
	if !ok {
		return nil
	}
	return parseMainEndpoints(text)
}

// parseMainEndpoints keeps the rows under the main-endpoint heading.
// The table ends at the next markdown heading.
func parseMainEndpoints(text string) []Endpoint {
	lines := strings.Split(text, "\n")
	inSection := false
	var out []Endpoint
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "## ") {
			if inSection {
				break
			}
			inSection = strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(trim, "## ")), "Endpoints principaux")
			continue
		}
		if !inSection || !strings.HasPrefix(trim, "|") {
			continue
		}
		cells := splitTableRow(trim)
		if len(cells) < 3 {
			continue
		}
		method := strings.TrimSpace(cells[0])
		path := strings.TrimSpace(cells[1])
		role := strings.TrimSpace(cells[2])
		if method == "" || path == "" || strings.EqualFold(method, "Méthode") || isTableRule(method) {
			continue
		}
		out = append(out, Endpoint{Method: method, Path: path, Role: role})
	}
	return out
}

// splitTableRow returns the cells of one markdown table line.
func splitTableRow(line string) []string {
	line = strings.TrimSpace(line)
	line = strings.TrimPrefix(line, "|")
	line = strings.TrimSuffix(line, "|")
	parts := strings.Split(line, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// isTableRule reports the dashed separator under a markdown table header.
func isTableRule(cell string) bool {
	cell = strings.ReplaceAll(cell, ":", "")
	cell = strings.ReplaceAll(cell, "-", "")
	return strings.TrimSpace(cell) == ""
}

// InfoAPIReply answers /info api.
// Any other /info api argument repeats the usage line. The endpoint text stays
// the protocol wording, in French, like the other assistant commands.
func InfoAPIReply(message string) string {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(message)))
	if len(fields) != 2 || fields[0] != "/info" || fields[1] != "api" {
		return "Usage : /info api"
	}
	rows := MainEndpoints()
	if len(rows) == 0 {
		return "La liste des endpoints principaux est indisponible."
	}
	tableRows := make([][]string, 0, len(rows))
	for _, row := range rows {
		tableRows = append(tableRows, []string{row.Method, row.Path, row.Role})
	}
	return "Endpoints principaux de f2f :\n\n" + markdown.Table(
		[]string{"Méthode", "Chemin", "Fonction"}, tableRows,
	)
}

// InfoAPICommand reports /info api and any extra words after it.
// Other /info readings stay outside this command.
func InfoAPICommand(message string) bool {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(message)))
	return len(fields) >= 2 && fields[0] == "/info" && fields[1] == "api"
}
