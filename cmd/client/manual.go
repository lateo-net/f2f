package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"f2f"
	"f2f/internal/i18n"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
)

// maxManualBytes caps one guide so a huge file next to the docs cannot be
// pulled into the local page.
const maxManualBytes = 1 << 20

// errManualDenied is returned when an id is not a listed project guide.
var errManualDenied = errors.New("manual denied")

// manualDoc is one markdown file the Documentation tab can open.
// Group is the menu section. GroupLabel is that section's localized name.
type manualDoc struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Group      string `json:"group"`
	GroupLabel string `json:"group_label"`
}

// manualGroupOrder is the Documentation menu order. It follows the README index:
// introductions, then each audience folder.
var manualGroupOrder = []string{
	"presentation",
	"utilisateurs",
	"moderateurs",
	"administrateurs",
	"architecture",
	"developpement",
	"other",
}

// readmeOrder is the repository introductions included in the documentation menu.
var readmeOrder = []string{"README-FR.md", "README.md", "README-EN.md"}

// manualMD renders project markdown. Tables and strikethrough match the chat
// and the wall. A line of dashes is a horizontal rule (CommonMark). A line of
// equals signs under a paragraph is a level-1 title; on its own it is a rule.
// Raw HTML stays escaped (goldmark's default).
var manualMD = goldmark.New(goldmark.WithExtensions(extension.Table, extension.Strikethrough))

// isManualRoot reports whether dir contains the user guide used as the project marker.
func isManualRoot(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, "docs", "utilisateurs", "USER-GUIDE.md"))
	return err == nil && !info.IsDir()
}

