// Package filters masks banned words in chat text.
// Each file filters/badwords-<lang> is one list. Only the file that matches
// the interface language is applied: fr_FR uses badwords-fr, en_US uses badwords-en.
// The files are compiled into the client. A checkout that still has filters/
// on disk wins, so an edit applies on the next start without a rebuild.
// The embedded copies are the fallback.
package filters

import (
	"embed"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
)

const (
	listPrefix   = "badwords-"
	maxListBytes = 256 << 10
	maxPhraseLen = 6
	maxPhrases   = 5000
)

//go:embed badwords-*
var embedded embed.FS

// piece is one run of letters or one run of everything else.
// Letters form the words that can match. Spaces, digits and punctuation stay
// as gaps, so "connard" does not match inside "connaissance" and "2" does not
// glue itself to a word.
type piece struct {
	word bool
	raw  string
	fold string
}

// List is a set of banned words and phrases, already folded.
type List struct {
	phrases [][]string
}

var (
	once   sync.Once
	byLang map[string]*List
)

// Mask replaces banned words from the list of lang with ***.
// lang is an interface locale such as fr_FR or en_US. The suffix before '_'
// selects the file. An unknown or empty locale uses badwords-fr.
// A missing file leaves the text unchanged. An image marker ([[img:...]]) is left unchanged.
func Mask(lang, text string) string {
	return listFor(lang).apply(text)
}

// listFor returns the list compiled for this interface language.
// The filters directory on disk wins when this process can see it.
func listFor(lang string) *List {
	once.Do(func() {
		blobs := readNearby()
		if len(blobs) == 0 {
			blobs = readEmbedded()
		}
		byLang = map[string]*List{}
		for name, b := range blobs {
			byLang[strings.TrimPrefix(name, listPrefix)] = Parse(b)
		}
	})
	if l, ok := byLang[langSuffix(lang)]; ok {
		return l
	}
	return &List{}
}

// langSuffix is the language code in a locale, lowercased.
// fr_FR and an empty value select fr. en_US selects en.
func langSuffix(lang string) string {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if i := strings.IndexByte(lang, '_'); i >= 0 {
		lang = lang[:i]
	}
	if lang == "" {
		return "fr"
	}
	return lang
}

// Parse reads one term per line. A line of several words is one phrase.
// Blank lines and lines that start with # are ignored. Matching later
// ignores case and French accents.
func Parse(b []byte) *List {
	if len(b) > maxListBytes {
		b = b[:maxListBytes]
	}
	var phrases [][]string
	seen := map[string]bool{}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var words []string
		for _, p := range splitPieces(line) {
			if p.word {
				words = append(words, p.fold)
			}
		}
		if len(words) == 0 || len(words) > maxPhraseLen {
			continue
		}
		key := strings.Join(words, " ")
		if seen[key] {
			continue
		}
		seen[key] = true
		phrases = append(phrases, words)
		if len(phrases) >= maxPhrases {
			break
		}
	}
	return &List{phrases: phrases}
}

// apply masks prose and copies image markers through untouched.
func (l *List) apply(text string) string {
	if l == nil || len(l.phrases) == 0 || text == "" {
		return text
	}
	var b strings.Builder
	for {
		i := strings.Index(text, "[[img:")
		if i < 0 {
			b.WriteString(l.maskProse(text))
			return b.String()
		}
		b.WriteString(l.maskProse(text[:i]))
		rest := text[i:]
		j := strings.Index(rest, "]]")
		if j < 0 {
			b.WriteString(l.maskProse(rest))
			return b.String()
		}
		b.WriteString(rest[:j+2])
		text = rest[j+2:]
	}
}

// maskProse replaces the longest banned phrase at each word.
// Words between the first and the last of a phrase, including the spaces, go away together.
func (l *List) maskProse(s string) string {
	parts := splitPieces(s)
	var words []string
	var wordAt []int
	for i, p := range parts {
		if !p.word {
			continue
		}
		words = append(words, p.fold)
		wordAt = append(wordAt, i)
	}
	skip := map[int]bool{}
	start := map[int]bool{}
	for i := 0; i < len(words); {
		n := l.longest(words, i)
		if n == 0 {
			i++
			continue
		}
		from := wordAt[i]
		to := wordAt[i+n-1]
		start[from] = true
		for j := from; j <= to; j++ {
			skip[j] = true
		}
		i += n
	}
	var b strings.Builder
	for i, p := range parts {
		if start[i] {
			b.WriteString("***")
		}
		if skip[i] {
			continue
		}
		b.WriteString(p.raw)
	}
	return b.String()
}

