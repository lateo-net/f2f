package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManualRootListsAndRenders(t *testing.T) {
	root := t.TempDir()
	docs := filepath.Join(root, "docs", "utilisateurs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	guide := "# Guide\n\nBonjour <script>x</script>\n"
	if err := os.WriteFile(filepath.Join(docs, "USER-GUIDE.md"), []byte(guide), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "README-FR.md"), []byte("# Lisez-moi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !isManualRoot(root) {
		t.Fatal("expected a manual root")
	}
	found, ok := findManualRoot(filepath.Join(docs, "nested"))
	if !ok || found != root {
		t.Fatalf("findManualRoot = %q %v", found, ok)
	}
	list, err := listManual(root, "fr_FR")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != "README-FR.md" || list[0].Title != "Lisez-moi (français)" || list[0].Group != "presentation" {
		t.Fatalf("readme entry = %+v", list)
	}
	if list[1].ID != "docs/utilisateurs/USER-GUIDE.md" || list[1].Title != "Guide" || list[1].Group != "utilisateurs" {
		t.Fatalf("guide entry = %+v", list[1])
	}
	html, err := renderManual(root, "docs/utilisateurs/USER-GUIDE.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, "<h1>Guide</h1>") {
		t.Fatalf("heading missing: %s", html)
	}
	if strings.Contains(html, "<script>") {
		t.Fatalf("raw html was not escaped: %s", html)
	}
	tableDoc := "# Guide\n\n| Colonne | Rôle |\n| --- | --- |\n| protocole | endpoints |\n"
	if err := os.WriteFile(filepath.Join(docs, "USER-GUIDE.md"), []byte(tableDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	tableHTML, err := renderManual(root, "docs/utilisateurs/USER-GUIDE.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(tableHTML, "<table>") || !strings.Contains(tableHTML, "<td>protocole</td>") {
		t.Fatalf("table was not rendered: %s", tableHTML)
	}
	ruleDoc := "# Guide\n\nAvant\n\n---\n\nAprès ~~fini~~\n"
	if err := os.WriteFile(filepath.Join(docs, "USER-GUIDE.md"), []byte(ruleDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	ruleHTML, err := renderManual(root, "docs/utilisateurs/USER-GUIDE.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ruleHTML, "<hr>") || !strings.Contains(ruleHTML, "<del>fini</del>") {
		t.Fatalf("rule or strike was not rendered: %s", ruleHTML)
	}
	equalsDoc := "# Guide\n\nTitre\n=====\n\n=====\n"
	if err := os.WriteFile(filepath.Join(docs, "USER-GUIDE.md"), []byte(equalsDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	equalsHTML, err := renderManual(root, "docs/utilisateurs/USER-GUIDE.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(equalsHTML, "<h1>Titre</h1>") || !strings.Contains(equalsHTML, "<hr>") || strings.Contains(equalsHTML, "=====") {
		t.Fatalf("equals line was not rendered: %s", equalsHTML)
	}
	if _, err := renderManual(root, "../secret.md"); err == nil {
		t.Fatal("parent path was accepted")
	}
	if _, err := renderManual(root, "docs/missing.md"); err == nil {
		t.Fatal("unknown id was accepted")
	}
	if _, ok := cleanManualID("/etc/passwd.md"); ok {
		t.Fatal("absolute id was accepted")
	}
}

// TestDocsOpenOnReadme checks that the Documentation tab starts on README.md
// even though that file is not the first entry of its menu section.
func TestDocsOpenOnReadme(t *testing.T) {
	start := strings.Index(homePage, "async function loadDocs()")
	endRel := strings.Index(homePage[start:], "document.getElementById('docs-pick').addEventListener")
	if start < 0 || endRel < 0 {
		t.Fatal("loadDocs was not found")
	}
	body := homePage[start : start+endRel]
	pref := strings.Index(body, "var preferred = 'README.md';")
	load := strings.LastIndex(body, "loadDoc(sel.value)")
	if pref < 0 || load < pref {
		t.Fatal("README.md is not selected before the first guide is loaded")
	}
	if !strings.Contains(body, "<optgroup label=") || !strings.Contains(body, "d.group") {
		t.Fatal("documentation menu is not grouped by section")
	}
}

// TestDocsReturnToTheTop checks that changing a guide scrolls the window,
// and that the documentation panel offers a back-to-top control and the Home key.
func TestDocsReturnToTheTop(t *testing.T) {
	for _, want := range []string{
		`id="docs-top"`,
		`data-t="docs_top"`,
		`data-tip-key="docs_top_help"`,
		"function scrollDocsTop()",
		"window.scrollTo(0, 0)",
		"scrollDocsTop();",
		"ev.key !== 'Home'",
		"paintDocsTop()",
	} {
		if !strings.Contains(homePage, want) {
			t.Fatalf("documentation top control missing %q", want)
		}
	}
	start := strings.Index(homePage, "async function loadDoc(id)")
	end := strings.Index(homePage, "async function loadDocs()")
	if start < 0 || end < start {
		t.Fatal("loadDoc was not found")
	}
	body := homePage[start:end]
	if !strings.Contains(body, "scrollDocsTop()") {
		t.Fatal("loading a guide does not return to the top of the page")
	}
	if strings.Contains(body, "body.scrollTop") {
		t.Fatal("documentation still resets the article scroll instead of the window")
	}
}

// TestManualMenuIsGrouped checks the dropdown follows the audience folders,
// then the titles inside a section, with accents folded.
func TestManualMenuIsGrouped(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"README.md":                           "# f2f\n",
		"docs/utilisateurs/USER-GUIDE.md":     "# Guide utilisateur\n",
		"docs/architecture/PROTOCOL.md":       "# Protocole\n",
		"docs/utilisateurs/TEMPLATE-GUIDE.md": "# Guide d’élaboration\n",
		"docs/moderateurs/WEBHOOKS.md":        "# Webhooks de forge\n",
		"docs/administrateurs/ADMIN-GUIDE.md": "# Guide administrateur\n",
		"docs/developpement/BUILD.md":         "# Build\n",
	}
	for name, body := range files {
		full := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	list, err := listManual(root, "fr_FR")
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	var groups []string
	for _, doc := range list {
		titles = append(titles, doc.Title)
		groups = append(groups, doc.GroupLabel)
	}
	want := []string{"Présentation", "Guide d’élaboration", "Guide utilisateur", "Webhooks de forge", "Guide administrateur", "Protocole", "Build"}
	if strings.Join(titles, " | ") != strings.Join(want, " | ") {
		t.Fatalf("menu = %q", titles)
	}
	wantGroups := []string{"Présentation", "Utilisateurs", "Utilisateurs", "Modérateurs", "Administrateurs", "Architecture", "Développement"}
	if strings.Join(groups, " | ") != strings.Join(wantGroups, " | ") {
		t.Fatalf("groups = %q", groups)
	}
	en, err := listManual(root, "en_US")
	if err != nil {
		t.Fatal(err)
	}
	if len(en) == 0 || en[0].GroupLabel != "Overview" {
		t.Fatalf("english section = %+v", en)
	}
	if manualSortKey("Présentation") >= manualSortKey("Protocole") {
		t.Fatal("accented titles must sort with their base letter")
	}
}

// TestProjectManualMenuKeepsAudienceOrder checks the repository menu stays
// grouped, and that an archived guide stays out of it.
func TestProjectManualMenuKeepsAudienceOrder(t *testing.T) {
	root, ok := manualRoot()
	if !ok {
		t.Skip("project documentation is not beside this test")
	}
	list, err := listManual(root, "fr_FR")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	prev := -1
	for _, doc := range list {
		if strings.Contains(doc.ID, "/archives/") {
			t.Fatalf("archived guide listed: %s", doc.ID)
		}
		if doc.Group == "" || doc.GroupLabel == "" {
			t.Fatalf("ungrouped guide: %+v", doc)
		}
		rank := manualGroupRank(doc.Group)
		if rank < prev {
			t.Fatalf("section %s came after a later section", doc.Group)
		}
		prev = rank
		seen[doc.Group] = true
	}
	for _, group := range []string{"presentation", "utilisateurs", "moderateurs", "administrateurs", "architecture", "developpement"} {
		if !seen[group] {
			t.Fatalf("menu is missing section %s", group)
		}
	}
}

func TestManualTitlesAndLinks(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"README-FR.md":                        "# f2f\n\n[English](README-EN.md) [YOLO](LICENSE)\n",
		"README-EN.md":                        "# f2f\n\n[Français](README-FR.md)\n",
		"README.md":                           "# f2f\n",
		"LICENSE":                             "YOLO License\n\nDo whatever you want.\n",
		"docs/utilisateurs/USER-GUIDE.md":     "# Guide utilisateur f2f\n\nVoir [admin](../administrateurs/ADMIN-GUIDE.md) et [haut](../../README-FR.md).\n",
		"docs/administrateurs/ADMIN-GUIDE.md": "# Guide administrateur f2f\n\n[dehors](../../../secret.md)\n",
	}
	for name, body := range files {
		full := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	list, err := listManual(root, "fr_FR")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, doc := range list {
		got[doc.ID] = doc.Title
	}
	if got["README-FR.md"] != "Présentation (français)" || got["README-EN.md"] != "Présentation (anglais)" || got["README.md"] != "Présentation" {
		t.Fatalf("readme titles = %#v", got)
	}
	if got["docs/utilisateurs/USER-GUIDE.md"] != "Guide utilisateur" || got["docs/administrateurs/ADMIN-GUIDE.md"] != "Guide administrateur" {
		t.Fatalf("guide titles = %#v", got)
	}
	if got["LICENSE"] != "Licence" {
		t.Fatalf("license title = %q", got["LICENSE"])
	}
	en, err := listManual(root, "en_US")
	if err != nil {
		t.Fatal(err)
	}
	for _, doc := range en {
		if doc.ID == "LICENSE" && doc.Title != "License" {
			t.Fatalf("english license title = %q", doc.Title)
		}
	}
	readme, err := renderManual(root, "README-FR.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readme, `data-doc="LICENSE"`) || strings.Contains(readme, `href="LICENSE"`) {
		t.Fatalf("license link was not rewritten: %s", readme)
	}
	license, err := renderManual(root, "LICENSE")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(license, "YOLO License") {
		t.Fatalf("license text missing: %s", license)
	}
	if id, ok := cleanManualID("LICENSE"); !ok || id != "LICENSE" {
		t.Fatalf("LICENSE id = %q %v", id, ok)
	}
	for _, bad := range []string{"license", "LICENSE.txt", "docs/LICENSE", "../LICENSE"} {
		if _, ok := cleanManualID(bad); ok {
			t.Fatalf("id %q was accepted", bad)
		}
	}
	if id, ok := cleanManualID("docs/../LICENSE"); !ok || id != "LICENSE" {
		t.Fatalf("collapsed license id = %q %v", id, ok)
	}
	html, err := renderManual(root, "docs/utilisateurs/USER-GUIDE.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, `data-doc="docs/administrateurs/ADMIN-GUIDE.md"`) || !strings.Contains(html, `data-doc="README-FR.md"`) {
		t.Fatalf("relative links were not rewritten: %s", html)
	}
	if strings.Contains(html, `href="../administrateurs/ADMIN-GUIDE.md"`) || strings.Contains(html, `href="../../README-FR.md"`) {
		t.Fatalf("original markdown href survived: %s", html)
	}
	admin, err := renderManual(root, "docs/administrateurs/ADMIN-GUIDE.md")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(admin, "data-doc") {
		t.Fatalf("path outside the repo was linked: %s", admin)
	}
	if stripProjectName("Guide d’élaboration d’un template f2f") != "Guide d’élaboration d’un template" {
		t.Fatal("project name was not removed from the template guide title")
	}
}

// TestManualSkipsArchives checks that an archived guide stays off the Documentation menu.
func TestManualSkipsArchives(t *testing.T) {
	root := t.TempDir()
	guide := filepath.Join(root, "docs", "utilisateurs", "USER-GUIDE.md")
	archive := filepath.Join(root, "docs", "archives", "SHARED-HOSTING.md")
	if err := os.MkdirAll(filepath.Dir(guide), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(archive), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(guide, []byte("# Guide utilisateur\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archive, []byte("# Hébergement mutualisé\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	list, err := listManual(root, "fr_FR")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != "docs/utilisateurs/USER-GUIDE.md" || list[0].Group != "utilisateurs" {
		t.Fatalf("list = %+v", list)
	}
	if _, err := renderManual(root, "docs/archives/SHARED-HOSTING.md"); err == nil {
		t.Fatal("archived guide was opened from the menu")
	}
}

// TestEmbeddedManualWhenTheTreeIsMissing checks that the compiled guides
// still fill the Documentation tab when the process is not inside the repository.
func TestEmbeddedManualWhenTheTreeIsMissing(t *testing.T) {
	t.Chdir(t.TempDir())
	if _, ok := manualRoot(); ok {
		t.Fatal("a temporary directory should not be a manual root")
	}
	list, err := listEmbeddedManual("fr_FR")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, doc := range list {
		if doc.ID == "docs/utilisateurs/USER-GUIDE.md" && doc.Title == "Guide utilisateur" && doc.Group == "utilisateurs" && doc.GroupLabel == "Utilisateurs" {
			found = true
		}
	}
	if !found {
		t.Fatalf("embedded list = %+v", list)
	}
	html, err := renderEmbeddedManual("docs/utilisateurs/USER-GUIDE.md")
	if err != nil || !strings.Contains(html, "Guide utilisateur") {
		t.Fatalf("embedded render: %v %s", err, html)
	}
	if _, err := renderEmbeddedManual("../secret.md"); err == nil {
		t.Fatal("parent path was accepted")
	}
}