// findManualRoot walks dir and up to five parents looking for the project marker.
func findManualRoot(dir string) (string, bool) {
	for i := 0; i < 6; i++ {
		if isManualRoot(dir) {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", false
}

// manualRoot finds the repository from the working directory, then from the
// executable. A go run binary lives under a temporary go-build directory and
// is ignored so that walk cannot escape the temp tree.
func manualRoot() (string, bool) {
	if wd, err := os.Getwd(); err == nil {
		if root, ok := findManualRoot(wd); ok {
			return root, true
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return "", false
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	dir := filepath.Dir(exe)
	if strings.Contains(filepath.ToSlash(dir), "/go-build") {
		return "", false
	}
	return findManualRoot(dir)
}

// f2fWord matches the project name as its own word, so a title can drop it.
var f2fWord = regexp.MustCompile(`(?i)(^|[\s(])f2f([\s)]|$)`)

// listManual returns the guides under root, including those in docs subdirectories,
// grouped by audience and sorted by the title shown in the menu.
// lang picks the labels used when a file's heading is only the project name,
// and the names of the menu sections.
func listManual(root, lang string) ([]manualDoc, error) {
	var out []manualDoc
	for _, name := range readmeOrder {
		full := filepath.Join(root, name)
		if !manualFileOK(full) {
			continue
		}
		out = append(out, manualDoc{ID: name, Title: manualDisplayTitle(full, name, lang)})
	}
	if full := filepath.Join(root, "LICENSE"); manualFileOK(full) {
		out = append(out, manualDoc{ID: "LICENSE", Title: manualDisplayTitle(full, "LICENSE", lang)})
	}
	docsDir := filepath.Join(root, "docs")
	err := filepath.WalkDir(docsDir, func(full string, ent os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if ent.IsDir() {
			// Archives stay on disk, outside the Documentation menu.
			if full != docsDir && ent.Name() == "archives" && filepath.Dir(full) == docsDir {
				return filepath.SkipDir
			}
			return nil
		}
		name := ent.Name()
		if !strings.HasSuffix(strings.ToLower(name), ".md") {
			return nil
		}
		if !manualFileOK(full) {
			return nil
		}
		rel, relErr := filepath.Rel(root, full)
		if relErr != nil {
			return relErr
		}
		id := filepath.ToSlash(rel)
		out = append(out, manualDoc{ID: id, Title: manualDisplayTitle(full, id, lang)})
		return nil
	})
	if err != nil {
		if len(out) == 0 {
			return nil, err
		}
		finishManual(out, lang)
		return out, nil
	}
	finishManual(out, lang)
	return out, nil
}

// finishManual assigns each guide its menu section and sorts the list.
func finishManual(docs []manualDoc, lang string) {
	for i := range docs {
		docs[i].Group = manualGroup(docs[i].ID)
		docs[i].GroupLabel = manualGroupLabel(docs[i].Group, lang)
	}
	sortManual(docs)
}

// manualGroup returns the menu section for a guide id.
// Root introductions and the license share the presentation section.
// A path outside the known audience folders goes to other.
func manualGroup(id string) string {
	switch id {
	case "README.md", "README-FR.md", "README-EN.md", "LICENSE":
		return "presentation"
	}
	switch {
	case strings.HasPrefix(id, "docs/utilisateurs/"):
		return "utilisateurs"
	case strings.HasPrefix(id, "docs/moderateurs/"):
		return "moderateurs"
	case strings.HasPrefix(id, "docs/administrateurs/"):
		return "administrateurs"
	case strings.HasPrefix(id, "docs/architecture/"):
		return "architecture"
	case strings.HasPrefix(id, "docs/developpement/"):
		return "developpement"
	default:
		return "other"
	}
}

// manualGroupLabel is the localized name of a Documentation menu section.
func manualGroupLabel(group, lang string) string {
	switch group {
	case "presentation":
		return i18n.T(lang, "docs_group_presentation")
	case "utilisateurs":
		return i18n.T(lang, "docs_group_users")
	case "moderateurs":
		return i18n.T(lang, "docs_group_moderators")
	case "administrateurs":
		return i18n.T(lang, "docs_group_admins")
	case "architecture":
		return i18n.T(lang, "docs_group_architecture")
	case "developpement":
		return i18n.T(lang, "docs_group_development")
	default:
		return i18n.T(lang, "docs_group_other")
	}
}

// manualGroupRank is the menu position of a section. An unknown section sorts last.
func manualGroupRank(group string) int {
	for i, name := range manualGroupOrder {
		if name == group {
			return i
		}
	}
	return len(manualGroupOrder)
}

// sortManual orders the documentation menu by section, then by title.
// Accents and case do not move an entry. The same title keeps a stable file order.
func sortManual(docs []manualDoc) {
	sort.Slice(docs, func(i, j int) bool {
		gi, gj := manualGroupRank(docs[i].Group), manualGroupRank(docs[j].Group)
		if gi != gj {
			return gi < gj
		}
		ki, kj := manualSortKey(docs[i].Title), manualSortKey(docs[j].Title)
		if ki != kj {
			return ki < kj
		}
		if docs[i].Title != docs[j].Title {
			return docs[i].Title < docs[j].Title
		}
		return docs[i].ID < docs[j].ID
	})
}

// manualSortKey folds a menu title so alphabetical order follows the base letters.
// é is treated as e, so Présentation stays with the P guides. An apostrophe is kept.
func manualSortKey(title string) string {
	var b strings.Builder
	b.Grow(len(title))
	for _, r := range strings.ToLower(title) {
		switch r {
		case 'à', 'â', 'ä', 'á':
			r = 'a'
		case 'ç':
			r = 'c'
		case 'é', 'è', 'ê', 'ë':
			r = 'e'
		case 'î', 'ï', 'í':
			r = 'i'
		case 'ô', 'ö', 'ó':
			r = 'o'
		case 'ù', 'û', 'ü', 'ú':
			r = 'u'
		case 'œ':
			b.WriteString("oe")
			continue
		case 'æ':
			b.WriteString("ae")
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// manualDisplayTitle is the menu label: the first heading without a redundant
// project name. The three introductions share the heading "f2f", so they use
// a language-specific label instead.
func manualDisplayTitle(path, id, lang string) string {
	return manualLabel(manualTitle(path, ""), id, lang)
}

// manualLabel turns a heading into the menu label for id.
func manualLabel(heading, id, lang string) string {
	cleaned := stripProjectName(heading)
	switch id {
	case "README-FR.md":
		if cleaned == "" {
			return i18n.T(lang, "docs_readme_fr")
		}
		return cleaned + " (" + i18n.T(lang, "docs_lang_fr") + ")"
	case "README-EN.md":
		if cleaned == "" {
			return i18n.T(lang, "docs_readme_en")
		}
		return cleaned + " (" + i18n.T(lang, "docs_lang_en") + ")"
	case "README.md":
		if cleaned == "" {
			return i18n.T(lang, "docs_readme")
		}
		return cleaned
	case "LICENSE":
		return i18n.T(lang, "docs_license")
	default:
		if cleaned != "" {
			return cleaned
		}
		return id
	}
}

// stripProjectName removes the standalone word "f2f" and collapses spaces.
func stripProjectName(title string) string {
	title = strings.TrimSpace(title)
	for {
		next := strings.TrimSpace(f2fWord.ReplaceAllString(title, "$1$2"))
		next = strings.Join(strings.Fields(next), " ")
		if next == title {
			return strings.Trim(title, " -—–")
		}
		title = next
	}
}

// manualTitle returns the first Markdown heading, or fallback when there is none.
func manualTitle(path, fallback string) string {
	f, err := os.Open(path)
	if err != nil {
		return fallback
	}
	defer f.Close()
	buf := make([]byte, 8192)
	n, _ := f.Read(buf)
	return manualTitleText(string(buf[:n]), fallback)
}

// manualTitleText returns the first Markdown heading in src, or fallback.
func manualTitleText(src, fallback string) string {
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "# ") {
			title := strings.TrimSpace(strings.TrimPrefix(line, "# "))
			if title != "" {
				return title
			}
		}
	}
	return fallback
}

// manualFileOK reports a regular file small enough to render in the Documentation tab.
func manualFileOK(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() <= maxManualBytes
}

// manualPage reports a guide the Documentation tab may open.
// Markdown stays under its relative path. The license is only the root file LICENSE.
func manualPage(id string) bool {
	if id == "LICENSE" {
		return true
	}
	return strings.HasSuffix(strings.ToLower(id), ".md")
}

// cleanManualID keeps a relative guide path and rejects absolute paths and "..".
func cleanManualID(id string) (string, bool) {
	if id == "" || strings.ContainsRune(id, 0) {
		return "", false
	}
	cleaned := filepath.ToSlash(filepath.Clean(id))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "/") || strings.HasPrefix(cleaned, "../") {
		return "", false
	}
	if strings.Contains(cleaned, ":") {
		return "", false
	}
	if !manualPage(cleaned) {
		return "", false
	}
	return cleaned, true
}

// resolveManual returns the file for id when it is on the scanned allowlist
// and, after symlink resolution, still inside root.
func resolveManual(root, id string) (string, error) {
	cleaned, ok := cleanManualID(id)
	if !ok {
		return "", errManualDenied
	}
	list, err := listManual(root, "")
	if err != nil {
		return "", err
	}
	allowed := false
	for _, doc := range list {
		if doc.ID == cleaned {
			allowed = true
			break
		}
	}
	if !allowed {
		return "", errManualDenied
	}
	full := filepath.Join(root, filepath.FromSlash(cleaned))
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		realRoot = root
	}
	real, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "", errManualDenied
	}
	rel, err := filepath.Rel(realRoot, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errManualDenied
	}
	return real, nil
}

// renderManual turns one allowlisted guide into an HTML fragment.
func renderManual(root, id string) (string, error) {
	full, err := resolveManual(root, id)
	if err != nil {
		return "", err
	}
	f, err := os.Open(full)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxManualBytes {
		return "", errManualDenied
	}
	src, err := io.ReadAll(io.LimitReader(f, maxManualBytes))
	if err != nil {
		return "", err
	}
	allowed := map[string]bool{}
	if list, err := listManual(root, ""); err == nil {
		for _, doc := range list {
			allowed[doc.ID] = true
		}
	}
	return renderManualSource(id, src, allowed)
}

// equalsLine reports a paragraph whose only text is three or more '='.
// A title followed by that line is already a heading, so it is left alone.
// The text is not logged.
func equalsLine(n ast.Node, src []byte) bool {
	p, ok := n.(*ast.Paragraph)
	if !ok || p.ChildCount() != 1 {
		return false
	}
	chunk, ok := p.FirstChild().(*ast.Text)
	if !ok || chunk.SoftLineBreak() {
		return false
	}
	raw := strings.TrimSpace(string(chunk.Segment.Value(src)))
	if len(raw) < 3 {
		return false
	}
	for _, r := range raw {
		if r != '=' {
			return false
		}
	}
	return true
}

// promoteEqualsRules turns a standalone line of '=' into a horizontal rule.
// Chats and the wall do the same. A setext title stays a heading.
func promoteEqualsRules(doc ast.Node, src []byte) {
	var found []ast.Node
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering && equalsLine(n, src) {
			found = append(found, n)
		}
		return ast.WalkContinue, nil
	})
	for _, n := range found {
		parent := n.Parent()
		if parent == nil {
			continue
		}
		parent.InsertBefore(parent, n, ast.NewThematicBreak())
		parent.RemoveChild(parent, n)
	}
}

