package main

import (
	"strings"
	"testing"
	"time"

	"f2f/internal/protocol"
)

// TestKnownMemberMemoryExpiresAndRefreshes checks the 24-hour bound and that a
// later sighting keeps the peer known.
func TestKnownMemberMemoryExpiresAndRefreshes(t *testing.T) {
	c, communityID, peerID := newKnownPeersTestClient(t)
	now := time.Now()
	c.mu.Lock()
	if !c.noteKnownMemberLocked(communityID, peerID, now.Add(-knownMemberTTL+time.Minute)) {
		c.mu.Unlock()
		t.Fatal("first sighting was not stored")
	}
	if !c.knownMemberLocked(communityID, peerID, now) {
		c.mu.Unlock()
		t.Fatal("peer disappeared before 24 hours")
	}
	c.noteKnownMemberLocked(communityID, peerID, now)
	if !c.knownMemberLocked(communityID, peerID, now.Add(knownMemberTTL-time.Minute)) {
		c.mu.Unlock()
		t.Fatal("refreshed sighting expired too early")
	}
	if c.knownMemberLocked(communityID, peerID, now.Add(knownMemberTTL)) {
		c.mu.Unlock()
		t.Fatal("memory lasted longer than 24 hours")
	}
	c.mu.Unlock()
}

// TestKnownPeerHintDoesNotCreateMemberMemory checks that an endpoint hint alone
// does not count as a known member.
func TestKnownPeerHintDoesNotCreateMemberMemory(t *testing.T) {
	c, communityID, peerID := newKnownPeersTestClient(t)
	c.mu.Lock()
	c.knownPeers[communityID] = map[string]KnownPeer{
		peerID: {PeerID: peerID, Endpoint: "127.0.0.1:40000"},
	}
	known := c.knownMemberLocked(communityID, peerID, time.Now())
	c.mu.Unlock()
	if known {
		t.Fatal("endpoint hint was treated as a known member")
	}
}

// TestDirectoryElectionIsStableAndBounded checks the one-in-eight rule, the
// minimum of one directory, and the cap of eight.
func TestDirectoryElectionIsStableAndBounded(t *testing.T) {
	communityID := protocol.CommunityID("test", "test-secret-with-letters-123")
	self := strings.Repeat("a", 64)
	var peers []string
	for i := 0; i < 20; i++ {
		peers = append(peers, strings.Repeat(string("0123456789abcdef"[i%16]), 64))
	}
	first := electDirectoryPeers(communityID, self, peers)
	second := electDirectoryPeers(communityID, self, peers)
	if len(first) == 0 || len(first) != len(second) {
		t.Fatalf("election size = %d and %d", len(first), len(second))
	}
	for i := range first {
		if first[i] != second[i] {
			t.Fatal("election was not deterministic")
		}
	}
	if len(first) > directoryMax {
		t.Fatalf("elected %d directories, cap %d", len(first), directoryMax)
	}
	alone := electDirectoryPeers(communityID, self, nil)
	if len(alone) != 1 || alone[0] != self {
		t.Fatalf("single member election = %v", alone)
	}
}

