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
	sig := id.Sign(cid, id.ID, ts, []byte("events"))
	q := url.Values{}
	q.Set("community_id", cid)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", strconv.FormatInt(ts, 10))
	q.Set("signature", base64.StdEncoding.EncodeToString(sig))
	q.Set("public_key", base64.StdEncoding.EncodeToString(id.PublicKey))
	q.Set("since", strconv.FormatInt(since, 10))
	rec := httptest.NewRecorder()
	s.handlePeerEvents(rec, httptest.NewRequest(http.MethodGet, "/v1/peer-events?"+q.Encode(), nil))
	return rec
}

// TestSharedHostAnswersPeerEventsWithoutWaiting checks that a server behind
// the proxy returns at once, and that a second read inside two seconds is refused.
func TestSharedHostAnswersPeerEventsWithoutWaiting(t *testing.T) {
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	const cid = "abcdef0123456789abcdef0123456789"
	s := &Server{
		communities: map[string]*Community{cid: {peers: map[string]*PeerInfo{}, peerWake: make(chan struct{})}},
		lockouts:    map[string]*lockout{},
		proxyFront:  true,
	}
	if s.peerEventsHold() || s.peerEventWait() != 0 {
		t.Fatal("shared hosting should not hold the peer-event read")
	}
	started := time.Now()
	rec := getPeerEvents(s, cid, id, 0)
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
	again := getPeerEvents(s, cid, id, 0)
	if again.Code != http.StatusTooManyRequests {
		t.Fatalf("tight read: %d %s", again.Code, again.Body.String())
	}
}

// TestDedicatedServerStillHoldsPeerEvents checks that a server without the
// proxy still keeps the 20-second wait and tells clients to long-poll.
func TestDedicatedServerStillHoldsPeerEvents(t *testing.T) {
	s := &Server{}
	if !s.peerEventsHold() || s.peerEventWait() != 20*time.Second {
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
