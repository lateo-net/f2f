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

func communityItemResponseBody(t *testing.T, cid string, id *protocol.PeerIdentity, kind, itemID, responseKind string, raw []byte) []byte {
	t.Helper()
	ts := time.Now().Unix()
	payload := protocol.CommunityItemResponsePayload(kind, itemID, responseKind)
	sig := id.Sign(cid, id.ID, ts, []byte(payload))
	communitySig := testCommunityKey(cid).Sign(cid, id.ID, ts, []byte(payload))
	body, err := json.Marshal(map[string]any{
		"community_id": cid, "peer_id": id.ID, "id": itemID,
		"body": base64.StdEncoding.EncodeToString(raw), "timestamp": ts,
		"signature":           base64.StdEncoding.EncodeToString(sig),
		"public_key":          base64.StdEncoding.EncodeToString(id.PublicKey),
		"community_signature": base64.StdEncoding.EncodeToString(communitySig),
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func communityItemResponsesRequest(t *testing.T, cid string, id *protocol.PeerIdentity, kind, responseKind string, archived bool) *http.Request {
	t.Helper()
	ts := time.Now().Unix()
	payload := protocol.CommunityItemResponsesPayload(kind, responseKind, archived)
	sig := id.Sign(cid, id.ID, ts, []byte(payload))
	communitySig := testCommunityKey(cid).Sign(cid, id.ID, ts, []byte(payload))
	q := url.Values{}
	q.Set("community_id", cid)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", strconv.FormatInt(ts, 10))
	q.Set("signature", base64.StdEncoding.EncodeToString(sig))
	q.Set("public_key", base64.StdEncoding.EncodeToString(id.PublicKey))
	q.Set("community_signature", base64.StdEncoding.EncodeToString(communitySig))
	path := "/v1/community/polls/votes"
	if kind == protocol.CommunityItemIdea {
		path = "/v1/community/ideas/reactions"
	}
	if archived {
		path += "/archives"
	}
	req := httptest.NewRequest(http.MethodGet, path+"?"+q.Encode(), nil)
	req.RemoteAddr = "192.0.2.10:12345"
	return req
}

func createResponseTestItem(t *testing.T, s *Server, cid string, id *protocol.PeerIdentity, kind string, anonymous bool) protocol.CommunityItemView {
	t.Helper()
	body := communityItemCreateBody(t, cid, id, kind, anonymous, []byte("encrypted-"+kind))
	req := httptest.NewRequest(http.MethodPost, "/v1/community/"+kind, bytes.NewReader(body))
	req.RemoteAddr = "192.0.2.10:12345"
	rec := httptest.NewRecorder()
	s.handleCreateCommunityItem(rec, req, kind)
	if rec.Code != http.StatusOK {
		t.Fatalf("create %s: %d %s", kind, rec.Code, rec.Body.String())
	}
	var view protocol.CommunityItemView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	return view
}

func TestCommunityItemVoteAndReactionHandlers(t *testing.T) {
	s, cid, member, moderator, other := newCommunityItemFixture(t)
	poll := createResponseTestItem(t, s, cid, member, protocol.CommunityItemPoll, false)
	idea := createResponseTestItem(t, s, cid, member, protocol.CommunityItemIdea, true)

	voteBody := communityItemResponseBody(t, cid, other, protocol.CommunityItemPoll, poll.ID, protocol.CommunityItemVote, []byte("vote-one"))
	voteReq := httptest.NewRequest(http.MethodPost, "/v1/community/poll/vote", bytes.NewReader(voteBody))
	voteReq.RemoteAddr = "192.0.2.10:12345"
	voteRec := httptest.NewRecorder()
	s.handleCommunityItemResponse(voteRec, voteReq, protocol.CommunityItemPoll, protocol.CommunityItemVote)
	if voteRec.Code != http.StatusNoContent {
		t.Fatalf("vote: %d %s", voteRec.Code, voteRec.Body.String())
	}

	// Replacing a vote keeps one row for the same member.
	voteBody = communityItemResponseBody(t, cid, other, protocol.CommunityItemPoll, poll.ID, protocol.CommunityItemVote, []byte("vote-two"))
	voteReq = httptest.NewRequest(http.MethodPost, "/v1/community/poll/vote", bytes.NewReader(voteBody))
	voteReq.RemoteAddr = "192.0.2.10:12345"
	voteRec = httptest.NewRecorder()
	s.handleCommunityItemResponse(voteRec, voteReq, protocol.CommunityItemPoll, protocol.CommunityItemVote)
	if voteRec.Code != http.StatusNoContent {
		t.Fatalf("replace vote: %d %s", voteRec.Code, voteRec.Body.String())
	}

	reactionBody := communityItemResponseBody(t, cid, other, protocol.CommunityItemIdea, idea.ID, protocol.CommunityItemReaction, []byte("reaction"))
	reactionReq := httptest.NewRequest(http.MethodPost, "/v1/community/idea/react", bytes.NewReader(reactionBody))
	reactionReq.RemoteAddr = "192.0.2.10:12345"
	reactionRec := httptest.NewRecorder()
	s.handleCommunityItemResponse(reactionRec, reactionReq, protocol.CommunityItemIdea, protocol.CommunityItemReaction)
	if reactionRec.Code != http.StatusNoContent {
		t.Fatalf("reaction: %d %s", reactionRec.Code, reactionRec.Body.String())
	}

	listRec := httptest.NewRecorder()
	s.handleListCommunityItemResponses(listRec, communityItemResponsesRequest(t, cid, member, protocol.CommunityItemPoll, protocol.CommunityItemVote, false), protocol.CommunityItemPoll, protocol.CommunityItemVote, false)
	var votes struct {
		Responses []protocol.CommunityItemResponseView `json:"responses"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &votes); err != nil {
		t.Fatal(err)
	}
	if listRec.Code != http.StatusOK || len(votes.Responses) != 1 || votes.Responses[0].Body != base64.StdEncoding.EncodeToString([]byte("vote-two")) {
		t.Fatalf("votes = %d %+v", listRec.Code, votes)
	}

	// A reaction is readable by an ordinary admitted member, not only by the moderator.
	reactionListRec := httptest.NewRecorder()
	s.handleListCommunityItemResponses(reactionListRec, communityItemResponsesRequest(t, cid, member, protocol.CommunityItemIdea, protocol.CommunityItemReaction, false), protocol.CommunityItemIdea, protocol.CommunityItemReaction, false)
	if reactionListRec.Code != http.StatusOK {
		t.Fatalf("reaction list: %d %s", reactionListRec.Code, reactionListRec.Body.String())
	}

	archiveBody := communityItemActionBody(t, cid, member, protocol.CommunityItemPoll, poll.ID, protocol.CommunityItemArchive)
	archiveReq := httptest.NewRequest(http.MethodPost, "/v1/community/poll/action", bytes.NewReader(archiveBody))
	archiveReq.RemoteAddr = "192.0.2.10:12345"
	archiveRec := httptest.NewRecorder()
	s.handleCommunityItemAction(archiveRec, archiveReq, protocol.CommunityItemPoll)
	if archiveRec.Code != http.StatusNoContent {
		t.Fatalf("archive: %d %s", archiveRec.Code, archiveRec.Body.String())
	}
	lateVoteBody := communityItemResponseBody(t, cid, other, protocol.CommunityItemPoll, poll.ID, protocol.CommunityItemVote, []byte("late"))
	lateVoteReq := httptest.NewRequest(http.MethodPost, "/v1/community/poll/vote", bytes.NewReader(lateVoteBody))
	lateVoteReq.RemoteAddr = "192.0.2.10:12345"
	lateVoteRec := httptest.NewRecorder()
	s.handleCommunityItemResponse(lateVoteRec, lateVoteReq, protocol.CommunityItemPoll, protocol.CommunityItemVote)
	if lateVoteRec.Code != http.StatusConflict {
		t.Fatalf("archived vote: %d %s", lateVoteRec.Code, lateVoteRec.Body.String())
	}

	deleteBody := communityItemActionBody(t, cid, moderator, protocol.CommunityItemPoll, poll.ID, protocol.CommunityItemDelete)
	deleteReq := httptest.NewRequest(http.MethodPost, "/v1/community/poll/action", bytes.NewReader(deleteBody))
	deleteReq.RemoteAddr = "192.0.2.10:12345"
	deleteRec := httptest.NewRecorder()
	s.handleCommunityItemAction(deleteRec, deleteReq, protocol.CommunityItemPoll)
	if deleteRec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", deleteRec.Code, deleteRec.Body.String())
	}
	archivedListRec := httptest.NewRecorder()
	s.handleListCommunityItemResponses(archivedListRec, communityItemResponsesRequest(t, cid, member, protocol.CommunityItemPoll, protocol.CommunityItemVote, true), protocol.CommunityItemPoll, protocol.CommunityItemVote, true)
	var archived struct {
		Responses []protocol.CommunityItemResponseView `json:"responses"`
	}
	if err := json.Unmarshal(archivedListRec.Body.Bytes(), &archived); err != nil {
		t.Fatal(err)
	}
	if len(archived.Responses) != 0 {
		t.Fatalf("deleted poll votes remained: %+v", archived.Responses)
	}
}
