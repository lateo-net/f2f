package main

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"

	"f2f/internal/client"
)

// workflowWallText is the wall line for one forge notice.
// A notice that already carries the marker is not marked twice.
func workflowWallText(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	if strings.HasPrefix(text, "⚙ ") {
		return text
	}
	return "⚙ " + text
}

// hookPublicURL is the address a workflow posts to.
// The token is the secret. It is not the community secret.
func hookPublicURL(serverURL, token string) string {
	if token == "" || serverURL == "" {
		return ""
	}
	return strings.TrimRight(serverURL, "/") + "/v1/hook/" + token
}

// pullWorkflowHooks publishes queued forge notices on the encrypted wall.
// Only a community this peer moderates is polled. The server deletes a notice
// when it is returned, so a crash before postWall drops it.
func (c *Client) pullWorkflowHooks() {
	if c == nil || !c.hookPulling.CompareAndSwap(false, true) {
		return
	}
	defer c.hookPulling.Store(false)
	c.mu.RLock()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	server := c.config.ServerURL
	creators := map[string]bool{}
	for id, yes := range c.creatorOf {
		if yes {
			creators[id] = true
		}
	}
	c.mu.RUnlock()
	var forget []string
	for _, comm := range comms {
		if comm.ID == "" || !creators[comm.ID] {
			continue
		}
		view, err := client.HookAction(server, comm.ID, "pull", c.identity)
		if err != nil {
			continue
		}
		c.mu.Lock()
		if c.hookOn == nil {
			c.hookOn = map[string]bool{}
		}
		c.hookOn[comm.ID] = view.Enabled
		c.mu.Unlock()
		if !view.Enabled {
			forget = append(forget, comm.ID)
		}
		for _, ev := range view.Events {
			text := workflowWallText(ev)
			if text == "" {
				continue
			}
			if err := c.postWall(comm.ID, text); err != nil {
				log.Printf("workflow hook %s: %v", hookShortID(comm.ID), err)
			}
		}
	}
	if len(forget) == 0 {
		return
	}
	c.mu.Lock()
	changed := false
	for _, id := range forget {
		if c.config.HookTokens[id] != "" {
			delete(c.config.HookTokens, id)
			changed = true
		}
	}
	c.mu.Unlock()
	if !changed {
		return
	}
	if err := c.saveConfig(); err != nil {
		log.Printf("workflow hook config: %v", err)
	}
}

// handleHook turns the local moderator buttons into a signed server call.
// on and rotate store the new token next to the community secret. off forgets it.
func (c *Client) handleHook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID     string `json:"id"`
		Action string `json:"action"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil || req.ID == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	action := map[string]string{"on": "enable", "off": "disable", "rotate": "rotate"}[req.Action]
	if action == "" || !c.hasCommunity(req.ID) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	c.mu.RLock()
	server := c.config.ServerURL
	c.mu.RUnlock()
	view, err := client.HookAction(server, req.ID, action, c.identity)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	token := view.Token
	enabled := view.Enabled
	if action == "disable" {
		token = ""
		enabled = false
	} else if token == "" {
		http.Error(w, "bad hook token", http.StatusBadGateway)
		return
	}
	if err := c.storeHook(req.ID, token, enabled, action != "disable"); err != nil {
		log.Printf("workflow hook config: %v", err)
	}
	c.mu.RLock()
	url := ""
	if c.config.HookTokens != nil {
		url = hookPublicURL(server, c.config.HookTokens[req.ID])
	}
	c.mu.RUnlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"enabled": url != "", "url": url})
}

// hasCommunity reports whether this client joined id.
func (c *Client) hasCommunity(id string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, comm := range c.config.Communities {
		if comm.ID == id {
			return true
		}
	}
	return false
}

// storeHook remembers the workflow token and whether the server still has one.
// markCreator is set when the server accepted an enable or rotate from this peer.
func (c *Client) storeHook(id, token string, enabled, markCreator bool) error {
	c.mu.Lock()
	if c.config.HookTokens == nil {
		c.config.HookTokens = map[string]string{}
	}
	if token == "" {
		delete(c.config.HookTokens, id)
	} else {
		c.config.HookTokens[id] = token
	}
	if c.hookOn == nil {
		c.hookOn = map[string]bool{}
	}
	c.hookOn[id] = enabled
	if markCreator {
		if c.creatorOf == nil {
			c.creatorOf = map[string]bool{}
		}
		c.creatorOf[id] = true
	}
	c.mu.Unlock()
	return c.saveConfig()
}

// hookState is the workflow panel for communities this peer moderates.
// The caller already holds c.mu. The URL is omitted when this computer has no token.
func (c *Client) hookState() map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, comm := range c.config.Communities {
		if c.creatorOf == nil || !c.creatorOf[comm.ID] {
			continue
		}
		token := ""
		if c.config.HookTokens != nil {
			token = c.config.HookTokens[comm.ID]
		}
		enabled := token != "" || (c.hookOn != nil && c.hookOn[comm.ID])
		entry := map[string]any{"enabled": enabled}
		if url := hookPublicURL(c.config.ServerURL, token); url != "" {
			entry["url"] = url
		}
		out[comm.ID] = entry
	}
	return out
}

func hookShortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
