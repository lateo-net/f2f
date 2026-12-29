package client

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestCommunitySchedulerWaitsForASecondCommunity checks that one community is
// never delayed, while the first request of a second community is staggered.
func TestCommunitySchedulerWaitsForASecondCommunity(t *testing.T) {
	s := newCommunityRequestScheduler(20*time.Millisecond, 40*time.Millisecond)
	if got := s.schedule("scope", "one"); got != 0 {
		t.Fatalf("single-community wait = %s", got)
	}
	if got := s.schedule("scope", "one"); got != 0 {
		t.Fatalf("repeated single-community wait = %s", got)
	}
	if got := s.schedule("scope", "two"); got <= 0 {
		t.Fatalf("second community was not staggered: %s", got)
	}
	if got := s.schedule("other-scope", "one"); got != 0 {
		t.Fatalf("another peer scope was delayed: %s", got)
	}
}

// TestCommunityRequestIDReadsQueryAndReplayableBody checks both ways a
// community-scoped request carries its identifiers.
func TestCommunityRequestIDReadsQueryAndReplayableBody(t *testing.T) {
	queryReq, err := http.NewRequest(http.MethodGet, "http://server/v1/role?peer_id=peer-one&community_id=query-id", nil)
	if err != nil {
		t.Fatal(err)
	}
	identity, ok := communityRequestID(queryReq)
	if !ok || identity.peerID != "peer-one" || identity.communityID != "query-id" {
		t.Fatalf("query identity = %+v, %v", identity, ok)
	}
	bodyReq, err := http.NewRequest(http.MethodPost, "http://server/v1/presence", strings.NewReader(`{"peer_id":"body-peer","community_id":"body-id"}`))
	if err != nil {
		t.Fatal(err)
	}
	identity, ok = communityRequestID(bodyReq)
	if !ok || identity.peerID != "body-peer" || identity.communityID != "body-id" {
		t.Fatalf("body identity = %+v, %v", identity, ok)
	}
	if communityRequestPath("/v1/peers") || communityRequestPath("/v1/peer-events") || communityRequestPath("/v1/info") {
		t.Fatal("peer lists and /v1/info must bypass the scheduler")
	}
	if !communityRequestPath("/v1/presence") || !communityRequestPath("/v1/wall") || !communityRequestPath("/v1/community/mod") {
		t.Fatal("heartbeat and wall refresh paths should be scheduled")
	}
}
