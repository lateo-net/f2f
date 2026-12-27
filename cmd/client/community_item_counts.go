package main

import (
	f2fclient "f2f/internal/client"
	"f2f/internal/protocol"
)

// noteCommunityItemCounts applies optional active-count metadata from an
// accepted presence response. It performs no network I/O: the server already
// computed the counts while handling that presence. The configuration and
// generation checks prevent a late response from repopulating a departed or
// replaced community.
func (c *Client) noteCommunityItemCounts(comm CommunityConfig, server string, generation uint64, reply f2fclient.PresenceReply) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.communityRequestCurrentLocked(comm, server, generation) {
		return
	}
	if c.communityItemCounts == nil {
		c.communityItemCounts = make(map[communityItemScope]int)
	}
	if reply.PollsCountSet {
		c.communityItemCounts[communityItemScope{Community: comm.ID, Kind: protocol.CommunityItemPoll}] = reply.PollsCount
		c.sawCommunityItemCounts = true
	}
	if reply.IdeasCountSet {
		c.communityItemCounts[communityItemScope{Community: comm.ID, Kind: protocol.CommunityItemIdea}] = reply.IdeasCount
		c.sawCommunityItemCounts = true
	}
}
