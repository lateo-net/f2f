//go:build linux

package main

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"f2f/internal/protocol"
)

// TestNotePeerAdmittedRechecksBanAndKey ensures the atomic heartbeat path
// refuses a peer banned after the request's first checks and a changed key.
func TestNotePeerAdmittedRechecksBanAndKey(t *testing.T) {
	const cid = "community"
	const key = "public-key"
	c := newCommunity("creator", key, map[string]bool{})
	s := &Server{maxClients: 4}
	next := &PeerInfo{PeerID: "peer-a", LastSeen: time.Now().Unix()}
	if reason, ok := s.notePeerAdmitted(c, cid, key, next); !ok {
		t.Fatalf("current member rejected: %s", reason)
	}

	c.mu.Lock()
	c.banned[next.PeerID] = true
	c.mu.Unlock()
	if reason, ok := s.notePeerAdmitted(c, cid, key, next); ok || reason != "banned" {
		t.Fatalf("banned heartbeat accepted: reason=%q ok=%v", reason, ok)
	}

	c.mu.Lock()
	c.banned[next.PeerID] = false
	c.communityKey = "replacement-key"
	c.mu.Unlock()
	if reason, ok := s.notePeerAdmitted(c, cid, key, next); ok || reason != "key_changed" {
		t.Fatalf("changed community key accepted: reason=%q ok=%v", reason, ok)
	}
}

// TestNotePeerAdmittedSerializesCapacity checks that concurrent first joins
// cannot all pass the community client-cap check.
func TestNotePeerAdmittedSerializesCapacity(t *testing.T) {
	const cid = "community"
	const key = "public-key"
	c := newCommunity("creator", key, map[string]bool{})
	s := &Server{maxClients: 1}
	const attempts = 16
	var wg sync.WaitGroup
	accepted := make(chan struct{}, attempts)
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			next := &PeerInfo{PeerID: string(rune('a' + i)), LastSeen: time.Now().Unix()}
			if _, ok := s.notePeerAdmitted(c, cid, key, next); ok {
				accepted <- struct{}{}
			}
		}(i)
	}
	wg.Wait()
	close(accepted)
	if got := len(accepted); got != 1 {
		t.Fatalf("accepted %d concurrent joins with a one-client cap", got)
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.peers) != 1 {
		t.Fatalf("community contains %d peers, want 1", len(c.peers))
	}
}

// TestNotePeerAdmittedIgnoresExpiredCapacity checks that stale map entries do
// not consume a client slot, while live entries still serialize the cap.
func TestNotePeerAdmittedIgnoresExpiredCapacity(t *testing.T) {
	const cid = "community"
	const key = "public-key"
	c := newCommunity("creator", key, map[string]bool{})
	now := time.Now().Unix()
	c.peers["expired"] = &PeerInfo{PeerID: "expired", LastSeen: now - presenceTTL - 1}
	s := &Server{maxClients: 1}
	next := &PeerInfo{PeerID: "fresh", LastSeen: now}
	if reason, ok := s.notePeerAdmitted(c, cid, key, next); !ok {
		t.Fatalf("expired entry consumed capacity: %s", reason)
	}
	if reason, ok := s.notePeerAdmitted(c, cid, key, &PeerInfo{PeerID: "expired", LastSeen: now}); ok || reason != "full" {
		t.Fatalf("expired peer rejoined over the live cap: reason=%q ok=%v", reason, ok)
	}

	c.mu.RLock()
	reason, status := s.admissionErrorLocked(c, "another", now)
	c.mu.RUnlock()
	if status != 429 || reason != "community is full" {
		t.Fatalf("live capacity check: reason=%q status=%d", reason, status)
	}
}

// TestPresenceHeartbeatRenewsBeforeTimeout checks that a heartbeat close to
// the TTL refreshes LastSeen without publishing an offline timeout event.
func TestPresenceHeartbeatRenewsBeforeTimeout(t *testing.T) {
	s, cid := wallChainFixture(t)
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, id)
	community := s.existingCommunity(cid)
	if community == nil {
		t.Fatal("presence did not load the community")
	}

	now := time.Now().Unix()
	community.mu.Lock()
	community.peers[id.ID].LastSeen = now - presenceTTL + 1
	beforeSeq := community.peerSeq
	community.mu.Unlock()

	rec := postPresence(s, cid, id, "", true)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("heartbeat near expiry: %d %s", rec.Code, rec.Body.String())
	}

	community.mu.RLock()
	current := peerPresenceCurrent(community.peers[id.ID], time.Now().Unix())
	lastSeen := community.peers[id.ID].LastSeen
	afterSeq := community.peerSeq
	offline := false
	for _, event := range community.peerLog {
		if event.PeerID == id.ID && !event.Online {
			offline = true
		}
	}
	community.mu.RUnlock()
	if !current || lastSeen < now {
		t.Fatalf("heartbeat did not renew presence: current=%v lastSeen=%d now=%d", current, lastSeen, now)
	}
	if afterSeq != beforeSeq || offline {
		t.Fatalf("heartbeat emitted a presence transition: before=%d after=%d offline=%v", beforeSeq, afterSeq, offline)
	}
}
