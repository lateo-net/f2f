package main

import (
	"encoding/json"
	"io"
	"net/http"

	"f2f/internal/client"
)

// refreshWordFilters reloads, for every joined community, the moderator's word-list choice.
// A failed read leaves the previous choice in place. An empty override follows the server flag.
func (c *Client) refreshWordFilters() {
	c.mu.RLock()
	ids := make([]string, 0, len(c.config.Communities))
	for _, comm := range c.config.Communities {
		if comm.ID != "" {
			ids = append(ids, comm.ID)
		}
	}
	server := c.config.ServerURL
	c.mu.RUnlock()
	for _, id := range ids {
		view, err := client.GetWordFilter(server, id, c.identity)
		if err != nil {
			continue
		}
		c.mu.Lock()
		c.noteWordFilter(id, view.Override)
		c.mu.Unlock()
	}
}

// noteWordFilter stores an explicit on or off. Anything else forgets the override.
// The caller holds c.mu.
func (c *Client) noteWordFilter(id, override string) {
	if override == "on" || override == "off" {
		if c.wordFilter == nil {
			c.wordFilter = map[string]string{}
		}
		c.wordFilter[id] = override
		return
	}
	if c.wordFilter != nil {
		delete(c.wordFilter, id)
	}
}

// handleWordFilter saves the checkbox for a community this client moderates.
func (c *Client) handleWordFilter(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID      string `json:"id"`
		Enabled bool   `json:"enabled"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil || req.ID == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !c.hasCommunity(req.ID) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	c.mu.RLock()
	server := c.config.ServerURL
	c.mu.RUnlock()
	if err := client.SetWordFilter(server, req.ID, req.Enabled, c.identity); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	mode := "off"
	if req.Enabled {
		mode = "on"
	}
	c.mu.Lock()
	c.noteWordFilter(req.ID, mode)
	c.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// wordsOn reports whether chat words are masked for this community.
// The caller holds c.mu. An explicit moderator choice wins over the server flag.
// An empty community follows the server flag only.
func (c *Client) wordsOn(communityID string) bool {
	if communityID != "" && c.wordFilter != nil {
		switch c.wordFilter[communityID] {
		case "on":
			return true
		case "off":
			return false
		}
	}
	return c.filterWords
}

// wordFilterState is the effective flag painted for each joined community.
// The caller already holds c.mu.
func (c *Client) wordFilterState() map[string]bool {
	out := map[string]bool{}
	for _, comm := range c.config.Communities {
		if comm.ID == "" {
			continue
		}
		out[comm.ID] = c.wordsOn(comm.ID)
	}
	return out
}
