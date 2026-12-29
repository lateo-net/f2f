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
	"strings"
	"testing"
	"time"

	"f2f/internal/protocol"
)

// TestWallPostFlag checks that only the moderator can close the wall, and that a member can read the flag.
func TestWallPostFlag(t *testing.T) {
	s, cid := wallChainFixture(t)
	mod, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	member, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store.SetCreator(cid, mod.ID); err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, mod)
	announcePresence(t, s, cid, member)
	if rec := postWallFlag(s, cid, member, true); rec.Code != http.StatusForbidden {
		t.Fatalf("member: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postWallFlag(s, cid, mod, true); rec.Code != http.StatusNoContent {
		t.Fatalf("set: %d %s", rec.Code, rec.Body.String())
	}
	view := getWallFlag(t, s, cid, member)
	if !view.ModOnly || view.Creator != mod.ID {
		t.Fatalf("read: %+v", view)
	}
	if rec := postWallFlag(s, cid, mod, false); rec.Code != http.StatusNoContent {
		t.Fatalf("open: %d %s", rec.Code, rec.Body.String())
	}
	view = getWallFlag(t, s, cid, member)
	if view.ModOnly {
		t.Fatal("flag stayed closed")
	}
	if err := s.store.Ban(cid, mod.ID); err != nil {
		t.Fatal(err)
	}
	if rec := postWallFlag(s, cid, mod, true); rec.Code != http.StatusForbidden {
		t.Fatalf("banned: %d %s", rec.Code, rec.Body.String())
	}
}

type wallFlagView struct {
	ModOnly bool   `json:"mod_only"`
	Creator string `json:"creator"`
}

// postWallFlag signs wallpost|mod or wallpost|all.
func postWallFlag(s *Server, cid string, id *protocol.PeerIdentity, modOnly bool) *httptest.ResponseRecorder {
	mode := "all"
	if modOnly {
		mode = "mod"
	}
	ts := time.Now().Unix()
	sig := id.Sign(cid, id.ID, ts, []byte("wallpost|"+mode))
	body, _ := json.Marshal(map[string]any{
		"community_id": cid,
		"peer_id":      id.ID,
		"mod_only":     modOnly,
		"timestamp":    ts,
		"signature":    base64.StdEncoding.EncodeToString(sig),
		"public_key":   base64.StdEncoding.EncodeToString(id.PublicKey),
	})
	rec := httptest.NewRecorder()
	s.handleWallPost(rec, httptest.NewRequest(http.MethodPost, "/v1/community/wall-post", bytes.NewReader(body)))
	return rec
}

// getWallFlag reads the flag as a signed member.
func getWallFlag(t *testing.T, s *Server, cid string, id *protocol.PeerIdentity) wallFlagView {
	t.Helper()
	announcePresence(t, s, cid, id)
	ts := time.Now().Unix()
	payload := "wallpost-read"
	sig := id.Sign(cid, id.ID, ts, []byte(payload))
	q := url.Values{}
	q.Set("community_id", cid)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", strconv.FormatInt(ts, 10))
	q.Set("signature", base64.StdEncoding.EncodeToString(sig))
	q.Set("public_key", base64.StdEncoding.EncodeToString(id.PublicKey))
	q.Set("community_signature", testCommunityProof(cid, id, ts, payload))
	rec := httptest.NewRecorder()
	s.handleWallPost(rec, httptest.NewRequest(http.MethodGet, "/v1/community/wall-post?"+q.Encode(), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("read: %d %s", rec.Code, rec.Body.String())
	}
	var view wallFlagView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("unexpected body: %s", rec.Body.String())
	}
	return view
}
