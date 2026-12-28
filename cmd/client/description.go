package main

import "net/http"

// handleDescription saves the local profile description and announces the
// updated profile to connected peers. The text is validated before it is
// persisted or included in a PROFILE frame.
func (c *Client) handleDescription(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Description string `json:"description"`
	}
	if err := decodeJSON(r, 16<<10, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	description, ok := cleanProfileDescription(req.Description)
	if !ok {
		http.Error(w, "description refusée", http.StatusBadRequest)
		return
	}
	c.mu.Lock()
	c.config.Description = description
	c.mu.Unlock()
	if err := c.saveConfig(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	go c.announceProfile()
	w.WriteHeader(http.StatusNoContent)
}
