package main

import (
	"encoding/base64"
	"log"
	"strings"

	"f2f/internal/client"
	"f2f/internal/session"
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
func (c *Client) noteWallRev(comm CommunityConfig, reply client.PresenceReply) {
	if !reply.WallRevSet || comm.ID == "" {
		return
	}
	c.mu.Lock()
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
	go c.syncWallRev(comm.ID, comm.Secret, reply.WallRev)
}

// syncWallRev downloads the wall and remembers rev when that download is the
// revision still announced. A newer announcement stays due for the next presence.
func (c *Client) syncWallRev(cid, secret, rev string) {
	if !c.syncWall(cid, secret, 0) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.wallSynced == nil {
		c.wallSynced = map[string]string{}
	}
	if c.wallAnnounced[cid] == rev {
		c.wallSynced[cid] = rev
	}
}

// noteThemeRev compares the announced theme revision with the last one read.
// The first announcement, and a later change, make the client read the
// versions and update the active theme when that theme moved. An empty
// revision is an older server, and nothing is polled for this.
// A read already running is left to finish. The latest announcement is kept
// and applied when that read ends, so a heartbeat does not start another read.
func (c *Client) noteThemeRev(rev string) {
	rev = strings.TrimSpace(rev)
	if rev == "" || len(rev) > 64 {
		return
	}
	c.mu.Lock()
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
	go c.applyThemeRev()
}

// applyThemeRev reads the theme versions after the server announced a change.
// The revision is remembered only when that read succeeds, so a failed read
// is tried again on the next announcement. A newer announcement that arrived
// during the read is compared before this pass ends.
func (c *Client) applyThemeRev() {
	for {
		c.mu.Lock()
		rev := c.themeRevWanted
		c.mu.Unlock()
		if !c.refreshActiveTemplate() {
			c.mu.Lock()
			c.themeRevBusy = false
			c.mu.Unlock()
			return
		}
		c.mu.Lock()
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
func (c *Client) noteSignal(comm CommunityConfig, reply client.PresenceReply) {
	if !reply.SignalSet || comm.ID == "" {
		return
	}
	c.mu.Lock()
	c.sawSignalHint = true
	if c.signalWait == nil {
		c.signalWait = map[string]bool{}
	}
	c.signalWait[comm.ID] = reply.Signal
	c.mu.Unlock()
	if reply.Signal {
		go c.pollCommunity(comm)
	}
}

// pollSignals reads signals for the joined communities.
// waitingOnly skips a community the server marked empty, once those flags
// have been seen. The slow pass uses waitingOnly false so a missed flag
// cannot leave a relay message queued forever.
func (c *Client) pollSignals(waitingOnly bool) {
	c.mu.RLock()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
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
		c.pollCommunity(comm)
	}
}

// pollCommunity drains one community's signal queue.
// A second call while the first is running returns. The server clears the
// queue on a successful read, so two overlapping reads would split it.
func (c *Client) pollCommunity(comm CommunityConfig) {
	c.mu.Lock()
	if c.signalBusy[comm.ID] {
		c.mu.Unlock()
		return
	}
	if c.signalBusy == nil {
		c.signalBusy = map[string]bool{}
	}
	c.signalBusy[comm.ID] = true
	server := c.config.ServerURL
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.signalBusy, comm.ID)
		c.mu.Unlock()
	}()
	msgs, err := client.PollSignals(server, comm.ID, c.identity)
	if err != nil {
		return
	}
	for _, m := range msgs {
		payload, _ := m["payload"].(string)
		if strings.HasPrefix(payload, "RELAY ") {
			from, _ := m["from"].(string)
			encoded := strings.TrimPrefix(payload, "RELAY ")
			ciphertext, decodeErr := base64.StdEncoding.DecodeString(encoded)
			if decodeErr != nil {
				log.Printf("invalid relay payload from %s", shortID(from))
				continue
			}
			plain, decryptErr := session.DecryptRelay(comm.Secret, comm.ID, ciphertext)
			if decryptErr != nil {
				log.Printf("could not decrypt relay payload from %s", shortID(from))
				continue
			}
			c.handleMessage(from, comm.ID, plain)
			continue
		}
		if len(payload) > 5 && payload[:5] == "DIAL " {
			endpoint := payload[5:]
			from, _ := m["from"].(string)
			log.Printf("received DIAL request to %s", endpoint)
			sec, err := client.DialPeer(endpoint, comm.Secret, c.identity, comm.ID)
			if err != nil {
				log.Printf("dial back failed: %v", err)
				c.mu.Lock()
				c.relayMode[from] = true
				if c.linkCommunity == nil {
					c.linkCommunity = map[string]string{}
				}
				c.linkCommunity[from] = comm.ID
				server := c.config.ServerURL
				c.mu.Unlock()
				go c.shareProfileWith(from, comm.ID, nil, server)
				continue
			}
			c.mu.Lock()
			c.conns[from] = sec
			delete(c.relayMode, from)
			if c.linkCommunity == nil {
				c.linkCommunity = map[string]string{}
			}
			c.linkCommunity[from] = comm.ID
			server := c.config.ServerURL
			c.mu.Unlock()
			go c.shareProfileWith(from, comm.ID, sec, server)
			go c.sendPendingChatToPeer(from)
			go c.resumePending()
			go c.messageLoop(sec, from, comm.ID)
		}
	}
}
