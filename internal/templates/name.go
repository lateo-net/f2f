package templates

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// TemplateHistoryCap is how many uploads of one theme name are remembered.
// Older times are dropped. The stylesheet of those uploads is not kept.
const TemplateHistoryCap = 25

// CapitalizeName capitalizes each word of a theme name.
// "asimov" and "Asimov" become the same label, so the menu can show one entry.
func CapitalizeName(name string) string {
	words := strings.Fields(name)
	for i, word := range words {
		r, size := utf8.DecodeRuneInString(word)
		if r == utf8.RuneError && size == 1 {
			continue
		}
		words[i] = string(unicode.ToUpper(r)) + strings.ToLower(word[size:])
	}
	return strings.Join(words, " ")
}

// Collapse keeps the newest template for each capitalized name.
// shown uses that capitalized label. replace maps an older id to the id that
// stays, so a client can ask the server to delete the older copy.
// Builtin ids are left out: they are added by Merge and are never
// candidates for deletion. An uploaded row whose name is reserved for a
// shipped appearance is hidden, and replace maps that uploaded id to the
// builtin id.
func Collapse(rows []map[string]string) (shown []map[string]string, replace map[string]string) {
	type item struct {
		row     map[string]string
		created int64
		label   string
	}
	best := map[string]item{}
	var labels []string
	replace = map[string]string{}
	for i, row := range rows {
		id := row["id"]
		if id == "" {
			continue
		}
		if _, builtin := Lookup(id); builtin {
			continue
		}
		label := CapitalizeName(row["name"])
		if label == "" {
			continue
		}
		if builtinID, reserved := BuiltinIDForName(label); reserved {
			replace[id] = builtinID
			continue
		}
		// A missing stamp still follows the list order. The server sends
		// the newest row first, so an earlier row wins over a later one.
		created, err := strconv.ParseInt(row["created_at"], 10, 64)
		if err != nil || row["created_at"] == "" {
			created = int64(len(rows) - i)
		}
		next := item{row: row, created: created, label: label}
		prev, ok := best[label]
		if !ok {
			best[label] = next
			labels = append(labels, label)
			continue
		}
		if preferTemplate(next.row["name"], next.label, next.created, next.row["id"], prev.row["name"], prev.created, prev.row["id"]) {
			best[label] = next
		}
	}
	for _, row := range rows {
		id := row["id"]
		if id == "" {
			continue
		}
		if _, builtin := Lookup(id); builtin {
			continue
		}
		if _, mapped := replace[id]; mapped {
			continue
		}
		label := CapitalizeName(row["name"])
		if label == "" {
			continue
		}
		keep := best[label].row["id"]
		if id != keep {
			replace[id] = keep
		}
	}
	// Newest group first. The list is then stable for the menu.
	for i := 0; i < len(labels); i++ {
		for j := i + 1; j < len(labels); j++ {
			a, b := best[labels[i]], best[labels[j]]
			if preferTemplate(b.row["name"], b.label, b.created, b.row["id"], a.row["name"], a.created, a.row["id"]) {
				labels[i], labels[j] = labels[j], labels[i]
			}
		}
	}
	for _, label := range labels {
		keep := best[label]
		out := make(map[string]string, len(keep.row))
		for k, v := range keep.row {
			out[k] = v
		}
		out["name"] = label
		shown = append(shown, out)
	}
	return shown, replace
}

// preferTemplate reports whether a should win over b for one capitalized name.
// A later receipt wins. At the same time, the copy whose stored name is already
// capitalized wins, so "Asimov" is kept when it is as new as "asimov".
func preferTemplate(name, label string, created int64, id, otherName string, otherCreated int64, otherID string) bool {
	if created != otherCreated {
		return created > otherCreated
	}
	if (name == label) != (otherName == label) {
		return name == label
	}
	return id > otherID
}
