package main

import (
	"testing"
	"time"
)

// TestChallengeIsSingleUse checks that a fresh challenge is accepted once
// and that a repeat or an unknown value is refused.
func TestChallengeIsSingleUse(t *testing.T) {
	s := &Server{}
	ch, err := s.issueChallenge()
	if err != nil || ch == "" {
		t.Fatal(err)
	}
	if !s.consumeChallenge(ch) {
		t.Fatal("fresh challenge should be accepted")
	}
	if s.consumeChallenge(ch) {
		t.Fatal("challenge must not be reusable")
	}
	if s.consumeChallenge("deadbeef") {
		t.Fatal("unknown challenge must be refused")
	}
}

// TestExpiredChallengeIsRefused checks that a deadline in the past is deleted
// and does not authorize a creation.
func TestExpiredChallengeIsRefused(t *testing.T) {
	s := &Server{powChallenges: map[string]time.Time{
		"old": time.Now().Add(-time.Second),
	}}
	if s.consumeChallenge("old") {
		t.Fatal("expired challenge must be refused")
	}
	if _, ok := s.powChallenges["old"]; ok {
		t.Fatal("expired challenge should be deleted")
	}
}
