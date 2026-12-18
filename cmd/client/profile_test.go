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
// name used at that moment, and drops a name that contains a control character.
func TestWallWireMessageKeepsACleanNickname(t *testing.T) {
	msg := wallWireMessage("peer", "salut", " Ada ", 10)
	if msg.Name != "Ada" || msg.Text != "salut" || msg.TS != 10 {
		t.Fatalf("wire %+v", msg)
	}
	dirty := []ChatMsg{{Name: "ligne\ndeux", Text: "x"}}
	cleanWallMessages(dirty)
	if dirty[0].Name != "" {
		t.Fatalf("control name kept %q", dirty[0].Name)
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
	const peer = "abcdabcdabcdabcd"
	src := image.NewRGBA(image.Rect(0, 0, 120, 40))
	src.Set(0, 0, color.RGBA{R: 10, G: 20, B: 200, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	picture := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	c.handleProfile(peer, []byte(`{"name":"Ada","avatar":"`+picture+`"}`))
	got := c.profiles[peer]
	if got.Name != "Ada" || !strings.HasPrefix(got.Avatar, "data:image/") {
		t.Fatalf("profile %+v", got)
	}
	if strings.Contains(got.Avatar, "<script>") {
		t.Fatal("script stored in the picture")
	}
	c.handleProfile(peer, []byte(`{"name":"Eve","avatar":"data:image/svg+xml;base64,PHN2Zy8+"}`))
	if c.profiles[peer].Name != "Ada" {
		t.Fatalf("a picture inside the pause replaced the name: %+v", c.profiles[peer])
	}
	c.mu.Lock()
	c.profileAt[peer] = time.Now().Add(-profileGap - time.Second)
	c.mu.Unlock()
	c.handleProfile(peer, []byte(`{"name":"Eve","avatar":"data:image/svg+xml,<svg></svg>"}`))
	if c.profiles[peer].Name != "Eve" || c.profiles[peer].Avatar != got.Avatar {
		t.Fatalf("refused picture changed the stored one: %+v", c.profiles[peer])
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
	const peer = "abcdabcdabcdabcd"
	c.mu.Lock()
	if !c.notePresenceProfile(peer, "community", "Ada") {
		c.mu.Unlock()
		t.Fatal("name was not stored")
	}
	c.peers = map[string][]PeerView{}
	c.mu.Unlock()
	if c.profiles[peer].Name != "Ada" {
		t.Fatalf("name dropped: %+v", c.profiles[peer])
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
