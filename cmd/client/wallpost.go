package main

import (
	"net/http"
	"strconv"

	"f2f/internal/client"
)

// refreshWallPosts reloads, for every joined community, whether members may publish.
// A failed read leaves the previous flag in place.
func (c *Client) refreshWallPosts() {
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
		view, err := client.GetWallPost(server, id, c.identity, comm.Secret)
		if err != nil {
			continue
		}
		c.mu.Lock()
		if !c.communityRequestCurrentLocked(comm, server, generation) {
			// The response belongs to the configuration snapshot used for the
			// request. Do not resurrect policy state after a leave or a rejoin.
			c.mu.Unlock()
			continue
		}
		if c.wallModOnly == nil {
			c.wallModOnly = map[string]bool{}
		}
		if c.wallAuthor == nil {
			c.wallAuthor = map[string]string{}
		}
		c.wallModOnly[id] = view.ModOnly
		c.wallAuthor[id] = view.Creator
		if c.wallBanned == nil {
			c.wallBanned = map[string]bool{}
		}
		if c.wallBannedPeers == nil {
			c.wallBannedPeers = map[string][]string{}
		}
		c.wallBanned[id] = view.Blocked
		c.wallBannedPeers[id] = append([]string(nil), view.BlockedPeers...)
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
		ID          string `json:"id"`
		ModOnly     bool   `json:"mod_only"`
		RestorePeer string `json:"restore_peer"`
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
	var err error
	if req.RestorePeer != "" {
		err = client.RestoreWallPoster(server, req.ID, req.RestorePeer, c.identity)
	} else {
		err = client.SetWallPost(server, req.ID, req.ModOnly, c.identity)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.RestorePeer != "" {
		c.refreshWallPosts()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	c.mu.Lock()
	if !c.communityRequestCurrentLocked(comm, server, generation) {
		c.mu.Unlock()
		http.Error(w, "community configuration changed", http.StatusConflict)
		return
	}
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
	if c.creatorOf != nil && c.creatorOf[communityID] {
		return false
	}
	return (c.wallModOnly != nil && c.wallModOnly[communityID]) || (c.wallBanned != nil && c.wallBanned[communityID])
}

// markWallBanned updates this client's local restriction after a ban verdict.
func (c *Client) markWallBanned(communityID string) {
	c.mu.Lock()
	if c.wallBanned == nil {
		c.wallBanned = map[string]bool{}
	}
	c.wallBanned[communityID] = true
	c.mu.Unlock()
}

// markWallBannedForConfig applies a review verdict only while the requesting
// community configuration is still current. The check and write share c.mu.
func (c *Client) markWallBannedForConfig(comm CommunityConfig, server string, generation uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.communityRequestCurrentLocked(comm, server, generation) {
		return false
	}
	if c.wallBanned == nil {
		c.wallBanned = map[string]bool{}
	}
	c.wallBanned[comm.ID] = true
	return true
}

// isWallBanned reports only the individual posting revocation, not a moderator-only wall.
func (c *Client) isWallBanned(communityID string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.wallBanned != nil && c.wallBanned[communityID]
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

// wallBannedState reports which community walls currently block this client.
func (c *Client) wallBannedState() map[string]bool {
	out := map[string]bool{}
	for _, comm := range c.config.Communities {
		if c.wallBanned != nil && c.wallBanned[comm.ID] {
			out[comm.ID] = true
		}
	}
	return out
}

// wallBannedPeersState returns a copy of the server-provided restricted peer ids.
func (c *Client) wallBannedPeersState() map[string][]string {
	out := map[string][]string{}
	for cid, peers := range c.wallBannedPeers {
		out[cid] = append([]string(nil), peers...)
	}
	return out
}
