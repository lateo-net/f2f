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

// TestServerInfoIndexMemoryIsCreatorOnly checks that the public startup probe
// omits pressure details and that a signed member cannot obtain them.
func TestServerInfoIndexMemoryIsCreatorOnly(t *testing.T) {
	s, cid := wallChainFixture(t)
	creator, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, creator)
	if err := s.store.SetCreator(cid, creator.ID); err != nil {
		t.Fatal(err)
	}

	readInfo := func(id *protocol.PeerIdentity) *httptest.ResponseRecorder {
		ts := time.Now().Unix()
		payload := "info"
		q := url.Values{}
		q.Set("community_id", cid)
		q.Set("peer_id", id.ID)
		q.Set("timestamp", strconv.FormatInt(ts, 10))
		q.Set("signature", base64.StdEncoding.EncodeToString(id.Sign(cid, id.ID, ts, []byte(payload))))
		q.Set("public_key", base64.StdEncoding.EncodeToString(id.PublicKey))
		q.Set("community_signature", testCommunityProof(cid, id, ts, payload))
		rec := httptest.NewRecorder()
		s.handleServerInfo(rec, httptest.NewRequest(http.MethodGet, "/v1/info?"+q.Encode(), nil))
		return rec
	}

	public := httptest.NewRecorder()
	s.handleServerInfo(public, httptest.NewRequest(http.MethodGet, "/v1/info", nil))
	var publicBody map[string]any
	if err := json.Unmarshal(public.Body.Bytes(), &publicBody); err != nil {
		t.Fatal(err)
	}
	if _, ok := publicBody["index_memory"]; ok {
		t.Fatal("public info disclosed index memory")
	}
	if _, ok := publicBody["index_memory_percent"]; ok {
		t.Fatal("public info disclosed index memory percentage")
	}
	if _, ok := publicBody["exposure"]; ok {
		t.Fatal("public info disclosed exposure warnings")
	}

	creatorRec := readInfo(creator)
	if creatorRec.Code != http.StatusOK {
		t.Fatalf("creator info: %d %s", creatorRec.Code, creatorRec.Body.String())
	}
	var creatorBody map[string]any
	if err := json.Unmarshal(creatorRec.Body.Bytes(), &creatorBody); err != nil {
		t.Fatal(err)
	}
	if _, ok := creatorBody["index_memory"]; !ok {
		t.Fatal("creator did not receive index memory")
	}
	if _, ok := creatorBody["exposure"]; !ok {
		t.Fatal("creator did not receive exposure warnings")
	}

	member, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, member)
	memberRec := readInfo(member)
	if memberRec.Code != http.StatusForbidden {
		t.Fatalf("member info: %d %s", memberRec.Code, memberRec.Body.String())
	}
}
