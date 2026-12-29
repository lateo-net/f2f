//go:build linux

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/storage"
)

const testCommunitySecret = "wall-chain-test-secret"

// testCommunityID returns a canonical identifier for the shared test fixture.
func testCommunityID() string {
	return protocol.CommunityID("wall-chain-test", testCommunitySecret)
}

// testCommunityKey derives the public/private key used by presence fixtures.
func testCommunityKey(cid string) *protocol.CommunityKey {
	key, err := protocol.DeriveCommunityKey(cid, testCommunitySecret)
	if err != nil {
		panic(err)
	}
	return key
}

// testCommunityProof signs the same route payload as the peer signature.
func testCommunityProof(cid string, id *protocol.PeerIdentity, ts int64, payload string) string {
	return testCommunityProofForPeer(cid, id.ID, id, ts, payload)
}

// testCommunityProofForPeer signs for a claimed peer identifier.
func testCommunityProofForPeer(cid, peerID string, id *protocol.PeerIdentity, ts int64, payload string) string {
	sig := testCommunityKey(cid).Sign(cid, peerID, ts, []byte(payload))
	return base64.StdEncoding.EncodeToString(sig)
}

// wallChainFixture is a server and an approved community with a public key.
// The in-memory map stays empty until a route explicitly loads the community.
func wallChainFixture(t *testing.T) (*Server, string) {
	t.Helper()
	st, err := storage.Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := &Server{
		store:       st,
		communities: map[string]*Community{},
		lockouts:    map[string]*lockout{},
	}
	cid := testCommunityID()
	key := testCommunityKey(cid)
	if err := st.CreateCommunity(cid, "", base64.StdEncoding.EncodeToString(key.PublicKey)); err != nil {
		t.Fatal(err)
	}
	return s, cid
}

// announcePresence is the only join path the wall will accept afterwards.
func announcePresence(t *testing.T, s *Server, cid string, id *protocol.PeerIdentity) {
	t.Helper()
	ts := time.Now().Unix()
	pub := base64.StdEncoding.EncodeToString(id.PublicKey)
	payload := protocol.PresenceBody("127.0.0.1:40000", "", pub, "")
	sig := id.Sign(cid, id.ID, ts, payload)
	body, _ := json.Marshal(map[string]any{
		"community_id":        cid,
		"community_signature": testCommunityProof(cid, id, ts, string(payload)),
		"peer_id":             id.ID,
		"endpoint":            "127.0.0.1:40000",
		"public_key":          pub,
		"timestamp":           ts,
		"signature":           base64.StdEncoding.EncodeToString(sig),
	})
	rec := httptest.NewRecorder()
	s.handlePresence(rec, httptest.NewRequest(http.MethodPost, "/v1/presence", bytes.NewReader(body)))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("presence: %d %s", rec.Code, rec.Body.String())
	}
}

// postChain appends one opaque record and returns the recorder.
func postChain(s *Server, cid string, id *protocol.PeerIdentity, kind, prev string, raw []byte) *httptest.ResponseRecorder {
	b64 := base64.StdEncoding.EncodeToString(raw)
	ts := time.Now().Unix()
	sig := id.Sign(cid, id.ID, ts, protocol.WallAppendPayload(prev, kind, b64))
	body, _ := json.Marshal(map[string]any{
		"community_id": cid,
		"peer_id":      id.ID,
		"kind":         kind,
		"prev":         prev,
		"body":         b64,
		"timestamp":    ts,
		"signature":    base64.StdEncoding.EncodeToString(sig),
		"public_key":   base64.StdEncoding.EncodeToString(id.PublicKey),
	})
	rec := httptest.NewRecorder()
	s.handleWall(rec, httptest.NewRequest(http.MethodPost, "/v1/wall", bytes.NewReader(body)))
	return rec
}

