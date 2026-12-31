//go:build linux

package main

import (
	"strings"
	"testing"
	"time"
)

// TestBotPeersSanitizesHostileNickname checks that the server's own peer list
// does not display an unbounded received name and carries the same warning.
func TestBotPeersSanitizesHostileNickname(t *testing.T) {
	now := time.Now().Unix()
	s := &Server{communities: map[string]*Community{
		"cid": {peers: map[string]*PeerInfo{
			"abcdefgh": {PeerID: "abcdefgh", Name: strings.Repeat("x", 17), Endpoint: "10.0.0.2:9", LastSeen: now},
		}},
	}}
	got := s.botPeers("cid")
	if !strings.Contains(got, strings.Repeat("x", 16)+" [Potentiellement hostile]") {
		t.Fatalf("sanitized name or warning missing: %q", got)
	}
	if strings.Contains(got, strings.Repeat("x", 17)) {
		t.Fatalf("overlong name reached the server display: %q", got)
	}
}
