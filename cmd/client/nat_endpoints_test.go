package main

import (
	"reflect"
	"testing"
)

// TestDialEndpointsForPeerPrefersPrivateAndDeduplicates checks the ordered
// fallback list used by automatic and manual direct connections.
func TestDialEndpointsForPeerPrefersPrivateAndDeduplicates(t *testing.T) {
	peer := PeerView{Endpoint: "192.168.1.20:40000", PublicEndpoint: "203.0.113.10:40001"}
	want := []string{"192.168.1.20:40000", "203.0.113.10:40001"}
	if got := dialEndpointsForPeer(peer); !reflect.DeepEqual(got, want) {
		t.Fatalf("endpoints = %v, want %v", got, want)
	}
	peer.PublicEndpoint = peer.Endpoint
	if got := dialEndpointsForPeer(peer); !reflect.DeepEqual(got, []string{peer.Endpoint}) {
		t.Fatalf("duplicate endpoints were not removed: %v", got)
	}
	peer = PeerView{Endpoint: "private", PublicEndpoint: "public", KnownEndpoints: []string{"known", "private"}}
	want = []string{"private", "public", "known"}
	if got := dialEndpointsForPeer(peer); !reflect.DeepEqual(got, want) {
		t.Fatalf("fresh endpoints did not precede known hints: %v", got)
	}
	if got := dialEndpointsForPeer(PeerView{}); len(got) != 0 {
		t.Fatalf("empty peer produced endpoints: %v", got)
	}
}

// TestDualStackListenAddrRewritesIPv4Wildcard checks the mixed listener bind.
func TestDualStackListenAddrRewritesIPv4Wildcard(t *testing.T) {
	got, fallback := dualStackListenAddr("0.0.0.0:40000")
	if got != "[::]:40000" || !fallback {
		t.Fatalf("got %q fallback %v", got, fallback)
	}
	got, fallback = dualStackListenAddr("192.168.1.20:40000")
	if got != "192.168.1.20:40000" || fallback {
		t.Fatalf("specific address changed: %q fallback %v", got, fallback)
	}
}