// renderManualSource turns guide markdown into an HTML fragment.
// Relative links that stay on the allowlist open inside the Documentation tab.
func renderManualSource(id string, src []byte, allowed map[string]bool) (string, error) {
	reader := text.NewReader(src)
	parsed := manualMD.Parser().Parse(reader)
	promoteEqualsRules(parsed, src)
	_ = ast.Walk(parsed, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		link, ok := n.(*ast.Link)
		if !ok {
			return ast.WalkContinue, nil
		}
		target, ok := manualLinkTarget(id, string(link.Destination), allowed)
		if !ok {
			return ast.WalkContinue, nil
		}
		// href stays a fragment so a click does not leave the local page.
		// data-doc is the allowlisted id the Documentation tab opens.
		link.Destination = []byte("#")
		link.SetAttributeString("data-doc", target)
		return ast.WalkContinue, nil
	})
	var buf bytes.Buffer
	if err := manualMD.Renderer().Render(&buf, src, parsed); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// manualLinkTarget resolves a relative Markdown link against the document
// that contains it. External URLs and paths outside the allowlist are refused.
func manualLinkTarget(fromID, dest string, allowed map[string]bool) (string, bool) {
	dest = strings.TrimSpace(dest)
	if dest == "" || strings.Contains(dest, "://") || strings.HasPrefix(dest, "//") || strings.HasPrefix(dest, "#") || strings.HasPrefix(strings.ToLower(dest), "mailto:") {
		return "", false
	}
	if i := strings.IndexAny(dest, "?#"); i >= 0 {
		dest = dest[:i]
	}
	dest = strings.TrimSpace(dest)
	if dest == "" || strings.ContainsRune(dest, 0) {
		return "", false
	}
	base := path.Dir(filepath.ToSlash(fromID))
	if base == "." {
		base = ""
	}
	joined := path.Clean(path.Join(base, filepath.ToSlash(dest)))
	if joined == "." || joined == ".." || strings.HasPrefix(joined, "/") || strings.HasPrefix(joined, "../") {
		return "", false
	}
	if !manualPage(joined) {
		return "", false
	}
	if !allowed[joined] {
		return "", false
	}
	return joined, true
}

