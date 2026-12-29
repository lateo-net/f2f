//go:build linux

package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"f2f/internal/protocol"
)

// getPeerEvents signs one peer-event read.
func getPeerEvents(s *Server, cid string, id *protocol.PeerIdentity, since int64) *httptest.ResponseRecorder {
	ts := time.Now().Unix()
	payload := "events"
	sig := id.Sign(cid, id.ID, ts, []byte(payload))
	q := url.Values{}
	q.Set("community_id", cid)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", strconv.FormatInt(ts, 10))
	q.Set("signature", base64.StdEncoding.EncodeToString(sig))
	q.Set("public_key", base64.StdEncoding.EncodeToString(id.PublicKey))
	q.Set("community_signature", testCommunityProof(cid, id, ts, payload))
	q.Set("since", strconv.FormatInt(since, 10))
	rec := httptest.NewRecorder()
	s.handlePeerEvents(rec, httptest.NewRequest(http.MethodGet, "/v1/peer-events?"+q.Encode(), nil))
	return rec
}

// TestServerHoldsPeerEvents checks that the server keeps the 16-second wait
// and tells clients to long-poll.
func TestServerHoldsPeerEvents(t *testing.T) {
	s := &Server{}
	if !s.peerEventsHold() || peerEventHold != 16*time.Second {
		t.Fatalf("hold %v wait %s", s.peerEventsHold(), peerEventHold)
	}
}

// TestPeerEventsReturnsWhenAnEventIsAlreadyQueued checks that a read does not
// wait when the retained log already has a newer event.
func TestPeerEventsReturnsWhenAnEventIsAlreadyQueued(t *testing.T) {
	s, cid := wallChainFixture(t)
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, id)
	started := time.Now()
	rec := getPeerEvents(s, cid, id, 0)
	if time.Since(started) > time.Second {
		t.Fatalf("queued event waited %s", time.Since(started))
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("read: %d %s", rec.Code, rec.Body.String())
	}
	var page struct {
		Events []peerEvent `json:"events"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Events) == 0 {
		t.Fatal("expected the join event")
	}
}

// TestServerInfoPublishesPeerEventHold checks the flag a client reads before it long-polls.
func TestServerInfoPublishesPeerEventHold(t *testing.T) {
	s := &Server{}
	info := httptest.NewRecorder()
	s.handleServerInfo(info, httptest.NewRequest(http.MethodGet, "/v1/info", nil))
	var held struct {
		PeerEventsHold bool `json:"peer_events_hold"`
	}
	if err := json.Unmarshal(info.Body.Bytes(), &held); err != nil {
		t.Fatal(err)
	}
	if !held.PeerEventsHold {
		t.Fatal("server should publish peer_events_hold")
	}
}

// TestPeerEventsSinceDetectsSequenceReset checks that a client cursor ahead of
// the server sequence asks for a full refresh instead of remaining stuck.
func TestPeerEventsSinceDetectsSequenceReset(t *testing.T) {
	c := &Community{
		peerSeq: 2,
		peerLog: []peerEvent{{Seq: 1}, {Seq: 2}},
	}
	events, reset := peerEventsSince(c, 10)
	if !reset || len(events) != 0 {
		t.Fatalf("events=%v reset=%v, want an empty reset page", events, reset)
	}
}
