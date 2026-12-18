package main

import "testing"

// TestPeerResultCountIgnoresLocalFiles checks that files on this computer
// do not fill the budget that decides whether slower peers are asked.
func TestPeerResultCountIgnoresLocalFiles(t *testing.T) {
	hits := make([]SearchHit, minPeerHitsBeforeSlow+3)
	for i := range hits {
		hits[i] = SearchHit{Name: "local", Local: true}
	}
	if got := peerResultCount(hits); got != 0 {
		t.Fatalf("local files counted as %d search results", got)
	}
	hits = append(hits, SearchHit{Name: "remote-a"}, SearchHit{Name: "remote-b"}, SearchHit{Name: "cached", Seen: true})
	if got := peerResultCount(hits); got != 2 {
		t.Fatalf("peer results = %d", got)
	}
}

// TestTrimSearchResultsKeepsLocalFiles checks that a long peer list
// drops old peer offers and leaves the local convenience list in place.
func TestTrimSearchResultsKeepsLocalFiles(t *testing.T) {
	hits := []SearchHit{{Name: "mine", Local: true}, {Name: "cached", Seen: true}}
	for i := 0; i < maxKeptPeerHits+3; i++ {
		hits = append(hits, SearchHit{Name: "p"})
	}
	hits[2].Name = "oldest"
	hits[len(hits)-1].Name = "newest"
	got := trimSearchResults(hits)
	if len(got) != maxKeptPeerHits+2 {
		t.Fatalf("kept %d hits", len(got))
	}
	if !got[0].Local || got[0].Name != "mine" {
		t.Fatalf("local hit = %+v", got[0])
	}
	if !got[1].Seen || got[1].Name != "cached" {
		t.Fatalf("seen hit = %+v", got[1])
	}
	if got[2].Name != "p" || got[2].Local || got[2].Seen {
		t.Fatalf("first kept peer = %+v", got[2])
	}
	if got[len(got)-1].Name != "newest" {
		t.Fatalf("last peer = %+v", got[len(got)-1])
	}
}