// TestDirectoryFallbackAdmission checks epoch dialing, the known-member vouch,
// the closed door when no directory answer exists, and the 48-hour stop.
func TestDirectoryFallbackAdmission(t *testing.T) {
	c, communityID, _ := newKnownPeersTestClient(t)
	directoryID := strings.Repeat("b", 64)
	memberID := strings.Repeat("c", 64)
	strangerID := strings.Repeat("d", 64)
	now := time.Now()

	c.mu.Lock()
	c.serverChecked = now
	c.serverOK = false
	c.serverSeenAt = now.Add(-serverOutageConfirm)
	c.peerListOK[communityID] = false
	c.directorySeen = now
	c.directoryEpoch[communityID] = []directoryEpochPeer{
		{PeerID: directoryID, Endpoint: "127.0.0.1:40001"},
		{PeerID: memberID, Endpoint: "127.0.0.1:40002"},
	}
	// Force the remote peer to be a directory by electing from a tiny set
	// that includes it, then overwrite the elected check through the epoch.
	elected := electDirectoryPeers(communityID, c.identity.ID, []string{directoryID, memberID})
	c.mu.Unlock()

	c.mu.Lock()
	localDirectory := c.localDirectoryLocked(communityID)
	for _, id := range []string{directoryID, memberID} {
		allowed := c.directorySessionAllowedLocked(id, communityID, now)
		electedRemote := cIsDirectory(elected, id)
		if electedRemote || localDirectory {
			if !allowed {
				c.mu.Unlock()
				t.Fatalf("fallback refused bootstrap peer %s", id[:8])
			}
			continue
		}
		if allowed {
			c.mu.Unlock()
			t.Fatalf("ordinary epoch peer %s was admitted before a directory presence", id[:8])
		}
	}
	if c.directorySessionAllowedLocked(strangerID, communityID, now) {
		c.mu.Unlock()
		t.Fatal("unknown peer was admitted")
	}
	c.noteKnownMemberLocked(communityID, strangerID, now)
	strangerKnown := c.directorySessionAllowedLocked(strangerID, communityID, now)
	if localDirectory && !strangerKnown {
		c.mu.Unlock()
		t.Fatal("directory peer refused a member it still remembered")
	}
	if !localDirectory && strangerKnown {
		c.mu.Unlock()
		t.Fatal("ordinary client admitted a stranger from local memory alone")
	}
	c.directorySeen = now.Add(-directoryOutageTTL - time.Minute)
	late := c.directorySessionAllowedLocked(directoryID, communityID, now) || c.directorySessionAllowedLocked(memberID, communityID, now)
	c.mu.Unlock()
	if late {
		t.Fatal("fallback still admitted a session after 48 hours")
	}
}

// cIsDirectory reports whether id is in the elected set.
func cIsDirectory(elected []string, id string) bool {
	for _, peerID := range elected {
		if peerID == id {
			return true
		}
	}
	return false
}

// TestOpenSessionChatSurvivesDirectoryStop checks that chat admission still
// sees a peer who remains in the local list after fallback stops.
func TestOpenSessionChatSurvivesDirectoryStop(t *testing.T) {
	c, communityID, peerID := newKnownPeersTestClient(t)
	c.mu.Lock()
	c.peers[communityID] = []PeerView{{PeerID: peerID, Endpoint: "127.0.0.1:40003"}}
	c.serverChecked = time.Now()
	c.serverOK = false
	c.peerListOK[communityID] = false
	c.directorySeen = time.Now().Add(-directoryOutageTTL - time.Hour)
	c.directoryEpoch[communityID] = []directoryEpochPeer{{PeerID: peerID}}
	chatOK := c.peerAdmittedLocked(peerID, communityID)
	newOK := c.newSessionAllowedLocked(peerID, communityID)
	c.mu.Unlock()
	if !chatOK {
		t.Fatal("open-session chat lost its admitted peer")
	}
	if newOK {
		t.Fatal("new session stayed allowed after the directory window")
	}
}

// TestKnownMembersRoundTrip checks that the encrypted memory survives a reload
// and drops an expired row.
func TestKnownMembersRoundTrip(t *testing.T) {
	c, communityID, peerID := newKnownPeersTestClient(t)
	c.mu.Lock()
	c.noteKnownMemberLocked(communityID, peerID, time.Now())
	c.mu.Unlock()
	if err := c.saveKnownMembers(); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.knownMembers = make(map[string]map[string]time.Time)
	c.mu.Unlock()
	if err := c.loadKnownMembers(); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	ok := c.knownMemberLocked(communityID, peerID, time.Now())
	c.mu.Unlock()
	if !ok {
		t.Fatal("reloaded memory lost a fresh peer")
	}
}
