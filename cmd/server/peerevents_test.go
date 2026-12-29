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

// TestSharedHostAnswersPeerEventsWithoutWaiting checks that a server behind
// the proxy returns at once, and that a second read inside two seconds is refused.
func TestSharedHostAnswersPeerEventsWithoutWaiting(t *testing.T) {
	s, cid := wallChainFixture(t)
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, id)
	s.proxyFront = true
	if s.peerEventsHold() || s.peerEventWait() != 0 {
		t.Fatal("shared hosting should not hold the peer-event read")
	}
	started := time.Now()
	// The join event is already in the retained log; ask for events after it.
	rec := getPeerEvents(s, cid, id, 1)
	if time.Since(started) > time.Second {
		t.Fatalf("shared hosting waited %s", time.Since(started))
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("first read: %d %s", rec.Code, rec.Body.String())
	}
	var page struct {
		Events []peerEvent `json:"events"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Events) != 0 {
		t.Fatalf("events %+v", page.Events)
	}
	again := getPeerEvents(s, cid, id, 1)
	if again.Code != http.StatusTooManyRequests {
		t.Fatalf("tight read: %d %s", again.Code, again.Body.String())
	}
}

// TestDedicatedServerStillHoldsPeerEvents checks that a server without the
// proxy still keeps the 16-second wait and tells clients to long-poll.
func TestDedicatedServerStillHoldsPeerEvents(t *testing.T) {
	s := &Server{}
	if !s.peerEventsHold() || s.peerEventWait() != 16*time.Second {
		t.Fatalf("hold %v wait %s", s.peerEventsHold(), s.peerEventWait())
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
		t.Fatal("dedicated server should publish peer_events_hold")
	}
	s.proxyFront = true
	info = httptest.NewRecorder()
	s.handleServerInfo(info, httptest.NewRequest(http.MethodGet, "/v1/info", nil))
	if err := json.Unmarshal(info.Body.Bytes(), &held); err != nil {
		t.Fatal(err)
	}
	if held.PeerEventsHold {
		t.Fatal("shared hosting should not ask the client to long-poll")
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
