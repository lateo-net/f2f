//go:build linux

package main

import (
	"bytes"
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

func communityItemCountRequest(t *testing.T, cid string, id *protocol.PeerIdentity, kind string) *http.Request {
	t.Helper()
	ts := time.Now().Unix()
	payload := protocol.CommunityItemCountPayload(kind)
	sig := id.Sign(cid, id.ID, ts, []byte(payload))
	communitySig := testCommunityKey(cid).Sign(cid, id.ID, ts, []byte(payload))
	q := url.Values{}
	q.Set("community_id", cid)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", strconv.FormatInt(ts, 10))
	q.Set("signature", base64.StdEncoding.EncodeToString(sig))
	q.Set("public_key", base64.StdEncoding.EncodeToString(id.PublicKey))
	q.Set("community_signature", base64.StdEncoding.EncodeToString(communitySig))
	req := httptest.NewRequest(http.MethodGet, "/v1/community/"+kind+"s/count?"+q.Encode(), nil)
	req.RemoteAddr = "192.0.2.10:12345"
	return req
}

func TestCommunityItemCountHandler(t *testing.T) {
	s, cid, member, _, _ := newCommunityItemFixture(t)
	poll := createResponseTestItem(t, s, cid, member, protocol.CommunityItemPoll, false)
	rec := httptest.NewRecorder()
	s.handleCountCommunityItems(rec, communityItemCountRequest(t, cid, member, protocol.CommunityItemPoll), protocol.CommunityItemPoll)
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || body["count"] != float64(1) {
		t.Fatalf("count response = %d %+v", rec.Code, body)
	}
	if _, ok := body["items"]; ok {
		t.Fatal("count endpoint returned item bodies")
	}

	archiveBody := communityItemActionBody(t, cid, member, protocol.CommunityItemPoll, poll.ID, protocol.CommunityItemArchive)
	archiveReq := httptest.NewRequest(http.MethodPost, "/v1/community/poll/action", bytes.NewReader(archiveBody))
	archiveReq.RemoteAddr = "192.0.2.10:12345"
	archiveRec := httptest.NewRecorder()
	s.handleCommunityItemAction(archiveRec, archiveReq, protocol.CommunityItemPoll)
	if archiveRec.Code != http.StatusNoContent {
		t.Fatalf("archive: %d %s", archiveRec.Code, archiveRec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleCountCommunityItems(rec, communityItemCountRequest(t, cid, member, protocol.CommunityItemPoll), protocol.CommunityItemPoll)
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["count"] != float64(0) {
		t.Fatalf("count after archive = %+v", body)
	}
}

// TestPresencePublishesCommunityItemCounts checks that count metadata travels
// with the normal presence heartbeat rather than a separate count request.
func TestPresencePublishesCommunityItemCounts(t *testing.T) {
	s, cid := wallChainFixture(t)
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	rec := postPresence(s, cid, id, "", true)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("initial presence: %d", rec.Code)
	}
	if got := rec.Header().Get(protocol.PollsCountHeader); got != "0" {
		t.Fatalf("initial poll count header = %q", got)
	}
	if got := rec.Header().Get(protocol.IdeasCountHeader); got != "0" {
		t.Fatalf("initial idea count header = %q", got)
	}
	if _, err := s.store.CreateCommunityItem(cid, protocol.CommunityItemPoll, id.ID, []byte("poll"), false, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.CreateCommunityItem(cid, protocol.CommunityItemIdea, id.ID, []byte("idea"), true, 2); err != nil {
		t.Fatal(err)
	}
	rec = postPresence(s, cid, id, "", true)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("second presence: %d", rec.Code)
	}
	if got := rec.Header().Get(protocol.PollsCountHeader); got != "1" {
		t.Fatalf("poll count header = %q", got)
	}
	if got := rec.Header().Get(protocol.IdeasCountHeader); got != "1" {
		t.Fatalf("idea count header = %q", got)
	}
}
