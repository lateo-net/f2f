package main

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"f2f/internal/client"
	"f2f/internal/protocol"
)

// maxLocalModPromptRunes matches the server cap on a community text rule.
const maxLocalModPromptRunes = protocol.MaxModPromptRunes

// communityPolicy is the last text rule read for one moderated community.
type communityPolicy struct {
	Level  string
	Prompt string
}

// refreshModPolicies reloads the text rule of every community this peer moderates.
// A failure leaves the previous copy in place. The prompt is not logged.
func (c *Client) refreshModPolicies() {
	if !c.serverWorkAllowed() {
		return
	}
	c.mu.RLock()
	var communities []CommunityConfig
	for _, comm := range c.config.Communities {
		if c.creatorOf[comm.ID] {
			communities = append(communities, comm)
		}
	}
	server := c.config.ServerURL
	generation := c.configGeneration
	c.mu.RUnlock()
	for _, comm := range communities {
		policy, err := client.GetCommunityMod(server, comm.ID, c.identity, comm.Secret)
		if err != nil {
			continue
		}
		c.mu.Lock()
		if !c.communityRequestCurrentLocked(comm, server, generation) || !c.creatorOf[comm.ID] {
			// The response may have finished after leave, a role transfer, or
			// another community configuration change.
			c.mu.Unlock()
			continue
		}
		if c.modPolicy == nil {
			c.modPolicy = map[string]communityPolicy{}
		}
		c.modPolicy[comm.ID] = communityPolicy{Level: policy.Level, Prompt: policy.Prompt}
		c.mu.Unlock()
	}
}

// handleModPolicy saves the text rule of one community this client moderates.
func (c *Client) handleModPolicy(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID     string `json:"id"`
		Level  string `json:"level"`
		Prompt string `json:"prompt"`
	}
	if err := decodeJSON(r, 16*1024, &req); err != nil || req.ID == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !validLocalModLevel(req.Level) || !utf8.ValidString(req.Prompt) || strings.ContainsRune(req.Prompt, 0) || utf8.RuneCountInString(req.Prompt) > maxLocalModPromptRunes {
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
	if err := client.SetCommunityMod(server, req.ID, req.Level, req.Prompt, c.identity); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	c.mu.Lock()
	if !c.communityRequestCurrentLocked(comm, server, generation) {
		c.mu.Unlock()
		http.Error(w, "community configuration changed", http.StatusConflict)
		return
	}
	if c.modPolicy == nil {
		c.modPolicy = map[string]communityPolicy{}
	}
	c.modPolicy[req.ID] = communityPolicy{Level: req.Level, Prompt: req.Prompt}
	if c.creatorOf == nil {
		c.creatorOf = map[string]bool{}
	}
	c.creatorOf[req.ID] = true
	c.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// validLocalModLevel mirrors the server allowlist.
func validLocalModLevel(level string) bool {
	return protocol.ValidModLevel(level)
}

// modPolicyState is the text rule shown for communities this peer moderates.
// The caller already holds c.mu.
func (c *Client) modPolicyState() map[string]map[string]string {
	out := map[string]map[string]string{}
	for _, comm := range c.config.Communities {
		if c.creatorOf == nil || !c.creatorOf[comm.ID] {
			continue
		}
		level, prompt := "off", ""
		if c.modPolicy != nil {
			if p, ok := c.modPolicy[comm.ID]; ok {
				if p.Level != "" {
					level = p.Level
				}
				prompt = p.Prompt
			}
		}
		out[comm.ID] = map[string]string{"level": level, "prompt": prompt}
	}
	return out
}
