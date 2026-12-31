package main

import (
	"encoding/base64"
	"log"
	"strings"
	"time"

	"f2f/internal/client"
)

// wallFetchDue reports whether the wall download should run.
// pending is a local post that still has to be flushed before the read.
func wallFetchDue(synced, announced string, pending bool) bool {
	return pending || synced != announced
}

// wallHintsSeen reports whether presence has carried a wall revision.
// Until then the timed download stays in place.
func (c *Client) wallHintsSeen() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.sawWallRev
}

// signalHintsSeen reports whether presence has carried the signal flag.
func (c *Client) signalHintsSeen() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.sawSignalHint
}

// noteWallRev downloads the wall when its revision changed or a local post
// is waiting. A download already in flight is left to finish. The revision
// is recorded only after that download succeeds and still matches.
func (c *Client) noteWallRev(comm CommunityConfig, server string, generation uint64, reply client.PresenceReply) {
	if !reply.WallRevSet || comm.ID == "" {
		return
	}
	c.mu.Lock()
	if !c.communityRequestCurrentLocked(comm, server, generation) {
		c.mu.Unlock()
		return
	}
	c.sawWallRev = true
	if c.wallAnnounced == nil {
		c.wallAnnounced = map[string]string{}
	}
	c.wallAnnounced[comm.ID] = reply.WallRev
	pending := len(c.wallQueue[comm.ID]) > 0
	loading := c.wallLoading != nil && c.wallLoading[comm.ID]
	due := wallFetchDue(c.wallSynced[comm.ID], reply.WallRev, pending)
	c.mu.Unlock()
	if !due || loading {
		return
	}
	go c.syncWallRev(comm, server, generation, reply.WallRev)
}

// syncWallRev downloads the wall and remembers rev when that download is the
// revision still announced. A newer announcement stays due for the next presence.
func (c *Client) syncWallRev(comm CommunityConfig, server string, generation uint64, rev string) {
	if !c.syncWallForConfig(comm, server, generation, 0) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.communityRequestCurrentLocked(comm, server, generation) || c.wallAnnounced[comm.ID] != rev {
		return
	}
	if c.wallSynced == nil {
		c.wallSynced = map[string]string{}
	}
	c.wallSynced[comm.ID] = rev
}

// themeConfigCurrentLocked reports whether server and generation still own the
// theme revision state. The caller holds c.mu.
func (c *Client) themeConfigCurrentLocked(server string, generation uint64) bool {
	return c.themeGeneration == generation && strings.TrimRight(c.config.ServerURL, "/") == strings.TrimRight(server, "/")
}

// resetThemeForServerLocked invalidates revision state when the server URL is
// replaced. An older applyThemeRev goroutine will then exit without clearing or
// publishing into the new server's state. The caller holds c.mu.
func (c *Client) resetThemeForServerLocked() {
	c.themeGeneration++
	c.themeServer = ""
	c.themeRevWanted = ""
	c.themeRev = ""
	c.sawThemeRev = false
	c.themeRevBusy = false
}

// noteThemeRev compares the announced theme revision with the last one read.
// The first announcement, and a later change, make the client read the
// versions and update the active theme when that theme moved. An empty
// revision is an older server, and nothing is polled for this.
// A read already running is left to finish. The latest announcement is kept
// and applied when that read ends, so a heartbeat does not start another read.
func (c *Client) noteThemeRev(rev string) {
	c.mu.RLock()
	server := strings.TrimRight(c.config.ServerURL, "/")
	generation := c.themeGeneration
	c.mu.RUnlock()
	c.noteThemeRevForConfig(rev, server, generation)
}

// noteThemeRevForConfig accepts a revision only for the server generation that
// produced it. This prevents a late presence/probe reply from starting a theme
// refresh against a different server.
func (c *Client) noteThemeRevForConfig(rev, server string, generation uint64) {
	rev = strings.TrimSpace(rev)
	server = strings.TrimRight(strings.TrimSpace(server), "/")
	if rev == "" || len(rev) > 64 || server == "" {
		return
	}
	c.mu.Lock()
	if !c.themeConfigCurrentLocked(server, generation) {
		c.mu.Unlock()
		return
	}
	c.themeServer = server
	c.themeRevWanted = rev
	same := c.sawThemeRev && c.themeRev == rev
	busy := c.themeRevBusy
	if same || busy {
		c.mu.Unlock()
		return
	}
	first := !c.themeRevLogged
	c.themeRevLogged = true
	c.themeRevBusy = true
	c.mu.Unlock()
	if first {
		log.Printf("template revision %s", rev)
	}
	go c.applyThemeRevForConfig(server, generation)
}

