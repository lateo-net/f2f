package main

import (
	"strings"
	"testing"

	"f2f/internal/files"
	"f2f/internal/index"
)

// TestMetasForCommunityKeepsTheShareLimit checks that a folder limited to one
// community is not copied into another community's encrypted index, and that
// the local path is not published.
func TestMetasForCommunityKeepsTheShareLimit(t *testing.T) {
	metas := []files.FileMeta{
		{Name: "all.mp3", Path: "/home/a/all.mp3"},
		{Name: "amis.txt", Path: "/home/a/amis.txt", Community: "amis"},
		{Name: "work.txt", Community: "work-id"},
		{Name: "tokens.json", Path: "/tmp/tokens.json"},
		{Name: "notes.txt", Path: "/tmp/secrets/notes.txt"},
	}
	comms := []CommunityConfig{{Name: "amis", ID: "amis-id"}, {Name: "travail", ID: "work-id"}}
	got := metasForCommunity(metas, comms[0], comms)
	if len(got) != 2 || got[0].Name != "all.mp3" || got[1].Name != "amis.txt" {
		t.Fatalf("visible %+v", got)
	}
	if got[0].Path != "" || got[1].Path != "" {
		t.Fatalf("paths published %+v", got)
	}
	byID := metasForCommunity(metas, comms[1], comms)
	if len(byID) != 2 || byID[1].Name != "work.txt" {
		t.Fatalf("by id %+v", byID)
	}
}

// TestCollectSeenHitsSkipsLiveAndOfflineSelf checks the third search list:
// this computer's own index is ignored, a live offer is not repeated, and a
// file limited to another community stays out.
func TestCollectSeenHitsSkipsLiveAndOfflineSelf(t *testing.T) {
	filesBy := map[string][]networkFile{
		"amis-id": {
			{PeerID: "self", Meta: files.FileMeta{Name: "mine.mp3"}},
			{PeerID: "peer-a", Meta: files.FileMeta{Name: "song.mp3", Size: 10, Hash: "h1"}},
			{PeerID: "peer-b", Meta: files.FileMeta{Name: "song.mp3", Size: 10, Hash: "h1"}},
			{PeerID: "peer-a", Meta: files.FileMeta{Name: "autre.txt", Community: "travail"}},
			{PeerID: "peer-a", Meta: files.FileMeta{Name: "clip.mp4", Size: 4}},
			{PeerID: "peer-a", Meta: files.FileMeta{Name: "api/tokens.json", Size: 4}},
			{PeerID: "peer-a", Meta: files.FileMeta{Name: "secretary.txt", Size: 4}},
		},
	}
	comms := []CommunityConfig{{Name: "amis", ID: "amis-id"}}
	skip := map[string]bool{"amis-id\npeer-a\nsong.mp3\nh1": true}
	got := collectSeenHits(filesBy, comms, "song", "", "self", skip, maxSearchHits)
	if len(got) != 1 || got[0].PeerID != "peer-b" || !got[0].Seen || got[0].Path != "" {
		t.Fatalf("hits %+v", got)
	}
	kind := collectSeenHits(filesBy, comms, "clip", "video", "self", nil, maxSearchHits)
	if len(kind) != 1 || kind[0].Name != "clip.mp4" {
		t.Fatalf("kind %+v", kind)
	}
	hidden := collectSeenHits(filesBy, comms, "autre", "", "self", nil, maxSearchHits)
	if len(hidden) != 0 {
		t.Fatalf("other community %+v", hidden)
	}
	sens := collectSeenHits(filesBy, comms, "token", "", "self", nil, maxSearchHits)
	if len(sens) != 0 {
		t.Fatalf("sensitive name %+v", sens)
	}
	kept := collectSeenHits(filesBy, comms, "secret", "", "self", nil, maxSearchHits)
	if len(kept) != 1 || kept[0].Name != "secretary.txt" {
		t.Fatalf("secretary %+v", kept)
	}
}

// TestSearchPageHasRecentResults checks that the third list and the online
// download guard are present in the page the browser runs.
func TestSearchPageHasRecentResults(t *testing.T) {
	if !strings.Contains(homePage, `id="search-recent"`) || !strings.Contains(homePage, "function peerCanSend") {
		t.Fatal("recent results are not in the page")
	}
	if !strings.Contains(homePage, "h.seen && !h.local") || !strings.Contains(homePage, "online[h.community_id][id]") {
		t.Fatal("seen hits are not split from live offers in their own community")
	}
	if !strings.Contains(homePage, "data-dl-queue=") || !strings.Contains(homePage, "data-queue-recent=") || !strings.Contains(homePage, "T.queue_download") {
		t.Fatal("recent results should offer a download queue, including when the member is away")
	}
}

// TestDecodeNetworkIndexUsesTheCommunitySecret checks that a blob encrypted
// for another community is dropped and the folder path is not kept.
func TestDecodeNetworkIndexUsesTheCommunitySecret(t *testing.T) {
	blob, err := index.EncryptFileIndex("secret-amis", []files.FileMeta{
		{Name: "a.mp3", Path: "/tmp/a.mp3"},
		{Name: "api/tokens.json", Path: "/tmp/tokens.json"},
		{Name: "plain.txt", Path: "/tmp/secrets/plain.txt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	other, err := index.EncryptFileIndex("autre-secret", []files.FileMeta{{Name: "nope.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	comm := CommunityConfig{Name: "amis", ID: "cid", Secret: "secret-amis"}
	got := decodeNetworkIndex(comm, map[string][]byte{
		"peer-a": blob,
		"peer-b": other,
	}, []CommunityConfig{comm})
	if len(got) != 1 || got[0].PeerID != "peer-a" || got[0].Meta.Name != "a.mp3" || got[0].Meta.Path != "" {
		t.Fatalf("decoded %+v", got)
	}
}

// TestReplaceSeenHitsRejectsStaleSearchState checks that an asynchronous
// refresh cannot erase or append results after the query, kind, or generation
// has changed.
func TestReplaceSeenHitsRejectsStaleSearchState(t *testing.T) {
	c := &Client{
		config: Config{Communities: []CommunityConfig{{ID: "community", Secret: "secret"}}},
		searchResults: map[string][]SearchHit{
			"latest": {{Name: "keep.txt", Seen: true}},
		},
		searchGeneration: 7,
		searchQuery:      "current",
		searchKind:       "image",
		networkIdx: map[string][]networkFile{
			"community": {{PeerID: "peer", Meta: files.FileMeta{Name: "current.png"}}},
		},
	}
	for _, call := range []struct {
		query      string
		kind       string
		generation uint64
	}{
		{query: "current", kind: "image", generation: 6},
		{query: "other", kind: "image", generation: 7},
		{query: "current", kind: "doc", generation: 7},
	} {
		c.replaceSeenHits(call.query, call.kind, call.generation)
		if len(c.searchResults["latest"]) != 1 || c.searchResults["latest"][0].Name != "keep.txt" {
			t.Fatalf("stale refresh changed results for %+v: %+v", call, c.searchResults["latest"])
		}
	}
	c.replaceSeenHits("current", "image", 7)
	if len(c.searchResults["latest"]) != 1 || c.searchResults["latest"][0].Name != "current.png" {
		t.Fatalf("current refresh did not replace seen rows: %+v", c.searchResults["latest"])
	}
}
