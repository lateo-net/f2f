package main

import (
	"sync"
	"testing"
	"time"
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
