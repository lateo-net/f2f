//go:build linux

package main

import (
	"net/http"
	"testing"

	"f2f/internal/protocol"
)

// TestPresenceStoresBothEndpointsAndObservedPublicIP checks that the signed
// private/public endpoints and the server-observed source IP stay distinct.
func TestPresenceStoresBothEndpointsAndObservedPublicIP(t *testing.T) {
	s, cid := wallChainFixture(t)
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	rec := postPresenceAt(s, cid, id, "192.168.1.20:40000", "203.0.113.10:40001")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("presence: %d %s", rec.Code, rec.Body.String())
	}

	s.mu.RLock()
	community := s.communities[cid]
	s.mu.RUnlock()
	if community == nil {
		t.Fatal("accepted presence did not activate the community")
	}
	community.mu.RLock()
	peer := community.peers[id.ID]
	community.mu.RUnlock()
	if peer == nil {
		t.Fatal("accepted presence did not store the peer")
	}
	if peer.Endpoint != "192.168.1.20:40000" {
		t.Fatalf("private endpoint = %q", peer.Endpoint)
	}
	if peer.PublicEndpoint != "203.0.113.10:40001" {
		t.Fatalf("public endpoint = %q", peer.PublicEndpoint)
	}
	if peer.PublicIP != "198.51.100.24" {
		t.Fatalf("observed public IP = %q", peer.PublicIP)
	}
}
