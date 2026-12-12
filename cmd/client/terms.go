package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// maxTermsRunes matches the server cap. A larger body is ignored so the
// client never asks the user to accept text the server would not publish.
const maxTermsRunes = 8000

// termsDigest is the hex SHA-256 of the terms text, the same value the server
// puts in terms_sha256. The client stores that hash once the user accepts.
func termsDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// noteTerms remembers the terms published by the server.
// hash is the hex SHA-256 from /v1/info. An empty hash clears the text.
// The body is fetched only when the hash changes, and only kept when it
// hashes to that value, so a failed or swapped response does not block the UI
// on wording the user has not actually read. Config is not written here.
func (c *Client) noteTerms(server, hash string) {
	hash = strings.ToLower(strings.TrimSpace(hash))
	if hash != "" && len(hash) != 64 {
		return
	}
	c.mu.RLock()
	prevHash := c.termsHash
	prevText := c.termsText
	c.mu.RUnlock()
	if hash == prevHash && (hash == "" || prevText != "") {
		return
	}
	if hash == "" {
		c.mu.Lock()
		c.termsHash = ""
		c.termsText = ""
		c.mu.Unlock()
		return
	}
	text, ok := fetchTerms(server)
	if !ok || termsDigest(text) != hash {
		return
	}
	c.mu.Lock()
	c.termsHash = hash
	c.termsText = text
	c.mu.Unlock()
}

// fetchTerms reads GET /v1/terms. A non-2xx response, an empty body, or a
// text longer than maxTermsRunes is a miss. The text is not logged.
func fetchTerms(server string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(server, "/")+"/v1/terms", nil)
	if err != nil {
		return "", false
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", false
	}
	var body struct {
		Text string `json:"text"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&body) != nil {
		return "", false
	}
	if strings.TrimSpace(body.Text) == "" || utf8.RuneCountInString(body.Text) > maxTermsRunes {
		return "", false
	}
	return body.Text, true
}

// termsPending reports that this client has read a published text whose hash
// is not the one stored in the config. The caller must hold c.mu.
func (c *Client) termsPending() bool {
	return c.termsHash != "" && c.termsText != "" && c.config.TermsAccepted != c.termsHash
}

// handleTermsAccept stores the hash of the terms currently on screen.
// It refuses when there is nothing to accept, or when the text no longer
// matches the announced hash. The text itself is not written to the config.
func (c *Client) handleTermsAccept(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	c.mu.Lock()
	hash := c.termsHash
	text := c.termsText
	if hash == "" || text == "" || termsDigest(text) != hash {
		c.mu.Unlock()
		http.Error(w, "no terms", http.StatusConflict)
		return
	}
	prev := c.config.TermsAccepted
	c.config.TermsAccepted = hash
	err := c.writeConfig()
	if err != nil {
		c.config.TermsAccepted = prev
	}
	c.mu.Unlock()
	if err != nil {
		http.Error(w, "save", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