// longest returns how many words match a banned phrase at i.
// Longer phrases win, so "fils de pute" is one mask and not three.
func (l *List) longest(words []string, i int) int {
	best := 0
	for _, ph := range l.phrases {
		n := len(ph)
		if n <= best || i+n > len(words) {
			continue
		}
		ok := true
		for k := 0; k < n; k++ {
			if words[i+k] != ph[k] {
				ok = false
				break
			}
		}
		if ok {
			best = n
		}
	}
	return best
}

// splitPieces cuts s into letter runs and the gaps between them.
func splitPieces(s string) []piece {
	var out []piece
	var cur strings.Builder
	word := false
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		p := piece{word: word, raw: cur.String()}
		if word {
			p.fold = foldWord(p.raw)
		}
		out = append(out, p)
		cur.Reset()
	}
	for _, r := range s {
		isWord := unicode.IsLetter(r)
		if cur.Len() > 0 && isWord != word {
			flush()
		}
		word = isWord
		cur.WriteRune(r)
	}
	flush()
	return out
}

// foldWord lowercases and strips French accents so "ENCULÉ" matches "encule".
func foldWord(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		b.WriteString(foldRune(r))
	}
	return b.String()
}

// foldRune maps one accented letter to its ASCII form. Other letters stay.
func foldRune(r rune) string {
	switch r {
	case 'à', 'á', 'â', 'ä', 'ã', 'å':
		return "a"
	case 'é', 'è', 'ê', 'ë':
		return "e"
	case 'ï', 'î', 'ì', 'í':
		return "i"
	case 'ô', 'ö', 'ò', 'ó', 'õ':
		return "o"
	case 'ù', 'û', 'ü', 'ú':
		return "u"
	case 'ç':
		return "c"
	case 'œ':
		return "oe"
	case 'æ':
		return "ae"
	case 'ÿ':
		return "y"
	default:
		return string(r)
	}
}

// readNearby loads every badwords-* file from a filters directory.
// It looks in the working directory, then in parent directories, then beside
// the executable. A go run binary lives under a temporary go-build directory
// and is ignored. The first directory that holds at least one list wins.
func readNearby() map[string][]byte {
	var dirs []string
	if wd, err := os.Getwd(); err == nil {
		dirs = append(dirs, wd)
		dir := wd
		for i := 0; i < 6; i++ {
			dirs = append(dirs, filepath.Join(dir, "filters"))
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		dir := filepath.Dir(exe)
		if !strings.Contains(filepath.ToSlash(dir), "/go-build") {
			dirs = append(dirs, dir, filepath.Join(dir, "filters"))
		}
	}
	for _, dir := range dirs {
		if blobs := readDir(dir); len(blobs) > 0 {
			return blobs
		}
	}
	return nil
}

// readDir returns the badwords-* files in dir, keyed by file name.
// A directory without those files is not a filters directory.
func readDir(dir string) map[string][]byte {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	blobs := map[string][]byte{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, listPrefix) {
			continue
		}
		b, ok := readListFile(filepath.Join(dir, name))
		if ok {
			blobs[name] = b
		}
	}
	if len(blobs) == 0 {
		return nil
	}
	return blobs
}

// readEmbedded returns the badwords-* files compiled into the binary, keyed by file name.
func readEmbedded() map[string][]byte {
	entries, err := fs.ReadDir(embedded, ".")
	if err != nil {
		return nil
	}
	blobs := map[string][]byte{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, listPrefix) {
			continue
		}
		b, err := embedded.ReadFile(name)
		if err != nil {
			continue
		}
		if len(b) > maxListBytes {
			b = b[:maxListBytes]
		}
		blobs[name] = b
	}
	if len(blobs) == 0 {
		return nil
	}
	return blobs
}

// readListFile reads one list, stopping at the parse cap.
// A longer file still counts as found: the extra bytes are dropped, not ignored in favor of the embedded copy.
func readListFile(path string) ([]byte, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxListBytes))
	if err != nil {
		return nil, false
	}
	return b, true
}
