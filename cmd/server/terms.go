package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"
)

// maxTermsRunes is the cap on the public terms text.
// A longer paste is ignored at startup so the info page stays small.
const maxTermsRunes = 8000

// defaultTerms is the short text used when the config file omits "terms".
// An explicit empty string disables the terms. The wording stays plain:
// no legal formula, and the body is never written to the logs.
const defaultTerms = `f2f sert à échanger avec des personnes que tu connais.

Le mur et les fichiers sont chiffrés avec le secret de la communauté. Le serveur ne peut pas les lire.

Tu choisis ce que tu publies et ce que tu partages. Ne partage pas de secrets (clefs, jetons, documents sensibles).

Reste respectueux et tolérant. N'essaie pas de tout casser : ce n'est pas une place pour un hooligan.

Accepter signifie que tu as lu ce texte.`

// prepareTerms normalizes the configured terms and returns the public text
// plus the hex SHA-256 of that text. Newlines become \n and NUL bytes are dropped.
// More than maxTermsRunes comes back empty with tooLong set, and the body is not logged.
// An empty result means this server publishes no terms.
func prepareTerms(raw string) (text, hash string, tooLong bool) {
	text = strings.ReplaceAll(raw, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.ReplaceAll(text, "\x00", "")
	text = strings.TrimSpace(text)
	if text == "" {
		return "", "", false
	}
	if utf8.RuneCountInString(text) > maxTermsRunes {
		return "", "", true
	}
	sum := sha256.Sum256([]byte(text))
	return text, hex.EncodeToString(sum[:]), false
}

// handleTerms returns the public terms text. No authentication: a new user
// must be able to read them before joining. The body is not logged.
func (s *Server) handleTerms(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"text": s.terms})
}
