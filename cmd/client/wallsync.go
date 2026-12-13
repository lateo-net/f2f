package main

// bumpWallRev records that the local wall no longer matches the last server copy.
// The caller holds c.mu.
func (c *Client) bumpWallRev(id string) {
	if c.wallRev == nil {
		c.wallRev = map[string]uint64{}
	}
	c.wallRev[id]++
}

// alignWallServer marks the wall on screen as the copy just read from the server.
// The caller holds c.mu.
func (c *Client) alignWallServer(id string) {
	if c.wallAck == nil {
		c.wallAck = map[string]uint64{}
	}
	if c.wallUp == nil {
		c.wallUp = map[string]bool{}
	}
	if c.wallSeen == nil {
		c.wallSeen = map[string]bool{}
	}
	c.wallAck[id] = c.wallRev[id]
	c.wallUp[id] = true
	c.wallSeen[id] = true
}

// noteWallMiss records a failed download of the latest page.
// An older-page failure leaves the previous dot alone: the messages on screen may still match.
// Unlike a late upload, this always drops the green state: the server was not reached.
func (c *Client) noteWallMiss(id string, offset int) {
	if offset != 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.wallSeen == nil {
		c.wallSeen = map[string]bool{}
	}
	if c.wallUp == nil {
		c.wallUp = map[string]bool{}
	}
	c.wallSeen[id] = true
	c.wallUp[id] = false
}

// beginWallPush counts one upload and returns the revision it is sending.
func (c *Client) beginWallPush(id string) uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.wallPushN == nil {
		c.wallPushN = map[string]int{}
	}
	c.wallPushN[id]++
	return c.wallRev[id]
}

// endWallPush drops one in-flight upload. The dot can leave amber only after this.
func (c *Client) endWallPush(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.wallPushN != nil && c.wallPushN[id] > 0 {
		c.wallPushN[id]--
	}
}

// finishWallExchange records one finished upload.
// Success remembers the hash of the chain tip but does not turn the dot green:
// a later download must see that same tip. A newer local edit keeps the previous hash.
// A failure does not wipe a newer success.
func (c *Client) finishWallExchange(id string, rev uint64, sum [32]byte, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.wallAck == nil {
		c.wallAck = map[string]uint64{}
	}
	if c.wallUp == nil {
		c.wallUp = map[string]bool{}
	}
	if c.wallSeen == nil {
		c.wallSeen = map[string]bool{}
	}
	c.wallSeen[id] = true
	if ok && c.wallRev[id] == rev {
		if c.wallSentRev == nil {
			c.wallSentRev = map[string]uint64{}
		}
		if c.wallSentSum == nil {
			c.wallSentSum = map[string][32]byte{}
		}
		c.wallSentRev[id] = rev
		c.wallSentSum[id] = sum
		c.wallUp[id] = true
		return
	}
	if ok {
		return
	}
	if c.wallAck[id] == c.wallRev[id] && c.wallUp[id] {
		return
	}
	c.wallUp[id] = false
}

// keepServerWall reports whether a downloaded blob may replace the wall on screen.
// The caller holds c.mu. A pending local edit stays until the blob is the one just uploaded.
func (c *Client) keepServerWall(id string, sum [32]byte) bool {
	if c.wallRev[id] == c.wallAck[id] {
		return true
	}
	if c.wallSentRev == nil || c.wallSentRev[id] != c.wallRev[id] || c.wallSentSum == nil {
		return false
	}
	sent, ok := c.wallSentSum[id]
	return ok && sent == sum
}

// wallLinkState is the dot for each joined community: idle, wait, ok, or off.
// The caller already holds c.mu.
// idle: never compared. wait: a transfer is running, or a local edit is not confirmed yet.
// ok: the wall on screen is the last successful exchange. off: that exchange failed.
func (c *Client) wallLinkState() map[string]string {
	out := map[string]string{}
	for _, comm := range c.config.Communities {
		id := comm.ID
		if id == "" {
			continue
		}
		loading := c.wallLoading != nil && c.wallLoading[id]
		pushing := c.wallPushN != nil && c.wallPushN[id] > 0
		if loading || pushing {
			out[id] = "wait"
			continue
		}
		rev := c.wallRev[id]
		ack := c.wallAck[id]
		seen := c.wallSeen != nil && c.wallSeen[id]
		up := c.wallUp != nil && c.wallUp[id]
		if rev != ack {
			if seen && !up {
				out[id] = "off"
			} else {
				out[id] = "wait"
			}
			continue
		}
		switch {
		case !seen:
			out[id] = "idle"
		case up:
			out[id] = "ok"
		default:
			out[id] = "off"
		}
	}
	return out
}
