package main

import (
	"strings"
	"testing"

	f2fclient "f2f/internal/client"
	"f2f/internal/protocol"
)

func TestCommunityItemPresenceCounts(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	cid := strings.Repeat("a", 64)
	comm := CommunityConfig{ID: cid, Name: "test", Secret: "a-test-community-secret"}
	c.config.Communities = []CommunityConfig{comm}
	c.config.ServerURL = "http://server"
	c.configGeneration = 1
	reply := f2fclient.PresenceReply{
		PollsCount: 3, PollsCountSet: true,
		IdeasCount: 2, IdeasCountSet: true,
	}
	c.noteCommunityItemCounts(comm, "http://server", 1, reply)
	if got := c.communityItemCounts[communityItemScope{Community: cid, Kind: protocol.CommunityItemPoll}]; got != 3 {
		t.Fatalf("poll count = %d", got)
	}
	if got := c.communityItemCounts[communityItemScope{Community: cid, Kind: protocol.CommunityItemIdea}]; got != 2 {
		t.Fatalf("idea count = %d", got)
	}
	state := c.communityItemState()[cid]
	if state["poll_count"] != 3 || state["idea_count"] != 2 {
		t.Fatalf("counts missing from UI state without full lists: %+v", state)
	}

	// Missing headers leave the previous values untouched.
	c.noteCommunityItemCounts(comm, "http://server", 1, f2fclient.PresenceReply{})
	if got := c.communityItemCounts[communityItemScope{Community: cid, Kind: protocol.CommunityItemPoll}]; got != 3 {
		t.Fatalf("count changed without a header: %d", got)
	}
}

func TestCommunityItemPresenceCountsRejectStaleConfiguration(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	cid := strings.Repeat("a", 64)
	comm := CommunityConfig{ID: cid, Name: "test", Secret: "a-test-community-secret"}
	c.config.Communities = []CommunityConfig{comm}
	c.config.ServerURL = "http://server"
	c.configGeneration = 1
	reply := f2fclient.PresenceReply{PollsCount: 9, PollsCountSet: true}
	c.noteCommunityItemCounts(comm, "http://server", 2, reply)
	if len(c.communityItemCounts) != 0 {
		t.Fatalf("stale presence changed counts: %+v", c.communityItemCounts)
	}
}
