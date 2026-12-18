package files

import (
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// sensitiveStems are credential-like words left out of the index and of search.
// Matching uses the stem plus one optional trailing "s", so the English plural
// is covered without listing it twice.
var sensitiveStems = []string{"secret", "credential", "token", "password", "passwd"}

// SensitiveFile reports whether name or path contains a credential-like word.
// The comparison is case-insensitive. The word must start after a character
// that is not a letter (or at the beginning) and must end at the end of the
// string, at a non-letter, or after one plural "s". A longer word such as
// secretary or tokenizer does not match, and neither does htpasswd, where a
// letter sits immediately before passwd.
func SensitiveFile(name, path string) bool {
	return hasSensitiveStem(name) || hasSensitiveStem(path)
}

// SensitiveMeta reports whether a catalog row must stay out of the index,
// of the copy sent to other members, and of search results. name is the map
// key when it can differ from the name stored in the row.
func SensitiveMeta(name string, meta FileMeta) bool {
	return SensitiveFile(name, meta.Path) || SensitiveFile(meta.Name, meta.Path)
}

// IndexSkip tells a directory walk to ignore a sensitive entry before the
// file is opened. Reading it would hash secret material for no reason.
// skipDir is set for a directory, including the share root. The caller must
// return filepath.SkipDir and must not mark those files as seen, so a later
// cleanup deletes a stale index row. skipFile is set for a file.
func IndexSkip(root, path string, info os.FileInfo) (skipDir, skipFile bool) {
	if info == nil {
		return false, false
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." {
		rel = ""
	}
	if !SensitiveFile(info.Name(), path) && !SensitiveFile(rel, "") {
		return false, false
	}
	if info.IsDir() {
		return true, false
	}
	return false, true
}

// hasSensitiveStem reports whether s contains one of sensitiveStems at a
// non-letter boundary, with at most one trailing plural s.
func hasSensitiveStem(s string) bool {
	if s == "" {
		return false
	}
	rs := []rune(strings.ToLower(s))
	for i := 0; i < len(rs); i++ {
		if i > 0 && unicode.IsLetter(rs[i-1]) {
			continue
		}
		for _, stem := range sensitiveStems {
			stemRunes := []rune(stem)
			if !hasRunePrefix(rs[i:], stemRunes) {
				continue
			}
			j := i + len(stemRunes)
			if j < len(rs) && rs[j] == 's' {
				j++
			}
			if j >= len(rs) || !unicode.IsLetter(rs[j]) {
				return true
			}
		}
	}
	return false
}

// hasRunePrefix reports whether s begins with prefix.
func hasRunePrefix(s, prefix []rune) bool {
	if len(s) < len(prefix) {
		return false
	}
	for i, r := range prefix {
		if s[i] != r {
			return false
		}
	}
	return true
}