// postDrop asks the server to hide one record.
func postDrop(s *Server, cid string, id *protocol.PeerIdentity, hash string) *httptest.ResponseRecorder {
	ts := time.Now().Unix()
	sig := id.Sign(cid, id.ID, ts, protocol.WallDropPayload(hash))
	body, _ := json.Marshal(map[string]any{
		"community_id": cid,
		"peer_id":      id.ID,
		"kind":         "drop",
		"hash":         hash,
		"timestamp":    ts,
		"signature":    base64.StdEncoding.EncodeToString(sig),
		"public_key":   base64.StdEncoding.EncodeToString(id.PublicKey),
	})
	rec := httptest.NewRecorder()
	s.handleWall(rec, httptest.NewRequest(http.MethodPost, "/v1/wall", bytes.NewReader(body)))
	return rec
}

type wallChainView struct {
	Tip     string `json:"tip"`
	Legacy  string `json:"legacy"`
	Records []struct {
		Hash   string `json:"hash"`
		PeerID string `json:"peer_id"`
		Body   string `json:"body"`
		Kind   string `json:"kind"`
		At     int64  `json:"at"`
	} `json:"records"`
}

// getChain signs a wall read as a freshly admitted test peer.
func getChain(t *testing.T, s *Server, cid string) wallChainView {
	t.Helper()
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, id)
	ts := time.Now().Unix()
	payload := "wall-read"
	sig := id.Sign(cid, id.ID, ts, []byte(payload))
	q := url.Values{}
	q.Set("community_id", cid)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", strconv.FormatInt(ts, 10))
	q.Set("signature", base64.StdEncoding.EncodeToString(sig))
	q.Set("public_key", base64.StdEncoding.EncodeToString(id.PublicKey))
	q.Set("community_signature", testCommunityProof(cid, id, ts, payload))
	rec := httptest.NewRecorder()
	s.handleWall(rec, httptest.NewRequest(http.MethodGet, "/v1/wall?"+q.Encode(), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("get: %d %s", rec.Code, rec.Body.String())
	}
	var view wallChainView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	return view
}