// applyThemeRevForConfig reads theme versions only while its server generation
// is current. A stale goroutine returns without touching the new generation's
// busy flag, revision, or active theme.
func (c *Client) applyThemeRevForConfig(server string, generation uint64) {
	for {
		if !c.serverWorkAllowed() {
			c.mu.Lock()
			if c.themeConfigCurrentLocked(server, generation) {
				c.themeRevBusy = false
			}
			c.mu.Unlock()
			return
		}
		c.mu.Lock()
		if !c.themeConfigCurrentLocked(server, generation) {
			c.mu.Unlock()
			return
		}
		rev := c.themeRevWanted
		c.mu.Unlock()
		if !c.refreshActiveTemplateForConfig(server, generation) {
			c.mu.Lock()
			if c.themeConfigCurrentLocked(server, generation) && c.themeRevWanted == rev {
				c.themeRevBusy = false
			}
			c.mu.Unlock()
			return
		}
		c.mu.Lock()
		if !c.themeConfigCurrentLocked(server, generation) {
			c.mu.Unlock()
			return
		}
		if c.themeRevWanted != rev {
			c.mu.Unlock()
			continue
		}
		c.themeRev = rev
		c.sawThemeRev = true
		c.themeRevBusy = false
		c.mu.Unlock()
		return
	}
}

// noteSignal remembers whether this community has a signal waiting.
// A rising flag starts one read. Further presence ticks do not stack reads.
func (c *Client) noteSignal(comm CommunityConfig, server string, generation uint64, reply client.PresenceReply) {
	if !reply.SignalSet || comm.ID == "" {
		return
	}
	c.mu.Lock()
	if !c.communityRequestCurrentLocked(comm, server, generation) {
		c.mu.Unlock()
		return
	}
	c.sawSignalHint = true
	if c.signalWait == nil {
		c.signalWait = map[string]bool{}
	}
	c.signalWait[comm.ID] = reply.Signal
	c.mu.Unlock()
	if reply.Signal {
		go c.pollCommunityForConfig(comm, server, generation)
	}
}

// pollSignals reads signals for the joined communities.
// waitingOnly skips a community the server marked empty, once those flags
// have been seen. The slow pass uses waitingOnly false so a missed flag
// cannot leave a relay message queued forever.
func (c *Client) pollSignals(waitingOnly bool) {
	if !c.serverWorkAllowed() {
		return
	}
	c.mu.RLock()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	server := c.config.ServerURL
	generation := c.configGeneration
	hints := c.sawSignalHint
	wait := make(map[string]bool, len(c.signalWait))
	for id, on := range c.signalWait {
		wait[id] = on
	}
	c.mu.RUnlock()
	for _, comm := range comms {
		if waitingOnly && hints && !wait[comm.ID] {
			continue
		}
		c.pollCommunityForConfig(comm, server, generation)
	}
}

// pollCommunity drains one community's signal queue.
// A second call while the first is running returns. The server clears the
// queue on a successful read, so two overlapping reads would split it.
func (c *Client) pollCommunity(comm CommunityConfig) {
	c.mu.RLock()
	current, joined := c.communityByID(comm.ID)
	server := c.config.ServerURL
	generation := c.configGeneration
	c.mu.RUnlock()
	if !joined || current.Name != comm.Name || current.Secret != comm.Secret {
		return
	}
	c.pollCommunityForConfig(comm, server, generation)
}

