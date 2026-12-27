package main

import (
	"strings"
	"testing"

	"f2f/internal/session"
)

// TestConnectTargetAcceptsOnlyUniquePrefixes checks that a short prefix can
// select a pair, while ambiguous community or peer prefixes are refused.
func TestConnectTargetAcceptsOnlyUniquePrefixes(t *testing.T) {
	communityA := strings.Repeat("a", 64)
	communityB := strings.Repeat("b", 64)
	peerA := strings.Repeat("c", 64)
	peerB := strings.Repeat("d", 64)
	c := &Client{
		config: Config{Communities: []CommunityConfig{
			{ID: communityA, Secret: "secret-a"},
			{ID: communityB, Secret: "secret-b"},
		}},
		peers: map[string][]PeerView{
			communityA: {{PeerID: peerA, Endpoint: "a.example"}, {PeerID: peerB, Endpoint: "b.example"}},
			communityB: {{PeerID: strings.Repeat("e", 64), Endpoint: "e.example"}},
		},
	}
	c.mu.Lock()
	target, ok := c.connectTargetLocked(communityA[:4], peerA[:4])
	c.mu.Unlock()
	if !ok || target.communityID != communityA || target.peerID != peerA || len(target.endpoints) != 1 || target.endpoints[0] != "a.example" {
		t.Fatalf("unique prefix target = %+v, %v", target, ok)
	}

	ambiguousCommunities := &Client{
		config: Config{Communities: []CommunityConfig{
			{ID: strings.Repeat("a", 63) + "b", Secret: "one"},
			{ID: strings.Repeat("a", 63) + "c", Secret: "two"},
		}},
		peers: map[string][]PeerView{
			strings.Repeat("a", 63) + "b": {{PeerID: peerA}},
			strings.Repeat("a", 63) + "c": {{PeerID: peerB}},
		},
	}
	ambiguousCommunities.mu.Lock()
	_, ok = ambiguousCommunities.connectTargetLocked("aaa", peerA)
	ambiguousCommunities.mu.Unlock()
	if ok {
		t.Fatal("ambiguous community prefix was accepted")
	}

	ambiguousPeers := &Client{
		config: Config{Communities: []CommunityConfig{{ID: communityA, Secret: "secret-a"}}},
		peers: map[string][]PeerView{
			communityA: {{PeerID: strings.Repeat("c", 63) + "d"}, {PeerID: strings.Repeat("c", 63) + "e"}},
		},
	}
	ambiguousPeers.mu.Lock()
	_, ok = ambiguousPeers.connectTargetLocked(communityA, "ccc")
	ambiguousPeers.mu.Unlock()
	if ok {
		t.Fatal("ambiguous peer prefix was accepted")
	}
}

// TestFailedDialKeepsHealthyDirectSession checks that a replacement dial error
// cannot switch an already healthy session to relay fallback.
func TestFailedDialKeepsHealthyDirectSession(t *testing.T) {
	const community = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const peer = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	sec := &session.SecureConn{}
	c := &Client{
		conns:         map[string]*session.SecureConn{peer: sec},
		linkCommunity: map[string]string{peer: community},
		relayMode:     map[string]map[string]bool{community: {peer: true}},
	}
	c.mu.Lock()
	healthy := c.noteDialFailureLocked(peer, community)
	c.mu.Unlock()
	if !healthy || c.relayModeFor(peer, community) {
		t.Fatalf("healthy session was changed: healthy=%v relay=%v", healthy, c.relayModeFor(peer, community))
	}
	if c.conns[peer] != sec {
		t.Fatal("failed dial removed the direct session")
	}
}

// TestDirectRemovalAllowsAnotherCommunityToDial checks that removing the one
// direct link also clears stale relay flags for all of its communities.
func TestDirectRemovalAllowsAnotherCommunityToDial(t *testing.T) {
	const communityA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const communityB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const peer = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	sec := &session.SecureConn{}
	c := &Client{
		conns:         map[string]*session.SecureConn{peer: sec},
		linkCommunity: map[string]string{peer: communityA},
		relayMode: map[string]map[string]bool{
			communityA: {peer: true},
			communityB: {peer: true},
		},
	}
	c.mu.Lock()
	if got := c.revokeDirectConnLocked(peer, communityA); got != sec {
		c.mu.Unlock()
		t.Fatal("wrong direct session returned")
	}
	c.mu.Unlock()
	if c.relayModeFor(peer, communityA) || c.relayModeFor(peer, communityB) {
		t.Fatal("direct removal left a stale relay fallback")
	}
	c.mu.Lock()
	healthy := c.noteDialFailureLocked(peer, communityB)
	c.mu.Unlock()
	if healthy || !c.relayModeFor(peer, communityB) {
		t.Fatalf("a new community could not record its dial fallback: healthy=%v", healthy)
	}
}
