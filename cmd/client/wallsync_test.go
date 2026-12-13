package main

import "testing"

// TestWallLinkDot checks the four colours: not yet compared, a local edit, a confirmed copy, a failed exchange.
func TestWallLinkDot(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const cid = "community-1"
	c.config.Communities = []CommunityConfig{{ID: cid, Name: "n", Secret: "s"}}
	if got := c.linkOf(cid); got != "idle" {
		t.Fatalf("before any exchange: %s", got)
	}
	c.mu.Lock()
	c.bumpWallRev(cid)
	c.mu.Unlock()
	if got := c.linkOf(cid); got != "wait" {
		t.Fatalf("local edit: %s", got)
	}
	c.mu.Lock()
	c.alignWallServer(cid)
	c.mu.Unlock()
	if got := c.linkOf(cid); got != "ok" {
		t.Fatalf("after a download: %s", got)
	}
	c.setWallLoading(cid, true)
	if got := c.linkOf(cid); got != "wait" {
		t.Fatalf("while loading: %s", got)
	}
	c.setWallLoading(cid, false)
	if got := c.linkOf(cid); got != "ok" {
		t.Fatalf("after loading: %s", got)
	}
	c.noteWallMiss(cid, 0)
	if got := c.linkOf(cid); got != "off" {
		t.Fatalf("failed exchange: %s", got)
	}
	c.noteWallMiss(cid, 50)
	c.mu.Lock()
	c.alignWallServer(cid)
	c.mu.Unlock()
	c.noteWallMiss(cid, 50)
	if got := c.linkOf(cid); got != "ok" {
		t.Fatalf("older page must not clear a good copy: %s", got)
	}
	c.mu.Lock()
	c.alignWallServer(cid)
	c.mu.Unlock()
	rev := c.beginWallPush(cid)
	if got := c.linkOf(cid); got != "wait" {
		t.Fatalf("while uploading: %s", got)
	}
	c.finishWallExchange(cid, rev, [32]byte{}, true)
	c.endWallPush(cid)
	if got := c.linkOf(cid); got != "ok" {
		t.Fatalf("upload of an already confirmed wall: %s", got)
	}
	c.mu.Lock()
	c.bumpWallRev(cid)
	rev = c.wallRev[cid]
	c.mu.Unlock()
	sum := [32]byte{9}
	c.finishWallExchange(cid, rev, sum, true)
	if got := c.linkOf(cid); got != "wait" {
		t.Fatalf("upload must stay amber until the server copy is read back: %s", got)
	}
	c.mu.Lock()
	if c.keepServerWall(cid, [32]byte{1}) {
		t.Fatal("a different blob must not replace the new message")
	}
	if !c.keepServerWall(cid, sum) {
		t.Fatal("the uploaded blob should be accepted")
	}
	c.alignWallServer(cid)
	c.mu.Unlock()
	if got := c.linkOf(cid); got != "ok" {
		t.Fatalf("after the matching download: %s", got)
	}
}

// linkOf reads one community dot. It takes the lock the UI snapshot already holds.
func (c *Client) linkOf(id string) string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.wallLinkState()[id]
}
