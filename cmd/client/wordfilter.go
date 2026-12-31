package main

import (
	"net/http"

	"f2f/internal/client"
)

// refreshWordFilters reloads, for every joined community, the moderator's word-list choice.
// A failed read leaves the previous choice in place. An empty override follows the server flag.
func (c *Client) refreshWordFilters() {
	if !c.serverWorkAllowed() {
		return
	}
	c.mu.RLock()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	server := c.config.ServerURL
	generation := c.configGeneration
	c.mu.RUnlock()
	for _, comm := range comms {
		if comm.ID == "" {
			continue
		}
		id := comm.ID
		view, err := client.GetWordFilter(server, id, c.identity, comm.Secret)
		if err != nil {
			continue
		}
		c.mu.Lock()
		if !c.communityRequestCurrentLocked(comm, server, generation) {
			c.mu.Unlock()
			continue
		}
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
	if err := decodeJSON(r, 4096, &req); err != nil || req.ID == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	c.mu.RLock()
	comm, joined := c.communityByID(req.ID)
	server := c.config.ServerURL
	generation := c.configGeneration
	c.mu.RUnlock()
	if !joined {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := client.SetWordFilter(server, req.ID, req.Enabled, c.identity); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	mode := "off"
	if req.Enabled {
		mode = "on"
	}
	c.mu.Lock()
	if !c.communityRequestCurrentLocked(comm, server, generation) {
		c.mu.Unlock()
		http.Error(w, "community configuration changed", http.StatusConflict)
		return
	}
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
