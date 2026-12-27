package main

import (
	"strings"
	"testing"
)

// TestReportWallRefusesOwnMessage checks that a member cannot flag a message they wrote.
func TestReportWallRefusesOwnMessage(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.Communities = []CommunityConfig{{ID: "cid", Name: "community"}}
	c.wall["cid"] = []ChatMsg{
		{From: c.identity.ID, Text: "mine", TS: 1},
		{From: "other-peer", Text: "theirs", TS: 2},
	}
	if err := c.reportWallMessage("cid", 1); err == nil {
		t.Fatal("own message should be refused")
	}
	if c.wall["cid"][0].Reported || c.wall["cid"][0].Reports != 0 {
		t.Fatalf("own message was marked: %+v", c.wall["cid"][0])
	}
	if err := c.reportWallMessage("cid", 2); err != nil {
		t.Fatal(err)
	}
	if !c.wall["cid"][1].Reported || c.wall["cid"][1].Reports != 1 {
		t.Fatalf("other message: %+v", c.wall["cid"][1])
	}
	if !strings.Contains(homePage, "m.from === state.self") {
		t.Fatal("the wall should hide Report on the author's own messages")
	}
}
