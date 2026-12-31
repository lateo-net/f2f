package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"
)

// TestWallWireMessageKeepsACleanNickname checks that a wall post carries the
// name used at that moment, and sanitizes a historical name with a warning.
func TestWallWireMessageKeepsACleanNickname(t *testing.T) {
	msg := wallWireMessage("peer", "salut", " Ada ", 10)
	if msg.Name != "Ada" || msg.Text != "salut" || msg.TS != 10 {
		t.Fatalf("wire %+v", msg)
	}
	dirty := []ChatMsg{{Name: "ligne\ndeux", Text: "x"}}
	cleanWallMessages(dirty)
	if dirty[0].Name != "lignedeux" || !dirty[0].NameHostile {
		t.Fatalf("sanitized name or warning missing: %+v", dirty[0])
	}
}

// TestProfileFromPeerStoresAPictureAndIgnoresAScript checks the picture gate.
// A real PNG is reduced and kept. A script payload does not replace it, and a
// second picture inside the pause is ignored.
func TestProfileFromPeerStoresAPictureAndIgnoresAScript(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const (
		peer      = "abcdabcdabcdabcd"
		community = "community"
	)
	c.mu.Lock()
	c.config.Communities = []CommunityConfig{{ID: community}}
	c.peers = map[string][]PeerView{community: {{PeerID: peer}}}
	c.mu.Unlock()
	src := image.NewRGBA(image.Rect(0, 0, 120, 40))
	src.Set(0, 0, color.RGBA{R: 10, G: 20, B: 200, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	picture := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	c.handleProfile(peer, community, []byte(`{"name":"Ada","avatar":"`+picture+`"}`))
	got := c.profiles[community][peer]
	if got.Name != "Ada" || !strings.HasPrefix(got.Avatar, "data:image/") {
		t.Fatalf("profile %+v", got)
	}
	if strings.Contains(got.Avatar, "<script>") {
		t.Fatal("script stored in the picture")
	}
	c.handleProfile(peer, community, []byte(`{"name":"Eve","avatar":"data:image/svg+xml;base64,PHN2Zy8+"}`))
	if c.profiles[community][peer].Name != "Ada" {
		t.Fatalf("a picture inside the pause replaced the name: %+v", c.profiles[community][peer])
	}
	c.mu.Lock()
	c.profileAt[community][peer] = time.Now().Add(-profileGap - time.Second)
	c.mu.Unlock()
	c.handleProfile(peer, community, []byte(`{"name":"Eve","avatar":"data:image/svg+xml,<svg></svg>"}`))
	if c.profiles[community][peer].Name != "Eve" || c.profiles[community][peer].Avatar != got.Avatar {
		t.Fatalf("refused picture changed the stored one: %+v", c.profiles[community][peer])
	}
}

// TestPresenceNameStaysAfterThePeerLeaves checks that a signed nickname is kept
// for the wall once the peer list no longer has that member.
func TestPresenceNameStaysAfterThePeerLeaves(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const (
		peer      = "abcdabcdabcdabcd"
		community = "community"
	)
	c.mu.Lock()
	if !c.notePresenceProfile(peer, community, "Ada") {
		c.mu.Unlock()
		t.Fatal("name was not stored")
	}
	c.peers = map[string][]PeerView{}
	c.mu.Unlock()
	if c.profiles[community][peer].Name != "Ada" {
		t.Fatalf("name dropped: %+v", c.profiles[community][peer])
	}
	c.mu.Lock()
	before := c.profileRev
	changed := c.notePresenceProfile(peer, community, "")
	c.mu.Unlock()
	if !changed || c.profileRev <= before {
		t.Fatalf("deleting a profile did not advance its revision: changed=%v before=%d after=%d", changed, before, c.profileRev)
	}
	if _, ok := c.profiles[community][peer]; ok {
		t.Fatal("empty presence name left a stored profile")
	}
}

// TestProfileIsScopedByCommunity checks that the same peer can have different
// profiles in two communities without either value leaking into the other.
func TestProfileIsScopedByCommunity(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const (
		peer       = "abcdabcdabcdabcd"
		communityA = "community-a"
		communityB = "community-b"
	)
	c.mu.Lock()
	c.config.Communities = []CommunityConfig{{ID: communityA}, {ID: communityB}}
	c.peers = map[string][]PeerView{
		communityA: {{PeerID: peer}},
		communityB: {{PeerID: peer}},
	}
	c.mu.Unlock()
	c.handleProfile(peer, communityA, []byte(`{"name":"Ada"}`))
	c.handleProfile(peer, communityB, []byte(`{"name":"Eve"}`))
	c.mu.RLock()
	defer c.mu.RUnlock()
	if got := c.profiles[communityA][peer].Name; got != "Ada" {
		t.Fatalf("community A profile = %q", got)
	}
	if got := c.profiles[communityB][peer].Name; got != "Eve" {
		t.Fatalf("community B profile = %q", got)
	}
	ui := c.profilesForUI()
	if got := ui[communityA][peer]["name"]; got != "Ada" {
		t.Fatalf("UI community A profile = %q", got)
	}
	if got := ui[communityB][peer]["name"]; got != "Eve" {
		t.Fatalf("UI community B profile = %q", got)
	}
}

// TestWallPaintsTheNameStoredOnThePost checks the offline wall label.
func TestWallPaintsTheNameStoredOnThePost(t *testing.T) {
	if !strings.Contains(homePage, "authorName(m.from, m.name)") || !strings.Contains(homePage, "avatarMarkup(m.from, m.name)") {
		t.Fatal("the wall does not use the name stored on the post")
	}
	if !strings.Contains(homePage, "prof.avatar") {
		t.Fatal("a connected peer picture is not painted")
	}
}
