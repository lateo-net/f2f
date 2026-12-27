package main

import (
	"strings"
	"testing"
	"time"
)

// TestWallReactionToggle checks that one member counts once, a second click
// removes them, and an unknown emoji or an oversized list is refused.
func TestWallReactionToggle(t *testing.T) {
	peer := "0123456789abcdef"
	got, err := toggleReaction(nil, "lol", peer)
	if err != nil || len(got["lol"]) != 1 {
		t.Fatalf("add: %v %+v", err, got)
	}
	got, err = toggleReaction(got, "lol", peer)
	if err != nil || got != nil {
		t.Fatalf("remove: %v %+v", err, got)
	}
	if _, err := toggleReaction(nil, "<script>", peer); err != errReactionRefused {
		t.Fatalf("unknown emoji: %v", err)
	}
	full := map[string][]string{"smile": {}}
	for i := 0; i < maxWallReactionPeers; i++ {
		full["smile"] = append(full["smile"], strings.Repeat("ab", 8)+hexDigit(i))
	}
	if _, err := toggleReaction(full, "smile", peer); err != errReactionFull {
		t.Fatalf("cap: %v", err)
	}
	dirty := map[string][]string{"<b>": {peer}, "lol": {peer, peer, "nope"}, "smile": {peer}}
	clean := cleanReactions(dirty)
	if len(clean) != 1 || len(clean["lol"]) != 1 || clean["lol"][0] != peer || len(clean["smile"]) != 0 {
		t.Fatalf("clean: %+v", clean)
	}
	other := "fedcba9876543210"
	replaced, err := toggleReaction(map[string][]string{"lol": {peer}}, "smile", peer)
	if err != nil || len(replaced["lol"]) != 0 || len(replaced["smile"]) != 1 || replaced["smile"][0] != peer {
		t.Fatalf("replace: %v %+v", err, replaced)
	}
	both, err := toggleReaction(replaced, "heart", other)
	if err != nil || len(both["smile"]) != 1 || len(both["heart"]) != 1 {
		t.Fatalf("two members: %v %+v", err, both)
	}
	if !strings.Contains(homePage, `data-reaction="add"`) || !strings.Contains(homePage, "/wall-react") {
		t.Fatal("wall reaction control is missing")
	}
	for _, name := range wallEmojiNames {
		if !strings.Contains(homePage, "\n  "+name+":") {
			t.Fatalf("page is missing emoji %s", name)
		}
	}
}

// TestWallReactionCooldown checks that a second reaction in the same second is refused.
func TestWallReactionCooldown(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.Communities = []CommunityConfig{{ID: "cid", Name: "community"}}
	c.wall["cid"] = []ChatMsg{{From: "aaaaaaaaaaaaaaaa", Text: "salut", TS: 10}}
	prev := wallReactGap
	wallReactGap = time.Second
	t.Cleanup(func() { wallReactGap = prev })
	if err := c.reactWallMessage("cid", "lol", 10); err != nil {
		t.Fatal(err)
	}
	if err := c.reactWallMessage("cid", "smile", 10); err == nil {
		t.Fatal("second reaction should wait")
	}
	if len(c.wall["cid"][0].Reactions["lol"]) != 1 {
		t.Fatalf("reactions: %+v", c.wall["cid"][0].Reactions)
	}
}

// hexDigit builds a unique 16-character hex peer id from n.
func hexDigit(n int) string {
	const digits = "0123456789abcdef"
	b := []byte("0000000000000000")
	for i := len(b) - 1; n > 0 && i >= 0; i-- {
		b[i] = digits[n%16]
		n /= 16
	}
	return string(b)
}
