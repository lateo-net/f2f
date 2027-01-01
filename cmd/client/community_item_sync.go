package main

import "f2f/internal/protocol"

// communityItemSyncScope keys the sync dot of one active poll or idea list.
func communityItemSyncScope(community, kind string) communityItemScope {
	return communityItemScope{Community: community, Kind: kind}
}

// communityJoinedLocked reports whether this client still belongs to community.
// The caller holds c.mu.
func (c *Client) communityJoinedLocked(community string) bool {
	for _, comm := range c.config.Communities {
		if comm.ID == community {
			return true
		}
	}
	return false
}

// beginCommunityItemSync marks one list as exchanging with the server.
// The matching endCommunityItemSync must run even when the exchange fails.
func (c *Client) beginCommunityItemSync(community, kind string) {
	if community == "" || !protocol.ValidCommunityItemKind(kind) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.communityItemSyncN == nil {
		c.communityItemSyncN = make(map[communityItemScope]int)
	}
	c.communityItemSyncN[communityItemSyncScope(community, kind)]++
}

// endCommunityItemSync records that one exchange has finished.
// The dot stays amber while another exchange for the same list is still running.
func (c *Client) endCommunityItemSync(community, kind string) {
	if community == "" || !protocol.ValidCommunityItemKind(kind) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	scope := communityItemSyncScope(community, kind)
	if c.communityItemSyncN[scope] > 0 {
		c.communityItemSyncN[scope]--
	}
}

// noteCommunityItemSync records the result of one finished list exchange.
// A community that has already been left is ignored, so a late response cannot
// recreate its dot. A nil error means the list on screen was read back.
func (c *Client) noteCommunityItemSync(community, kind string, err error) {
	if community == "" || !protocol.ValidCommunityItemKind(kind) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.communityJoinedLocked(community) {
		return
	}
	if c.communityItemSyncSeen == nil {
		c.communityItemSyncSeen = make(map[communityItemScope]bool)
	}
	if c.communityItemSyncUp == nil {
		c.communityItemSyncUp = make(map[communityItemScope]bool)
	}
	scope := communityItemSyncScope(community, kind)
	c.communityItemSyncSeen[scope] = true
	c.communityItemSyncUp[scope] = err == nil
}

// communityItemLinkState is the dot for each joined community and item kind.
// The caller already holds c.mu.
// idle: never compared. wait: an exchange is running. ok: the last exchange
// succeeded. off: the last exchange failed.
func (c *Client) communityItemLinkState() map[string]map[string]string {
	out := make(map[string]map[string]string)
	for _, comm := range c.config.Communities {
		if comm.ID == "" {
			continue
		}
		row := make(map[string]string, 2)
		for _, kind := range []string{protocol.CommunityItemPoll, protocol.CommunityItemIdea} {
			scope := communityItemSyncScope(comm.ID, kind)
			switch {
			case c.communityItemSyncN[scope] > 0:
				row[kind] = "wait"
			case !c.communityItemSyncSeen[scope]:
				row[kind] = "idle"
			case c.communityItemSyncUp[scope]:
				row[kind] = "ok"
			default:
				row[kind] = "off"
			}
		}
		out[comm.ID] = row
	}
	return out
}

// clearCommunityItemSyncLocked drops the sync dots of a community being left.
// The caller holds c.mu.
func (c *Client) clearCommunityItemSyncLocked(community string) {
	for _, kind := range []string{protocol.CommunityItemPoll, protocol.CommunityItemIdea} {
		scope := communityItemSyncScope(community, kind)
		delete(c.communityItemSyncN, scope)
		delete(c.communityItemSyncSeen, scope)
		delete(c.communityItemSyncUp, scope)
	}
}
