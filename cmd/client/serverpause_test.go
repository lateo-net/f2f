package main

import (
	"strings"
	"testing"
	"time"
)

// TestServerWorkPausesAfterAFailedProbe checks that background server calls stop
// once the probe has marked the server down, and stay stopped during the spread.
func TestServerWorkPausesAfterAFailedProbe(t *testing.T) {
	c, _, _ := newKnownPeersTestClient(t)
	if !c.serverWorkAllowed() {
		t.Fatal("startup should still be allowed to contact the server")
	}
	c.mu.Lock()
	c.serverChecked = time.Now()
	c.serverOK = false
	c.mu.Unlock()
	if c.serverWorkAllowed() {
		t.Fatal("server calls continued after the server went down")
	}
	c.pushIndexes()
	c.mu.RLock()
	pending := c.indexPushPending
	c.mu.RUnlock()
	if !pending {
		t.Fatal("deferred index upload was not remembered")
	}

	c.mu.Lock()
	c.serverOK = true
	c.serverResumeAt = time.Now().Add(time.Minute)
	c.mu.Unlock()
	if c.serverWorkAllowed() {
		t.Fatal("server calls resumed before the spread delay")
	}
	c.mu.Lock()
	c.serverResumeAt = time.Now().Add(-time.Second)
	c.mu.Unlock()
	if !c.serverWorkAllowed() {
		t.Fatal("server calls stayed paused after the spread delay")
	}
}

// TestDirectoryStaysUntilTheFreshList checks that the peer directory remains
// usable after the server answers and until the return catch-up reads a list.
func TestDirectoryStaysUntilTheFreshList(t *testing.T) {
	c, communityID, _ := newKnownPeersTestClient(t)
	now := time.Now()
	c.mu.Lock()
	c.serverChecked = now
	c.serverOK = true
	c.serverSeenAt = now
	c.peerListOK[communityID] = false
	c.directorySeen = now
	c.directoryEpoch[communityID] = []directoryEpochPeer{{PeerID: strings.Repeat("b", 64)}}
	c.serverResumeAt = now.Add(time.Minute)
	fallback := c.directoryFallbackLocked(communityID, now)
	c.serverResumeAt = time.Time{}
	stopped := c.directoryFallbackLocked(communityID, now)
	c.mu.Unlock()
	if !fallback {
		t.Fatal("directory stopped before the fresh list")
	}
	if stopped {
		t.Fatal("directory continued after the server list became the authority")
	}
}

// TestServerReturnDelayStaysInsideTheSpread checks the stable per-peer delay.
func TestServerReturnDelayStaysInsideTheSpread(t *testing.T) {
	if serverReturnSpread != 32*time.Second {
		t.Fatalf("spread = %s", serverReturnSpread)
	}
	seen := map[time.Duration]bool{}
	for _, id := range []string{
		"0000000000000000000000000000000000000000000000000000000000000000",
		"ffff000000000000000000000000000000000000000000000000000000000000",
		"8000000000000000000000000000000000000000000000000000000000000000",
	} {
		delay := serverReturnDelay(id)
		if delay < 0 || delay >= serverReturnSpread {
			t.Fatalf("delay %s outside the spread for %s", delay, id[:4])
		}
		if serverReturnDelay(id) != delay {
			t.Fatal("delay was not stable")
		}
		seen[delay] = true
	}
	if len(seen) < 2 {
		t.Fatal("different peers received the same delay")
	}
}
