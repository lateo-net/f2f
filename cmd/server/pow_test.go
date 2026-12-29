//go:build linux

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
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

// TestChallengeEndpointRateLimitsPerAddress checks that one address cannot
// exhaust the shared challenge cache, while another address can still start.
func TestChallengeEndpointRateLimitsPerAddress(t *testing.T) {
	s := &Server{allowCreate: true}
	for i := 0; i < powChallengeBurst+1; i++ {
		req := httptest.NewRequest(http.MethodGet, "/v1/community/challenge", nil)
		req.RemoteAddr = "192.0.2.10:1234"
		rec := httptest.NewRecorder()
		s.handleCommunityChallenge(rec, req)
		want := http.StatusOK
		if i == powChallengeBurst {
			want = http.StatusTooManyRequests
		}
		if rec.Code != want {
			t.Fatalf("attempt %d status = %d, want %d", i+1, rec.Code, want)
		}
	}
	otherIP := "192.0.2.11"
	for i := 12; powChallengeSlot(otherIP) == powChallengeSlot("192.0.2.10"); i++ {
		otherIP = fmt.Sprintf("192.0.2.%d", i)
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/community/challenge", nil)
	req.RemoteAddr = otherIP + ":1234"
	rec := httptest.NewRecorder()
	s.handleCommunityChallenge(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("different address status = %d", rec.Code)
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
