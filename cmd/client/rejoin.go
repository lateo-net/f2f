package main

import (
	"fmt"

	"f2f/internal/client"
)

// rejoinCommunity sends a fresh presence for one community that is still joined.
// A 403 "not a member" uses this path so the original action can be retried
// once, without waiting for the next heartbeat. The community secret stays
// in this process.
func (c *Client) rejoinCommunity(communityID string) error {
	if c == nil || c.identity == nil || communityID == "" {
		return fmt.Errorf("community is not joined")
	}
	c.mu.RLock()
	comm, ok := c.communityByID(communityID)
	endpoint := advertisedListenAddr(c.config.ListenAddr)
	publicEndpoint := c.config.PublicEndpoint
	server := c.config.ServerURL
	name := c.config.Nickname
	generation := c.configGeneration
	themeGeneration := c.themeGeneration
	c.mu.RUnlock()
	if !ok {
		return fmt.Errorf("community is not joined")
	}
	if !c.serverWorkAllowed() {
		return fmt.Errorf("server unavailable")
	}
	reply, err := client.SendPresence(server, comm.ID, endpoint, publicEndpoint, name, c.identity, comm.Secret)
	if err != nil {
		if status, httpErr := client.HTTPStatus(err); httpErr {
			c.noteServerHTTPStatus(status)
		}
		c.invalidatePeerAdmissionForConfig(comm, server, generation)
		return err
	}
	c.mu.RLock()
	current := c.communityRequestCurrentLocked(comm, server, generation)
	c.mu.RUnlock()
	if !current {
		return fmt.Errorf("community configuration changed")
	}
	c.noteServerVersion(reply.Version)
	c.noteCommunityItemCounts(comm, server, generation, reply)
	if reply.Refresh != "" {
		c.noteIndexRefresh(server, generation, comm.ID, reply.Refresh)
	}
	c.noteWallRev(comm, server, generation, reply)
	c.noteSignal(comm, server, generation, reply)
	c.noteThemeRevForConfig(reply.ThemesRev, server, themeGeneration)
	return nil
}

// rejoinAfterServerReturn renews presence after the return spread.
// The immediate path is resumeServerWork, which waits for this peer's delay.
func (c *Client) rejoinAfterServerReturn() {
	c.resumeServerWork()
}
