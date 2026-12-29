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

// communityItemMutationBody signs one report or ignore request for a handler test.
func communityItemMutationBody(t *testing.T, cid string, id *protocol.PeerIdentity, kind, itemID, payload string) []byte {
	t.Helper()
	ts := time.Now().Unix()
	sig := id.Sign(cid, id.ID, ts, []byte(payload))
	communitySig := testCommunityKey(cid).Sign(cid, id.ID, ts, []byte(payload))
	body, err := json.Marshal(map[string]any{
		"community_id":        cid,
		"peer_id":             id.ID,
		"id":                  itemID,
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

// communityItemReportsRequest builds a signed moderator report-list GET request.
func communityItemReportsRequest(t *testing.T, cid string, id *protocol.PeerIdentity, kind string) *http.Request {
	t.Helper()
	ts := time.Now().Unix()
	payload := protocol.CommunityItemReportsPayload(kind)
	sig := id.Sign(cid, id.ID, ts, []byte(payload))
	communitySig := testCommunityKey(cid).Sign(cid, id.ID, ts, []byte(payload))
	q := url.Values{}
	q.Set("community_id", cid)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", strconv.FormatInt(ts, 10))
	q.Set("signature", base64.StdEncoding.EncodeToString(sig))
	q.Set("public_key", base64.StdEncoding.EncodeToString(id.PublicKey))
	q.Set("community_signature", base64.StdEncoding.EncodeToString(communitySig))
	req := httptest.NewRequest(http.MethodGet, "/v1/community/items/reports?"+q.Encode(), nil)
	req.RemoteAddr = "192.0.2.10:12345"
	return req
}

// TestCommunityItemAnonymousMineAndReportPermissions checks anonymous ownership and report roles.
func TestCommunityItemAnonymousMineAndReportPermissions(t *testing.T) {
	s, cid, member, moderator, other := newCommunityItemFixture(t)
	raw := []byte("encrypted-anonymous-idea")
	createBody := communityItemCreateBody(t, cid, member, protocol.CommunityItemIdea, true, raw)
	createReq := httptest.NewRequest(http.MethodPost, "/v1/community/idea", bytes.NewReader(createBody))
	createReq.RemoteAddr = "192.0.2.10:12345"
	createRec := httptest.NewRecorder()
	s.handleCreateCommunityItem(createRec, createReq, protocol.CommunityItemIdea)
	if createRec.Code != http.StatusOK {
		t.Fatalf("create: %d %s", createRec.Code, createRec.Body.String())
	}
	var created protocol.CommunityItemView
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !created.Mine || created.Creator != "" {
		t.Fatalf("creator view = %+v", created)
	}

	listOther := communityItemListRequest(t, cid, other, protocol.CommunityItemIdea, false)
	listOtherRec := httptest.NewRecorder()
	s.handleListCommunityItems(listOtherRec, listOther, protocol.CommunityItemIdea, false)
	var listed struct {
		Items []protocol.CommunityItemView `json:"items"`
		Count int                          `json:"count"`
	}
	if err := json.Unmarshal(listOtherRec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if listOtherRec.Code != http.StatusOK || listed.Count != 1 || len(listed.Items) != 1 || listed.Items[0].Mine || listed.Items[0].Creator != "" {
		t.Fatalf("other view = %d %+v", listOtherRec.Code, listed)
	}

	reportPayload := protocol.CommunityItemReportPayload(protocol.CommunityItemIdea, created.ID)
	reportBody := communityItemMutationBody(t, cid, other, protocol.CommunityItemIdea, created.ID, reportPayload)
	reportReq := httptest.NewRequest(http.MethodPost, "/v1/community/idea/report", bytes.NewReader(reportBody))
	reportReq.RemoteAddr = "192.0.2.10:12345"
	reportRec := httptest.NewRecorder()
	s.handleCommunityItemReport(reportRec, reportReq, protocol.CommunityItemIdea)
	if reportRec.Code != http.StatusOK {
		t.Fatalf("report: %d %s", reportRec.Code, reportRec.Body.String())
	}

	ownBody := communityItemMutationBody(t, cid, member, protocol.CommunityItemIdea, created.ID, reportPayload)
	ownReq := httptest.NewRequest(http.MethodPost, "/v1/community/idea/report", bytes.NewReader(ownBody))
	ownReq.RemoteAddr = "192.0.2.10:12345"
	ownRec := httptest.NewRecorder()
	s.handleCommunityItemReport(ownRec, ownReq, protocol.CommunityItemIdea)
	if ownRec.Code != http.StatusForbidden {
		t.Fatalf("own report: %d %s", ownRec.Code, ownRec.Body.String())
	}

	memberListRec := httptest.NewRecorder()
	s.handleListCommunityItemReports(memberListRec, communityItemReportsRequest(t, cid, other, protocol.CommunityItemIdea), protocol.CommunityItemIdea)
	if memberListRec.Code != http.StatusForbidden {
		t.Fatalf("member report list: %d", memberListRec.Code)
	}
	modListRec := httptest.NewRecorder()
	s.handleListCommunityItemReports(modListRec, communityItemReportsRequest(t, cid, moderator, protocol.CommunityItemIdea), protocol.CommunityItemIdea)
	var reportList struct {
		Reports []protocol.CommunityItemReport `json:"reports"`
		Count   int                            `json:"count"`
	}
	if err := json.Unmarshal(modListRec.Body.Bytes(), &reportList); err != nil {
		t.Fatal(err)
	}
	if modListRec.Code != http.StatusOK || reportList.Count != 1 || len(reportList.Reports) != 1 || reportList.Reports[0].PeerID != other.ID {
		t.Fatalf("moderator reports = %d %+v", modListRec.Code, reportList)
	}

	ignorePayload := protocol.CommunityItemIgnorePayload(protocol.CommunityItemIdea, created.ID)
	ignoreBody := communityItemMutationBody(t, cid, other, protocol.CommunityItemIdea, created.ID, ignorePayload)
	ignoreReq := httptest.NewRequest(http.MethodPost, "/v1/community/idea/report/ignore", bytes.NewReader(ignoreBody))
	ignoreReq.RemoteAddr = "192.0.2.10:12345"
	ignoreRec := httptest.NewRecorder()
	s.handleCommunityItemIgnore(ignoreRec, ignoreReq, protocol.CommunityItemIdea)
	if ignoreRec.Code != http.StatusForbidden {
		t.Fatalf("member ignore: %d", ignoreRec.Code)
	}
	ignoreBody = communityItemMutationBody(t, cid, moderator, protocol.CommunityItemIdea, created.ID, ignorePayload)
	ignoreReq = httptest.NewRequest(http.MethodPost, "/v1/community/idea/report/ignore", bytes.NewReader(ignoreBody))
	ignoreReq.RemoteAddr = "192.0.2.10:12345"
	ignoreRec = httptest.NewRecorder()
	s.handleCommunityItemIgnore(ignoreRec, ignoreReq, protocol.CommunityItemIdea)
	if ignoreRec.Code != http.StatusOK {
		t.Fatalf("moderator ignore: %d %s", ignoreRec.Code, ignoreRec.Body.String())
	}
}