// pollCommunityForConfig drains signals only for the configuration that
// requested the read. Both the initial busy-state update and every subsequent
// network response are checked against that snapshot.
func (c *Client) pollCommunityForConfig(comm CommunityConfig, server string, generation uint64) {
	c.mu.Lock()
	if !c.communityRequestCurrentLocked(comm, server, generation) || c.signalBusy[comm.ID] {
		c.mu.Unlock()
		return
	}
	if c.signalBusy == nil {
		c.signalBusy = map[string]bool{}
	}
	c.signalBusy[comm.ID] = true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.signalBusy, comm.ID)
		c.mu.Unlock()
	}()
	msgs, err := client.PollSignals(server, comm.ID, c.identity, comm.Secret)
	if err != nil {
		return
	}
	c.mu.RLock()
	current := c.communityRequestCurrentLocked(comm, server, generation)
	c.mu.RUnlock()
	if !current {
		return
	}
	for _, m := range msgs {
		c.mu.RLock()
		current = c.communityRequestCurrentLocked(comm, server, generation)
		c.mu.RUnlock()
		if !current {
			return
		}
		payload, _ := m["payload"].(string)
		if strings.HasPrefix(payload, "RELAY ") {
			from, _ := m["from"].(string)
			encoded := strings.TrimPrefix(payload, "RELAY ")
			ciphertext, decodeErr := base64.StdEncoding.DecodeString(encoded)
			if decodeErr != nil {
				log.Printf("invalid relay payload from %s", shortID(from))
				continue
			}
			plain, decryptErr := decryptRelaySecrets(comm, ciphertext)
			if decryptErr != nil {
				log.Printf("could not decrypt relay payload from %s", shortID(from))
				continue
			}
			c.handleRelayMessage(from, comm.ID, plain)
			continue
		}
		if len(payload) > 5 && payload[:5] == "DIAL " {
			endpoint := payload[5:]
			from, _ := m["from"].(string)
			c.mu.RLock()
			// A DIAL signal can request a new session, so it needs the same
			// fresh-admission boundary as an automatic dial. Existing sessions
			// are not removed when this check fails.
			admitted := c.peerListOK[comm.ID] && c.peerAdmittedLocked(from, comm.ID)
			blocked := admitted && c.peerIncompatibleLocked(from, comm.ID)
			endpoints := []string{endpoint}
			if admitted && !blocked {
				for _, peer := range c.peers[comm.ID] {
					if peer.PeerID == from {
						if known := c.peerDialEndpointsLocked(peer); len(known) > 0 {
							endpoints = known
						}
						break
					}
				}
			}
			c.mu.RUnlock()
			if !admitted || blocked {
				continue
			}
			log.Printf("received DIAL request to %s", endpoint)
			sec, err := client.DialPeerEndpoints(endpoints, comm.Secret, c.identity, comm.ID, from)
			if err != nil {
				log.Printf("dial back failed: %v", err)
				c.mu.Lock()
				if !c.communityRequestCurrentLocked(comm, server, generation) {
					c.mu.Unlock()
					continue
				}
				if !c.peerListOK[comm.ID] {
					c.mu.Unlock()
					continue
				}
				if client.HandshakeMismatch(err) {
					c.noteDirectStopLocked(from, comm.ID)
					c.mu.Unlock()
					continue
				}
				healthy := c.noteDialFailureLocked(from, comm.ID)
				if !healthy {
					if c.dialRetryAt == nil {
						c.dialRetryAt = make(map[string]time.Time)
					}
					c.dialRetryAt[comm.ID+"|"+from] = time.Now().Add(heartbeatInterval)
				}
				c.mu.Unlock()
				if healthy {
					continue
				}
				go c.shareProfileWith(from, comm.ID, nil, server)
				continue
			}
			c.mu.Lock()
			if !c.communityRequestCurrentLocked(comm, server, generation) {
				c.mu.Unlock()
				sec.Close()
				continue
			}
			if !c.installAdmittedDirectConnLocked(from, comm.ID, sec) {
				c.mu.Unlock()
				sec.Close()
				continue
			}
			delete(c.dialRetryAt, comm.ID+"|"+from)
			c.mu.Unlock()
			go c.shareProfileWith(from, comm.ID, sec, server)
			go c.sendPendingChatToPeer(from)
			go c.resumePending()
			go c.messageLoop(sec, from, comm.ID)
		}
	}
}
