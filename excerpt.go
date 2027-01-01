package guides

import (
	"strings"
	"unicode"
)

// maxSectionRunes stops one replaced file from filling the prompt.
// A chapter of the guides in this repo is shorter, so it is sent whole.
const maxSectionRunes = 32768

// maxMatchRunes caps how much of the question is scanned for section words.
const maxMatchRunes = 500

// memberGuides are the texts a member may hear back from the assistant.
// The administrator guide stays out of the prompt: it describes the machine.
var memberGuides = []string{
	"docs/utilisateurs/USER-GUIDE.md",
	"docs/utilisateurs/COMMUNITIES.md",
	"docs/utilisateurs/FILES.md",
	"docs/utilisateurs/CHAT.md",
	"docs/utilisateurs/VOICE.md",
	"docs/utilisateurs/COMMUNITY-ITEMS.md",
	"docs/utilisateurs/INSTALL-CLIENT.md",
	"docs/moderateurs/WEBHOOKS.md",
}

// moderatorGuides are added only when the asker moderates the community.
var moderatorGuides = []string{
	"docs/moderateurs/MODERATOR-GUIDE.md",
	"docs/moderateurs/REPORTS.md",
	"docs/moderateurs/WALL-MODERATION.md",
}

// guideLabel is the name shown above an excerpt. It is not a file path.
var guideLabel = map[string]string{
	"docs/utilisateurs/USER-GUIDE.md":      "Guide utilisateur",
	"docs/utilisateurs/COMMUNITIES.md":     "Communautés",
	"docs/utilisateurs/FILES.md":           "Fichiers",
	"docs/utilisateurs/CHAT.md":            "Chat et mur",
	"docs/utilisateurs/VOICE.md":           "Appels vocaux",
	"docs/utilisateurs/COMMUNITY-ITEMS.md": "Community items",
	"docs/utilisateurs/INSTALL-CLIENT.md":  "Installation du client",
	"docs/moderateurs/WEBHOOKS.md":         "Webhooks",
	"docs/moderateurs/MODERATOR-GUIDE.md":  "Guide du modérateur",
	"docs/moderateurs/REPORTS.md":          "Signalements",
	"docs/moderateurs/WALL-MODERATION.md":  "Modération du mur",
}

// isModeratorGuide reports whether id is reserved for a community moderator.
func isModeratorGuide(id string) bool {
	for _, guide := range moderatorGuides {
		if guide == id {
			return true
		}
	}
	return false
}

// section is one heading and the text that follows it, up to the next heading.
type section struct {
	title string
	body  string
}

// guideHit is one section that shares words with the question.
type guideHit struct {
	label string
	section
	fromMod bool
	score   int
	index   int
}

// Excerpt returns up to two whole documentation sections that share words with question.
// moderator adds the moderator guides. An empty result means nothing matched.
// The question and the excerpt are not logged.
func Excerpt(question string, moderator bool) string {
	query := queryWords(question)
	if len(query) == 0 {
		return ""
	}
	ids := memberGuides
	if moderator {
		ids = append(append([]string{}, memberGuides...), moderatorGuides...)
	}
	var hits []guideHit
	index := 0
	for _, id := range ids {
		text, ok := Read(id)
		if !ok {
			continue
		}
		label := guideLabel[id]
		if label == "" {
			label = id
		}
		for _, sec := range splitSections(text) {
			score := sectionScore(query, sec)
			if score > 0 {
				hits = append(hits, guideHit{
					label: label, section: sec, fromMod: isModeratorGuide(id),
					score: score, index: index,
				})
			}
			index++
		}
	}
	chosen := chooseHits(hits, moderator)
	if len(chosen) == 0 {
		return ""
	}
	var b strings.Builder
	for _, h := range chosen {
		block := trimRunes("## "+h.label+" — "+h.title+"\n"+strings.TrimSpace(h.body), maxSectionRunes)
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(block)
	}
	return b.String()
}

