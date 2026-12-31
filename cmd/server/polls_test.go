//go:build linux

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"f2f/internal/protocol"
)

// newCommunityItemFixture creates an approved community with a moderator and
// two admitted members, so handler tests exercise the real authorization path.
func newCommunityItemFixture(t *testing.T) (*Server, string, *protocol.PeerIdentity, *protocol.PeerIdentity, *protocol.PeerIdentity) {
	t.Helper()
	s, cid := wallChainFixture(t)
	member, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	moderator, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	other, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store.SetCreator(cid, moderator.ID); err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, member)
	announcePresence(t, s, cid, moderator)
	announcePresence(t, s, cid, other)
	return s, cid, member, moderator, other
}

func communityItemCreateBody(t *testing.T, cid string, id *protocol.PeerIdentity, kind string, anonymous bool, raw []byte) []byte {
	t.Helper()
	ts := time.Now().Unix()
	payload := protocol.CommunityItemCreatePayload(kind, anonymous, raw)
	sig := id.Sign(cid, id.ID, ts, []byte(payload))
	communitySig := testCommunityKey(cid).Sign(cid, id.ID, ts, []byte(payload))
	body, err := json.Marshal(map[string]any{
		"community_id":        cid,
		"peer_id":             id.ID,
		"body":                base64.StdEncoding.EncodeToString(raw),
		"anonymous":           anonymous,
		"timestamp":           ts,
		"signature":           base64.StdEncoding.EncodeToString(sig),
		"public_key":          base64.StdEncoding.EncodeToString(id.PublicKey),
		"community_signature": base64.StdEncoding.EncodeToString(communitySig),
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func communityItemActionBody(t *testing.T, cid string, id *protocol.PeerIdentity, kind, itemID, action string) []byte {
	t.Helper()
	ts := time.Now().Unix()
	payload := protocol.CommunityItemActionPayload(kind, itemID, action)
	sig := id.Sign(cid, id.ID, ts, []byte(payload))
	communitySig := testCommunityKey(cid).Sign(cid, id.ID, ts, []byte(payload))
	body, err := json.Marshal(map[string]any{
		"community_id":        cid,
		"peer_id":             id.ID,
		"id":                  itemID,
		"action":              action,
		"timestamp":           ts,
		"signature":           base64.StdEncoding.EncodeToString(sig),
		"public_key":          base64.StdEncoding.EncodeToString(id.PublicKey),
		"community_signature": base64.StdEncoding.EncodeToString(communitySig),
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func communityItemListRequest(t *testing.T, cid string, id *protocol.PeerIdentity, kind string, archived bool) *http.Request {
	t.Helper()
	ts := time.Now().Unix()
	payload := protocol.CommunityItemReadPayload(kind, archived)
	sig := id.Sign(cid, id.ID, ts, []byte(payload))
	communitySig := testCommunityKey(cid).Sign(cid, id.ID, ts, []byte(payload))
	q := url.Values{}
	q.Set("community_id", cid)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", strconv.FormatInt(ts, 10))
	q.Set("signature", base64.StdEncoding.EncodeToString(sig))
	q.Set("public_key", base64.StdEncoding.EncodeToString(id.PublicKey))
	q.Set("community_signature", base64.StdEncoding.EncodeToString(communitySig))
	req := httptest.NewRequest(http.MethodGet, "/v1/community/items?"+q.Encode(), nil)
	req.RemoteAddr = "192.0.2.10:12345"
	return req
}

func TestCommunityItemCreateListAndAnonymousView(t *testing.T) {
	s, cid, member, _, _ := newCommunityItemFixture(t)
	var logs bytes.Buffer
	previousLogOutput := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previousLogOutput) })
	raw := []byte("encrypted-idea-body")
	body := communityItemCreateBody(t, cid, member, protocol.CommunityItemIdea, true, raw)
	req := httptest.NewRequest(http.MethodPost, "/v1/community/idea", bytes.NewReader(body))
	req.RemoteAddr = "192.0.2.10:12345"
	rec := httptest.NewRecorder()
	s.handleCreateCommunityItem(rec, req, protocol.CommunityItemIdea)
	if rec.Code != http.StatusOK {
		t.Fatalf("create idea: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(logs.String(), "community item created kind=idea") {
		t.Fatalf("missing create log: %s", logs.String())
	}
	if strings.Contains(logs.String(), "encrypted-idea-body") || strings.Contains(logs.String(), base64.StdEncoding.EncodeToString(raw)) {
		t.Fatal("create log exposed the item body")
	}
	var created protocol.CommunityItemView
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !protocol.ValidCommunityItemID(created.ID) || created.Creator != "" || !created.Anonymous {
		t.Fatalf("anonymous idea view = %+v", created)
	}

	listReq := communityItemListRequest(t, cid, member, protocol.CommunityItemIdea, false)
	listRec := httptest.NewRecorder()
	s.handleListCommunityItems(listRec, listReq, protocol.CommunityItemIdea, false)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list ideas: %d %s", listRec.Code, listRec.Body.String())
	}
	if strings.Contains(logs.String(), "community item listed kind=idea") {
		t.Fatalf("routine list read must not spam the server log: %s", logs.String())
	}
	var listed struct {
		Items []protocol.CommunityItemView `json:"items"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Items) != 1 || listed.Items[0].Creator != "" || listed.Items[0].Body != created.Body {
		t.Fatalf("listed anonymous idea = %+v", listed.Items)
	}
}

func TestCommunityItemLimitsAndArchiveOnDemand(t *testing.T) {
	s, cid, member, moderator, other := newCommunityItemFixture(t)
	create := func(id *protocol.PeerIdentity, kind string, raw string) protocol.CommunityItemView {
		t.Helper()
		body := communityItemCreateBody(t, cid, id, kind, false, []byte(raw))
		req := httptest.NewRequest(http.MethodPost, "/v1/community/poll", bytes.NewReader(body))
		req.RemoteAddr = "192.0.2.10:12345"
		rec := httptest.NewRecorder()
		s.handleCreateCommunityItem(rec, req, kind)
		if rec.Code != http.StatusOK {
			t.Fatalf("create %s: %d %s", raw, rec.Code, rec.Body.String())
		}
		var view protocol.CommunityItemView
		if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		return view
	}

	first := create(member, protocol.CommunityItemPoll, "poll-one")
	create(member, protocol.CommunityItemPoll, "poll-two")
	thirdBody := communityItemCreateBody(t, cid, member, protocol.CommunityItemPoll, false, []byte("poll-three"))
	thirdReq := httptest.NewRequest(http.MethodPost, "/v1/community/poll", bytes.NewReader(thirdBody))
	thirdReq.RemoteAddr = "192.0.2.10:12345"
	thirdRec := httptest.NewRecorder()
	s.handleCreateCommunityItem(thirdRec, thirdReq, protocol.CommunityItemPoll)
	if thirdRec.Code != http.StatusTooManyRequests {
		t.Fatalf("third member poll: %d %s", thirdRec.Code, thirdRec.Body.String())
	}
	create(moderator, protocol.CommunityItemPoll, "moderator-poll")

	archiveBody := communityItemActionBody(t, cid, member, protocol.CommunityItemPoll, first.ID, protocol.CommunityItemArchive)
	archiveReq := httptest.NewRequest(http.MethodPost, "/v1/community/poll/action", bytes.NewReader(archiveBody))
	archiveReq.RemoteAddr = "192.0.2.10:12345"
	archiveRec := httptest.NewRecorder()
	s.handleCommunityItemAction(archiveRec, archiveReq, protocol.CommunityItemPoll)
	if archiveRec.Code != http.StatusNoContent {
		t.Fatalf("archive: %d %s", archiveRec.Code, archiveRec.Body.String())
	}

	archiveListReq := communityItemListRequest(t, cid, member, protocol.CommunityItemPoll, true)
	archiveListRec := httptest.NewRecorder()
	s.handleListCommunityItems(archiveListRec, archiveListReq, protocol.CommunityItemPoll, true)
	if archiveListRec.Code != http.StatusOK {
		t.Fatalf("archive list: %d %s", archiveListRec.Code, archiveListRec.Body.String())
	}
	var archived struct {
		Items []protocol.CommunityItemView `json:"items"`
	}
	if err := json.Unmarshal(archiveListRec.Body.Bytes(), &archived); err != nil {
		t.Fatal(err)
	}
	if len(archived.Items) != 1 || archived.Items[0].ID != first.ID {
		t.Fatalf("archived items = %+v", archived.Items)
	}

	forbiddenBody := communityItemActionBody(t, cid, other, protocol.CommunityItemPoll, first.ID, protocol.CommunityItemDelete)
	forbiddenReq := httptest.NewRequest(http.MethodPost, "/v1/community/poll/action", bytes.NewReader(forbiddenBody))
	forbiddenReq.RemoteAddr = "192.0.2.10:12345"
	forbiddenRec := httptest.NewRecorder()
	s.handleCommunityItemAction(forbiddenRec, forbiddenReq, protocol.CommunityItemPoll)
	if forbiddenRec.Code != http.StatusForbidden {
		t.Fatalf("other member delete: %d %s", forbiddenRec.Code, forbiddenRec.Body.String())
	}

	deleteBody := communityItemActionBody(t, cid, moderator, protocol.CommunityItemPoll, first.ID, protocol.CommunityItemDelete)
	deleteReq := httptest.NewRequest(http.MethodPost, "/v1/community/poll/action", bytes.NewReader(deleteBody))
	deleteReq.RemoteAddr = "192.0.2.10:12345"
	deleteRec := httptest.NewRecorder()
	s.handleCommunityItemAction(deleteRec, deleteReq, protocol.CommunityItemPoll)
	if deleteRec.Code != http.StatusNoContent {
		t.Fatalf("moderator delete: %d %s", deleteRec.Code, deleteRec.Body.String())
	}
	archiveListRec = httptest.NewRecorder()
	s.handleListCommunityItems(archiveListRec, communityItemListRequest(t, cid, member, protocol.CommunityItemPoll, true), protocol.CommunityItemPoll, true)
	if err := json.Unmarshal(archiveListRec.Body.Bytes(), &archived); err != nil {
		t.Fatal(err)
	}
	if len(archived.Items) != 0 {
		t.Fatalf("deleted archived item returned: %+v", archived.Items)
	}
}
