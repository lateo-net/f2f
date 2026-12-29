//go:build linux

package main

import (
	"fmt"
	"testing"
	"time"
)

// TestLockoutStateExpiresAndStaysBounded checks that old counters are pruned
// and that arbitrary source/community pairs cannot grow the map without bound.
func TestLockoutStateExpiresAndStaysBounded(t *testing.T) {
	s := &Server{lockouts: make(map[string]*lockout)}
	s.lockouts["old"] = &lockout{failures: 1, updated: time.Now().Add(-2 * lockoutRetention)}
	s.recordFailure("new", "cid")
	if _, ok := s.lockouts["old"]; ok {
		t.Fatal("expired lockout counter was retained")
	}

	now := time.Now()
	for i := 0; i < maxLockoutEntries+10; i++ {
		s.lockouts[fmt.Sprintf("peer-%d", i)] = &lockout{updated: now}
	}
	s.recordFailure("another", "cid")
	if len(s.lockouts) > maxLockoutEntries {
		t.Fatalf("lockout map has %d entries, cap is %d", len(s.lockouts), maxLockoutEntries)
	}
}

// TestLockoutCheckKeepsFailureCounter checks that reading an unlocked entry
// does not erase the count needed to reach the lockout threshold.
func TestLockoutCheckKeepsFailureCounter(t *testing.T) {
	s := &Server{lockouts: make(map[string]*lockout)}
	key := "192.0.2.1|cid"
	s.lockouts[key] = &lockout{failures: lockoutAfterFailures - 1}
	blocked, _ := s.checkLockout("192.0.2.1", "cid")
	if blocked {
		t.Fatal("entry without an active lockout was reported as blocked")
	}
	lo, ok := s.lockouts[key]
	if !ok || lo.failures != lockoutAfterFailures-1 {
		t.Fatalf("failure counter changed: %+v, present=%v", lo, ok)
	}
}
