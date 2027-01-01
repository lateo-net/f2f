package main

import (
	"errors"
	"strings"
	"testing"

	"f2f/internal/i18n"
	"f2f/internal/protocol"
)

// communityItemLinkOf reads one sync dot while holding the client lock.
func (c *Client) communityItemLinkOf(community, kind string) string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.communityItemLinkState()[community][kind]
}

// TestCommunityItemLinkDot checks the four colours: not yet compared, an
// exchange in flight, a confirmed list, and a failed exchange.
func TestCommunityItemLinkDot(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const cid = "community-1"
	c.config.Communities = []CommunityConfig{{ID: cid, Name: "n", Secret: "s"}}
	if got := c.communityItemLinkOf(cid, protocol.CommunityItemPoll); got != "idle" {
		t.Fatalf("before any exchange: %s", got)
	}
	c.beginCommunityItemSync(cid, protocol.CommunityItemPoll)
	if got := c.communityItemLinkOf(cid, protocol.CommunityItemPoll); got != "wait" {
		t.Fatalf("during an exchange: %s", got)
	}
	c.noteCommunityItemSync(cid, protocol.CommunityItemPoll, nil)
	c.endCommunityItemSync(cid, protocol.CommunityItemPoll)
	if got := c.communityItemLinkOf(cid, protocol.CommunityItemPoll); got != "ok" {
		t.Fatalf("after a successful read: %s", got)
	}
	if got := c.communityItemLinkOf(cid, protocol.CommunityItemIdea); got != "idle" {
		t.Fatalf("the idea list should stay separate: %s", got)
	}
	c.beginCommunityItemSync(cid, protocol.CommunityItemPoll)
	c.noteCommunityItemSync(cid, protocol.CommunityItemPoll, errors.New("server unavailable"))
	if got := c.communityItemLinkOf(cid, protocol.CommunityItemPoll); got != "wait" {
		t.Fatalf("a failure still in flight: %s", got)
	}
	c.endCommunityItemSync(cid, protocol.CommunityItemPoll)
	if got := c.communityItemLinkOf(cid, protocol.CommunityItemPoll); got != "off" {
		t.Fatalf("after a failed read: %s", got)
	}
}

// TestCommunityItemSyncDotsAreInThePage checks the poll and idea titles, the
// shared tooltip keys, and that a tab refresh paints the amber state at once.
func TestCommunityItemSyncDotsAreInThePage(t *testing.T) {
	for _, part := range []string{
		`id="polls-sync" class="sync-dot"`,
		`id="ideas-sync" class="sync-dot"`,
		`function paintCommunityItemSync`,
		`state.community_item_sync`,
		`community_item_sync_`,
		`communityItemRefreshWait`,
	} {
		if !strings.Contains(homePage, part) {
			t.Fatalf("home page missing %s", part)
		}
	}
	for _, lang := range []string{"fr_FR", "en_US"} {
		for _, key := range []string{"community_item_sync_ok", "community_item_sync_wait", "community_item_sync_off", "community_item_sync_idle"} {
			if i18n.T(lang, key) == key {
				t.Fatalf("%s missing %s", lang, key)
			}
		}
	}
}
