package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"f2f/internal/client"
)

// refreshWallPosts reloads, for every joined community, whether members may publish.
// A failed read leaves the previous flag in place.
func (c *Client) refreshWallPosts() {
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
		view, err := client.GetWallPost(server, id, c.identity)
		if err != nil {
			continue
		}
		c.mu.Lock()
		if c.wallModOnly == nil {
			c.wallModOnly = map[string]bool{}
		}
		if c.wallAuthor == nil {
			c.wallAuthor = map[string]string{}
		}
		c.wallModOnly[id] = view.ModOnly
		c.wallAuthor[id] = view.Creator
		c.mu.Unlock()
	}
}

// handleWallPost saves the checkbox for a community this client moderates.
func (c *Client) handleWallPost(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID      string `json:"id"`
		ModOnly bool   `json:"mod_only"`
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
	if err := client.SetWallPost(server, req.ID, req.ModOnly, c.identity); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	c.mu.Lock()
	if c.wallModOnly == nil {
		c.wallModOnly = map[string]bool{}
	}
	if c.wallAuthor == nil {
		c.wallAuthor = map[string]string{}
	}
	if c.creatorOf == nil {
		c.creatorOf = map[string]bool{}
	}
	c.wallModOnly[req.ID] = req.ModOnly
	c.wallAuthor[req.ID] = c.identity.ID
	c.creatorOf[req.ID] = true
	c.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// memberWallBlocked reports that this peer must not add a wall message.
// The moderator, including when relaying a forge notice, is not blocked.
func (c *Client) memberWallBlocked(communityID string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.wallModOnly == nil || !c.wallModOnly[communityID] {
		return false
	}
	return c.creatorOf == nil || !c.creatorOf[communityID]
}

// wallAuthorOf is the moderator peer id last read for this community.
func (c *Client) wallAuthorOf(communityID string) (string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.wallModOnly == nil || !c.wallModOnly[communityID] {
		return "", false
	}
	author := ""
	if c.wallAuthor != nil {
		author = c.wallAuthor[communityID]
	}
	return author, true
}

// keepModeratorPosts drops messages a member added after the wall was limited.
// A message already on the local wall stays, so older posts and their new reactions remain.
// A message from the moderator is always kept: that is also how a forge notice arrives.
func keepModeratorPosts(prev, next []ChatMsg, creator string) []ChatMsg {
	known := map[string]bool{}
	for _, m := range prev {
		known[wallMsgKey(m)] = true
	}
	out := make([]ChatMsg, 0, len(next))
	for _, m := range next {
		if creator != "" && m.From == creator {
			out = append(out, m)
			continue
		}
		if known[wallMsgKey(m)] {
			out = append(out, m)
		}
	}
	return out
}

// wallMsgKey identifies one post without its reactions, so a reaction does not look like a new message.
func wallMsgKey(m ChatMsg) string {
	return m.From + "\x00" + strconv.FormatInt(m.TS, 10) + "\x00" + m.Text
}

// wallModOnlyState is the flag painted for each joined community.
// The caller already holds c.mu.
func (c *Client) wallModOnlyState() map[string]bool {
	out := map[string]bool{}
	for _, comm := range c.config.Communities {
		if c.wallModOnly != nil && c.wallModOnly[comm.ID] {
			out[comm.ID] = true
		}
	}
	return out
}