// chooseHits keeps the two best sections.
// For a moderator, one of them is the best moderator-guide match when there is one,
// so a long member chapter cannot hide the moderator page.
func chooseHits(hits []guideHit, moderator bool) []guideHit {
	if len(hits) == 0 {
		return nil
	}
	sortHits(hits)
	if !moderator {
		if len(hits) > 2 {
			return hits[:2]
		}
		return hits
	}
	var modHit, memberHit *guideHit
	for i := range hits {
		if hits[i].fromMod && modHit == nil {
			h := hits[i]
			modHit = &h
			continue
		}
		if !hits[i].fromMod && memberHit == nil {
			h := hits[i]
			memberHit = &h
		}
	}
	var chosen []guideHit
	if modHit != nil {
		chosen = append(chosen, *modHit)
	}
	if memberHit != nil {
		chosen = append(chosen, *memberHit)
	}
	if len(chosen) == 1 {
		for _, h := range hits {
			if h.index == chosen[0].index {
				continue
			}
			chosen = append(chosen, h)
			break
		}
	}
	sortHits(chosen)
	return chosen
}

// sortHits orders by descending score, then by the original section order.
func sortHits(hits []guideHit) {
	for i := 1; i < len(hits); i++ {
		for j := i; j > 0; j-- {
			better := hits[j].score > hits[j-1].score || (hits[j].score == hits[j-1].score && hits[j].index < hits[j-1].index)
			if !better {
				break
			}
			hits[j], hits[j-1] = hits[j-1], hits[j]
		}
	}
}

// splitSections cuts markdown on headings from level 2 to 6. The title keeps
// the heading hierarchy, so a subsection is not confused with its parent.
// Empty sections are skipped, and fenced code blocks stay whole.
func splitSections(markdown string) []section {
	type heading struct {
		level int
		title string
	}
	var out []section
	var stack []heading
	var title string
	var b strings.Builder
	fence := false
	flush := func() {
		body := strings.TrimSpace(b.String())
		b.Reset()
		if body == "" {
			return
		}
		sectionTitle := title
		if sectionTitle == "" {
			sectionTitle = "Introduction"
		}
		out = append(out, section{title: sectionTitle, body: body})
	}
	for _, line := range strings.Split(markdown, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "```") {
			fence = !fence
			b.WriteString(line)
			b.WriteByte('\n')
			continue
		}
		level := 0
		for level < len(trim) && trim[level] == '#' {
			level++
		}
		isHeading := !fence && level >= 2 && level <= 6 && level < len(trim) && (trim[level] == ' ' || trim[level] == '\t')
		if isHeading {
			headingTitle := strings.TrimSpace(trim[level+1:])
			if headingTitle != "" {
				flush()
				for len(stack) > 0 && stack[len(stack)-1].level >= level {
					stack = stack[:len(stack)-1]
				}
				stack = append(stack, heading{level: level, title: headingTitle})
				parts := make([]string, len(stack))
				for i, h := range stack {
					parts[i] = h.title
				}
				title = strings.Join(parts, " — ")
				continue
			}
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	flush()
	return out
}

// queryWords keeps the meaningful words of the first part of the question.
// Short function words would match almost every section, so they are dropped.
func queryWords(question string) []string {
	question = trimRunes(question, maxMatchRunes)
	seen := map[string]bool{}
	var out []string
	for _, word := range foldWords(question) {
		if len([]rune(word)) < 3 || stopword(word) || seen[word] {
			continue
		}
		seen[word] = true
		out = append(out, word)
	}
	return out
}

// sectionScore weights a heading match above a body match.
// Each question word counts once, so a repeated word cannot dominate.
func sectionScore(query []string, sec section) int {
	title := map[string]bool{}
	body := map[string]bool{}
	for _, word := range foldWords(sec.title) {
		title[word] = true
	}
	for _, word := range foldWords(sec.body) {
		body[word] = true
	}
	score := 0
	for _, word := range query {
		switch {
		case title[word]:
			score += 3
		case body[word]:
			score++
		}
	}
	return score
}

// foldWords returns the lowercase letters of s, with accents folded.
func foldWords(s string) []string {
	return strings.FieldsFunc(fold(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// fold maps French accents to the base letter so a question and a heading match.
func fold(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range strings.ToLower(s) {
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

// stopword reports a function word that should not select a section.
func stopword(word string) bool {
	switch word {
	case "les", "des", "une", "que", "qui", "quoi", "dont", "est", "pas", "plus", "par", "sur", "dans", "pour", "avec", "sans", "son", "ses", "cette", "ces", "elle", "nous", "vous", "mon", "mes", "the", "and", "for", "with", "how", "what", "comment", "quand", "comme":
		return true
	default:
		return false
	}
}

// trimRunes keeps the first n runes of s and marks a cut.
func trimRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n < 1 {
		return ""
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
}