// TestWallChainAppendDropAndLock covers admission, the chain, and a reserved wall.
func TestWallChainAppendDropAndLock(t *testing.T) {
	s, cid := wallChainFixture(t)
	author, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	other, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if rec := postChain(s, cid, author, "msg", "", []byte("one")); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not a member") {
		t.Fatalf("absent: %d %s", rec.Code, rec.Body.String())
	}
	if len(s.communities) != 0 {
		t.Fatal("a wall write created a community")
	}
	if err := s.store.SetCreator(cid, author.ID); err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, author)
	announcePresence(t, s, cid, other)
	first := postChain(s, cid, author, "msg", "", []byte("one"))
	if first.Code != http.StatusOK {
		t.Fatalf("append: %d %s", first.Code, first.Body.String())
	}
	var created struct {
		Hash string `json:"hash"`
		Tip  string `json:"tip"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &created); err != nil || created.Hash == "" || created.Tip != created.Hash {
		t.Fatalf("created: %s", first.Body.String())
	}
	stale := postChain(s, cid, other, "react", "", []byte("two"))
	if stale.Code != http.StatusConflict || !strings.HasPrefix(stale.Body.String(), "conflict\n"+created.Hash) {
		t.Fatalf("conflict: %d %s", stale.Code, stale.Body.String())
	}
	if view := getChain(t, s, cid); len(view.Records) != 1 || view.Tip != created.Hash || view.Records[0].At <= 0 {
		t.Fatalf("after conflict: %+v", view)
	}
	if rec := postDrop(s, cid, other, created.Hash); rec.Code != http.StatusForbidden {
		t.Fatalf("other drop: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postDrop(s, cid, author, created.Hash); rec.Code != http.StatusOK {
		t.Fatalf("author drop: %d %s", rec.Code, rec.Body.String())
	}
	view := getChain(t, s, cid)
	if len(view.Records) != 0 || view.Tip != created.Hash {
		t.Fatalf("hidden record still served or tip moved: %+v", view)
	}
	second := postChain(s, cid, other, "msg", created.Hash, []byte("three"))
	if second.Code != http.StatusOK {
		t.Fatalf("second: %d %s", second.Code, second.Body.String())
	}
	var again struct {
		Hash string `json:"hash"`
	}
	json.Unmarshal(second.Body.Bytes(), &again)
	if rec := postDrop(s, cid, author, again.Hash); rec.Code != http.StatusOK {
		t.Fatalf("moderator drop: %d %s", rec.Code, rec.Body.String())
	}
	blobPost, _ := json.Marshal(map[string]any{
		"community_id": cid,
		"peer_id":      author.ID,
		"blob":         base64.StdEncoding.EncodeToString([]byte("entire-wall")),
		"timestamp":    time.Now().Unix(),
		"signature":    base64.StdEncoding.EncodeToString(author.Sign(cid, author.ID, time.Now().Unix(), []byte("entire-wall"))),
		"public_key":   base64.StdEncoding.EncodeToString(author.PublicKey),
	})
	rec := httptest.NewRecorder()
	s.handleWall(rec, httptest.NewRequest(http.MethodPost, "/v1/wall", bytes.NewReader(blobPost)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("old blob: %d %s", rec.Code, rec.Body.String())
	}
	if err := s.store.SetSetting(wallPostSetting(cid), "mod"); err != nil {
		t.Fatal(err)
	}
	tip := getChain(t, s, cid).Tip
	if rec := postChain(s, cid, other, "msg", tip, []byte("nope")); rec.Code != http.StatusForbidden {
		t.Fatalf("locked member: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postChain(s, cid, other, "react", tip, []byte("ok")); rec.Code != http.StatusOK {
		t.Fatalf("locked react: %d %s", rec.Code, rec.Body.String())
	}
	tip = getChain(t, s, cid).Tip
	if rec := postChain(s, cid, author, "msg", tip, []byte("yes")); rec.Code != http.StatusOK {
		t.Fatalf("locked moderator: %d %s", rec.Code, rec.Body.String())
	}
}

// TestWallIgnoreIsModeratorOnly checks that a member cannot append an ignore
// and that the community creator can. The ciphertext stays opaque.
func TestWallIgnoreIsModeratorOnly(t *testing.T) {
	s, cid := wallChainFixture(t)
	author, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	member, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store.SetCreator(cid, author.ID); err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, author)
	announcePresence(t, s, cid, member)
	raw := []byte("opaque-ignore")
	if rec := postChain(s, cid, member, "ignore", "", raw); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not moderator") {
		t.Fatalf("member ignore: %d %s", rec.Code, rec.Body.String())
	}
	if view := getChain(t, s, cid); len(view.Records) != 0 {
		t.Fatalf("member ignore was stored: %+v", view.Records)
	}
	if rec := postChain(s, cid, author, "ignore", "", raw); rec.Code != http.StatusOK {
		t.Fatalf("creator ignore: %d %s", rec.Code, rec.Body.String())
	}
	view := getChain(t, s, cid)
	if len(view.Records) != 1 || view.Records[0].Kind != "ignore" || view.Records[0].PeerID != author.ID {
		t.Fatalf("chain: %+v", view.Records)
	}
}

// TestWallChainRejectsOversizeAndBan checks the generous record cap and a banned key.
func TestWallChainRejectsOversizeAndBan(t *testing.T) {
	s, cid := wallChainFixture(t)
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, id)
	prev := maxWallRecord
	maxWallRecord = 4
	t.Cleanup(func() { maxWallRecord = prev })
	if rec := postChain(s, cid, id, "msg", "", []byte("too-big")); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize: %d %s", rec.Code, rec.Body.String())
	}
	s.mu.RLock()
	c := s.communities[cid]
	s.mu.RUnlock()
	c.mu.Lock()
	c.banned[id.ID] = true
	c.mu.Unlock()
	if rec := postChain(s, cid, id, "msg", "", []byte("x")); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "banned") {
		t.Fatalf("banned wall: %d %s", rec.Code, rec.Body.String())
	}
	ts := time.Now().Unix()
	sig := id.Sign(cid, id.ID, ts, []byte("|hello"))
	body, _ := json.Marshal(map[string]any{
		"community_id": cid,
		"from":         id.ID,
		"to":           "",
		"payload":      "hello",
		"timestamp":    ts,
		"signature":    base64.StdEncoding.EncodeToString(sig),
		"public_key":   base64.StdEncoding.EncodeToString(id.PublicKey),
	})
	rec := httptest.NewRecorder()
	s.handleRelay(rec, httptest.NewRequest(http.MethodPost, "/v1/relay", bytes.NewReader(body)))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "banned") {
		t.Fatalf("banned relay: %d %s", rec.Code, rec.Body.String())
	}
}

// TestRelayNeedsPresence checks that a relay does not create a community.
func TestRelayNeedsPresence(t *testing.T) {
	s, cid := wallChainFixture(t)
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Now().Unix()
	sig := id.Sign(cid, id.ID, ts, []byte("|hello"))
	body, _ := json.Marshal(map[string]any{
		"community_id": cid,
		"from":         id.ID,
		"payload":      "hello",
		"timestamp":    ts,
		"signature":    base64.StdEncoding.EncodeToString(sig),
		"public_key":   base64.StdEncoding.EncodeToString(id.PublicKey),
	})
	rec := httptest.NewRecorder()
	s.handleRelay(rec, httptest.NewRequest(http.MethodPost, "/v1/relay", bytes.NewReader(body)))
	if rec.Code != http.StatusForbidden || len(s.communities) != 0 {
		t.Fatalf("relay: %d communities=%d", rec.Code, len(s.communities))
	}
}

// TestSilencedWallMessageHonorsExpiryAndUnsilence checks that the moderator's
// in-memory silence blocks only message appends, expires, and can be lifted.
func TestSilencedWallMessageHonorsExpiryAndUnsilence(t *testing.T) {
	s, cid := wallChainFixture(t)
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, id)
	c := s.existingCommunity(cid)

	c.mu.Lock()
	c.silenced[id.ID] = time.Now().Add(time.Hour).Unix()
	c.mu.Unlock()
	if rec := postChain(s, cid, id, "msg", "", []byte("blocked")); rec.Code != http.StatusForbidden {
		t.Fatalf("silenced message: %d %s", rec.Code, rec.Body.String())
	}

	c.mu.Lock()
	c.silenced[id.ID] = time.Now().Add(-time.Second).Unix()
	c.mu.Unlock()
	first := postChain(s, cid, id, "msg", "", []byte("after expiry"))
	if first.Code != http.StatusOK {
		t.Fatalf("expired silence: %d %s", first.Code, first.Body.String())
	}
	var created struct {
		Hash string `json:"hash"`
		Tip  string `json:"tip"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &created); err != nil || created.Tip == "" {
		t.Fatalf("created response: %+v, %v", created, err)
	}

	c.mu.Lock()
	c.silenced[id.ID] = time.Now().Add(time.Hour).Unix()
	c.mu.Unlock()
	if rec := postChain(s, cid, id, "msg", created.Tip, []byte("still blocked")); rec.Code != http.StatusForbidden {
		t.Fatalf("re-silenced message: %d %s", rec.Code, rec.Body.String())
	}
	c.mu.Lock()
	delete(c.silenced, id.ID)
	c.mu.Unlock()
	if rec := postChain(s, cid, id, "msg", created.Tip, []byte("unsilenced")); rec.Code != http.StatusOK {
		t.Fatalf("unsilenced message: %d %s", rec.Code, rec.Body.String())
	}
}