// listEmbeddedManual lists the guides compiled into the client.
// It is used when no documentation directory sits beside the process.
func listEmbeddedManual(lang string) ([]manualDoc, error) {
	var out []manualDoc
	for _, id := range guides.IDs() {
		text, ok := guides.Read(id)
		if !ok {
			continue
		}
		out = append(out, manualDoc{ID: id, Title: manualLabel(manualTitleText(text, ""), id, lang)})
	}
	if len(out) == 0 {
		return nil, errManualDenied
	}
	finishManual(out, lang)
	return out, nil
}

// renderEmbeddedManual renders one compiled guide.
func renderEmbeddedManual(id string) (string, error) {
	cleaned, ok := cleanManualID(id)
	if !ok {
		return "", errManualDenied
	}
	allowed := map[string]bool{}
	found := false
	for _, each := range guides.IDs() {
		allowed[each] = true
		if each == cleaned {
			found = true
		}
	}
	if !found {
		return "", errManualDenied
	}
	text, ok := guides.Read(cleaned)
	if !ok {
		return "", errManualDenied
	}
	return renderManualSource(cleaned, []byte(text), allowed)
}

// handleManual serves the guide list, or one rendered guide when id is set.
// Files beside the process win. The copy compiled into the client is the fallback,
// so the tab still works when the program is installed without the repository.
func (c *Client) handleManual(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	root, onDisk := manualRoot()
	id := r.URL.Query().Get("id")
	if id == "" {
		c.mu.RLock()
		lang := c.config.Language
		c.mu.RUnlock()
		var list []manualDoc
		var err error
		if onDisk {
			list, err = listManual(root, lang)
		} else {
			list, err = listEmbeddedManual(lang)
		}
		if err != nil {
			http.Error(w, "unavailable", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(list)
		return
	}
	var html string
	var err error
	if onDisk {
		html, err = renderManual(root, id)
	} else {
		html, err = renderEmbeddedManual(id)
	}
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write([]byte(html))
}
