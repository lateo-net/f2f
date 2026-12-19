package main

import (
	"encoding/json"
	"testing"
	"time"

	"f2f/internal/files"
	"f2f/internal/session"
)

// TestFilesOfferedOnKeepsTheShareLimit checks that a peer search on one
// community does not list a folder limited to another community.
func TestFilesOfferedOnKeepsTheShareLimit(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.Communities = []CommunityConfig{
		{Name: "amis", ID: "amis-id", Secret: "secret-amis"},
		{Name: "travail", ID: "work-id", Secret: "secret-work"},
	}
	c.fileIdx["all.txt"] = files.FileMeta{Name: "all.txt", Size: 4, Path: "/tmp/all.txt"}
	c.fileIdx["amis.txt"] = files.FileMeta{Name: "amis.txt", Size: 4, Community: "amis"}
	c.fileIdx["work.txt"] = files.FileMeta{Name: "work.txt", Size: 4, Community: "work-id"}

	got := c.filesOfferedOn("amis-id", "txt", "")
	names := map[string]bool{}
	for _, m := range got {
		if m.Path != "" {
			t.Fatalf("path published: %+v", m)
		}
		names[m.Name] = true
	}
	if !names["all.txt"] || !names["amis.txt"] || names["work.txt"] || len(got) != 2 {
		t.Fatalf("amis offer %+v", got)
	}
	if len(c.filesOfferedOn("missing", "txt", "")) != 0 {
		t.Fatal("unknown session offered files")
	}
}

// TestHandleGetRefusesAnotherCommunityShare checks that knowing the name is
// not enough to download a file limited to another community.
func TestHandleGetRefusesAnotherCommunityShare(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.Communities = []CommunityConfig{
		{Name: "amis", ID: "amis-id", Secret: "secret-amis"},
		{Name: "travail", ID: "work-id", Secret: "secret-work"},
	}
	c.fileIdx["work.txt"] = files.FileMeta{Name: "work.txt", Path: "/tmp/work.txt", Size: 4, Community: "work-id"}
	payload, err := json.Marshal(files.GetReq{Name: "work.txt"})
	if err != nil {
		t.Fatal(err)
	}
	c.handleGet("peer0123", "amis-id", payload)
	if len(c.uploads) != 0 {
		t.Fatalf("upload started: %+v", c.uploads)
	}
}

// TestSearchRespDropsAnotherCommunityShare checks that an older peer cannot
// place another community's file in the current session's results.
func TestSearchRespDropsAnotherCommunityShare(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.Communities = []CommunityConfig{
		{Name: "amis", ID: "amis-id", Secret: "secret-amis"},
	}
	c.searchQuery = "txt"
	c.searchUntil = time.Now().Add(time.Minute)
	c.searchResults = map[string][]SearchHit{}
	payload, err := json.Marshal(files.SearchResp{Files: []files.FileMeta{
		{Name: "amis.txt", Size: 4},
		{Name: "work.txt", Size: 4, Community: "travail"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	c.handleSearchResp("peer0123", "amis-id", payload)
	got := c.searchResults["latest"]
	if len(got) != 1 || got[0].Name != "amis.txt" {
		t.Fatalf("hits %+v", got)
	}
}

// TestChatUsesDirectLinkOnlyForItsCommunity checks that a room message is
// not written on a link opened for another community.
func TestChatUsesDirectLinkOnlyForItsCommunity(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const peer = "bbbbbbbbbbbbbbbb"
	c.conns = map[string]*session.SecureConn{peer: nil}
	c.linkCommunity = map[string]string{peer: "amis-id"}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.chatUsesDirectLink(peer, "amis-id") {
		t.Fatal("same community should use the direct link")
	}
	if c.chatUsesDirectLink(peer, "work-id") {
		t.Fatal("another community used the shared link")
	}
	if c.chatUsesDirectLink(peer, "") {
		t.Fatal("empty community used the direct link")
	}
}

// TestSendPMRefusesAnUnknownCommunity checks that a private message is not
// sealed with the first joined community when the caller names none.
func TestSendPMRefusesAnUnknownCommunity(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.Communities = []CommunityConfig{
		{Name: "amis", ID: "amis-id", Secret: "secret-amis"},
	}
	if err := c.sendPM("", "bbbbbbbbbbbbbbbb", "bonjour"); err == nil {
		t.Fatal("empty community should be refused")
	}
	if len(c.chatOutbox) != 0 {
		t.Fatalf("queued %+v", c.chatOutbox)
	}
}
