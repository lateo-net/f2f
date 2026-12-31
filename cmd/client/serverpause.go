package main

import (
	"strconv"
	"time"
)

// serverReturnSpread is the window in which clients resume server calls after
// the server answers again. Each peer picks a stable delay inside this window.
const serverReturnSpread = 32 * time.Second

// serverWorkAllowed reports whether a background call to the server may run.
// Before the first probe, startup may still contact the server. After a failed
// probe, only the probe itself continues. After the server returns, calls wait
// for this peer's spread delay.
func (c *Client) serverWorkAllowed() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.serverWorkAllowedLocked(time.Now())
}

// serverWorkAllowedLocked is serverWorkAllowed for a caller that holds c.mu.
func (c *Client) serverWorkAllowedLocked(now time.Time) bool {
	if c.serverChecked.IsZero() {
		return true
	}
	if !c.serverOK {
		return false
	}
	return c.serverResumeAt.IsZero() || !now.Before(c.serverResumeAt)
}

// serverReturnDelay maps a peer id to a stable delay inside serverReturnSpread.
func serverReturnDelay(peerID string) time.Duration {
	if len(peerID) < 4 {
		return 0
	}
	n, err := strconv.ParseUint(peerID[:4], 16, 16)
	if err != nil {
		return 0
	}
	return time.Duration(n) * serverReturnSpread / 65536
}

// noteServerReturnLocked starts the spread window when the server answers again.
// The caller holds c.mu.
func (c *Client) noteServerReturnLocked(now time.Time) {
	delay := time.Duration(0)
	if c.identity != nil {
		delay = serverReturnDelay(c.identity.ID)
	}
	c.serverResumeGen++
	c.serverResumeAt = now.Add(delay)
}

// clearServerReturnLocked ends the spread window. The caller holds c.mu.
// The generation bump cancels a catch-up that is still waiting.
func (c *Client) clearServerReturnLocked() {
	c.serverResumeGen++
	c.serverResumeAt = time.Time{}
}

// noteServerListsReadyLocked ends the return window once every joined
// community has a fresh server list. The directory stays available until then.
// The caller holds c.mu.
func (c *Client) noteServerListsReadyLocked(now time.Time) {
	if c.serverResumeAt.IsZero() || !c.serverOK || now.Before(c.serverResumeAt) {
		return
	}
	for _, comm := range c.config.Communities {
		if comm.ID != "" && !c.peerListOK[comm.ID] {
			return
		}
	}
	c.serverResumeAt = time.Time{}
}

// resumeServerWork runs the deferred catch-up after the spread delay.
// A server that disappears again, or a newer return, cancels the catch-up.
func (c *Client) resumeServerWork() {
	c.mu.RLock()
	gen := c.serverResumeGen
	resumeAt := c.serverResumeAt
	c.mu.RUnlock()
	if wait := time.Until(resumeAt); wait > 0 {
		time.Sleep(wait)
	}
	c.mu.RLock()
	current := c.serverResumeGen == gen && c.serverOK && c.serverWorkAllowedLocked(time.Now())
	c.mu.RUnlock()
	if !current {
		return
	}

	// The probe is allowed during the spread. Theme and terms reads wait
	// until this peer's delay, then the same probe applies them.
	c.probeServer()
	c.mu.RLock()
	current = c.serverResumeGen == gen && c.serverWorkAllowedLocked(time.Now())
	c.mu.RUnlock()
	if !current {
		return
	}

	c.mu.Lock()
	pending := c.indexPushPending
	c.indexPushPending = false
	c.mu.Unlock()

	c.sendPresence(true)
	c.refreshModerator()
	c.rotateDueCommunities()
	c.refreshModPolicies()
	c.refreshWallPosts()
	c.refreshWordFilters()
	c.refreshPeers()
	c.retryChatDeliveries()
	c.syncAllWalls()
	c.pullWorkflowHooks()
	c.refreshAllCommunityItems()
	c.pollSignals(false)
	if pending {
		c.pushIndexes()
	}

	c.mu.Lock()
	if c.serverResumeGen == gen {
		c.noteServerListsReadyLocked(time.Now())
	}
	c.mu.Unlock()
}
