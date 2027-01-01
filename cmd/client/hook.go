package main

import (
	"encoding/json"
	"fmt"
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
	if c == nil || !c.serverWorkAllowed() || !c.hookPulling.CompareAndSwap(false, true) {
		return
	}
	c.mu.RLock()
	hooksOff := c.hooksDisabled
	c.mu.RUnlock()
	if hooksOff {
		c.hookPulling.Store(false)
		return
	}
	defer c.hookPulling.Store(false)
	c.mu.RLock()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	server := c.config.ServerURL
	generation := c.configGeneration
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
		if !c.communityRequestCurrentLocked(comm, server, generation) || !c.creatorOf[comm.ID] {
			// A pull response is only usable for the moderator and community
			// configuration that requested it.
			c.mu.Unlock()
			continue
		}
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
			if err := c.postWallForConfig(comm, server, generation, text); err != nil {
				log.Printf("workflow hook %s: %v", hookShortID(comm.ID), err)
			}
		}
	}
	if len(forget) == 0 {
		return
	}
	c.mu.Lock()
	if !c.communitySnapshotCurrentLocked(comms, server, generation) {
		c.mu.Unlock()
		return
	}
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
	if err := decodeJSON(r, 4096, &req); err != nil || req.ID == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	action := map[string]string{"on": "enable", "off": "disable", "rotate": "rotate"}[req.Action]
	c.mu.RLock()
	comm, joined := c.communityByID(req.ID)
	server := c.config.ServerURL
	generation := c.configGeneration
	c.mu.RUnlock()
	if action == "" || !joined {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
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
	if err := c.storeHook(comm, server, generation, token, enabled, action != "disable"); err != nil {
		log.Printf("workflow hook config: %v", err)
		http.Error(w, "community configuration changed", http.StatusConflict)
		return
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
// The request snapshot must still be current: otherwise a late response could
// write a token into a community that was left or reconfigured in flight.
// markCreator is set when the server accepted an enable or rotate from this peer.
// The configuration write stays under c.mu so leave cannot interleave with it.
func (c *Client) storeHook(comm CommunityConfig, server string, generation uint64, token string, enabled, markCreator bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.communityRequestCurrentLocked(comm, server, generation) {
		return fmt.Errorf("community configuration changed")
	}
	id := comm.ID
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
	return c.writeConfig()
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
