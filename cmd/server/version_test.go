//go:build linux

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/version"
)

// TestBotPeersIncludesVersion checks that /peers names the announced build.
// A peer that has not announced one is shown as unknown.
func TestBotPeersIncludesVersion(t *testing.T) {
	const cid = "abcdef0123456789abcdef0123456789"
	const peer = "0123456789abcdef"
	s := &Server{
		communities: map[string]*Community{
			cid: {
				peers: map[string]*PeerInfo{
					peer: {
						Endpoint: "127.0.0.1:9",
						LastSeen: time.Now().Unix(),
						Version:  "0123456789ab 2026-12-13 dirty",
					},
				},
			},
		},
	}
	got := s.botPeers(cid)
	if !strings.Contains(got, "01234567") || !strings.Contains(got, "127.0.0.1:9") || !strings.Contains(got, "0123456789ab 2026-12-13 dirty") {
		t.Fatalf("line: %q", got)
	}
	s.communities[cid].peers[peer].Version = ""
	if got = s.botPeers(cid); !strings.Contains(got, "unknown") {
		t.Fatalf("empty: %q", got)
	}
}

// TestBotPeersOmitsExpiredPresence checks that stale entries are not presented
// as online, including when they are the only entries left before cleanup.
func TestBotPeersOmitsExpiredPresence(t *testing.T) {
	const cid = "abcdef0123456789abcdef0123456789"
	now := time.Now().Unix()
	s := &Server{communities: map[string]*Community{
		cid: {peers: map[string]*PeerInfo{
			"fresh-peer":   {PeerID: "fresh-peer", Endpoint: "127.0.0.1:9", LastSeen: now},
			"expired-peer": {PeerID: "expired-peer", Endpoint: "127.0.0.1:400000", LastSeen: now - presenceTTL - 1},
		}},
	}}
	got := s.botPeers(cid)
	if !strings.Contains(got, "fresh-p") || strings.Contains(got, "expired-p") || strings.Contains(got, "127.0.0.1:400000") {
		t.Fatalf("peer list contains stale entry: %q", got)
	}

	s.communities[cid].peers["fresh-peer"].LastSeen = now - presenceTTL - 1
	if got = s.botPeers(cid); !strings.Contains(got, "Aucun pair en ligne") {
		t.Fatalf("expired-only list: %q", got)
	}
}

// postPresence sends one heartbeat. goodSig false uses a signature that will not verify.
func postPresence(s *Server, cid string, id *protocol.PeerIdentity, claimed string, goodSig bool) *httptest.ResponseRecorder {
	ts := time.Now().Unix()
	pub := base64.StdEncoding.EncodeToString(id.PublicKey)
	payload := protocol.PresenceBody("127.0.0.1:40000", "", pub, "")
	sig := bytes.Repeat([]byte{1}, 64)
	if goodSig {
		sig = id.Sign(cid, id.ID, ts, payload)
	}
	body, _ := json.Marshal(map[string]any{
		"community_id":        cid,
		"community_signature": testCommunityProof(cid, id, ts, string(payload)),
		"peer_id":             id.ID,
		"endpoint":            "127.0.0.1:40000",
		"public_key":          pub,
		"version":             claimed,
		"timestamp":           ts,
		"signature":           base64.StdEncoding.EncodeToString(sig),
	})
	rec := httptest.NewRecorder()
	s.handlePresence(rec, httptest.NewRequest(http.MethodPost, "/v1/presence", bytes.NewReader(body)))
	return rec
}

// TestPresenceLogsTheClientVersionAndAnswersWithTheServer covers an accepted
// heartbeat, a later change, a ban, and a bad signature. The server version
// header is present only on the accepted responses.
func TestPresenceLogsTheClientVersionAndAnswersWithTheServer(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	s, cid := wallChainFixture(t)
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	claimed := "0123456789ab 2026-12-13 dirty"
	rec := postPresence(s, cid, id, claimed, true)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("accept: %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get(version.Header); got != version.Current() {
		t.Fatalf("header %q", got)
	}
	if strings.Count(buf.String(), "joined") != 1 || !strings.Contains(buf.String(), "version "+claimed) {
		t.Fatalf("join log: %s", buf.String())
	}

	rec = postPresence(s, cid, id, claimed, true)
	if rec.Code != http.StatusNoContent || strings.Count(buf.String(), "joined") != 1 {
		t.Fatalf("repeat: %d %s", rec.Code, buf.String())
	}

	next := "0123456789ab 2026-12-13 clean"
	rec = postPresence(s, cid, id, next, true)
	if rec.Code != http.StatusNoContent || strings.Contains(buf.String(), "updated") {
		t.Fatalf("claim change inside the gap: %s", buf.String())
	}
	s.mu.Lock()
	c := s.communities[cid]
	s.mu.Unlock()
	c.mu.Lock()
	prev := c.claimAnnounced[id.ID]
	prev.at = time.Now().Add(-claimAnnounceGap)
	c.claimAnnounced[id.ID] = prev
	c.mu.Unlock()
	rec = postPresence(s, cid, id, next, true)
	if rec.Code != http.StatusNoContent || !strings.Contains(buf.String(), "updated") || !strings.Contains(buf.String(), "version "+next) {
		t.Fatalf("update: %s", buf.String())
	}

	s.mu.Lock()
	raw, err := json.Marshal(s.communities[cid].peers[id.ID])
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"version":"`+next+`"`) || !strings.Contains(string(raw), `"compat":0`) {
		t.Fatalf("peer list omitted the claim: %s", raw)
	}

	s.mu.Lock()
	s.communities[cid].banned[id.ID] = true
	s.mu.Unlock()
	rec = postPresence(s, cid, id, next, true)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("ban: %d", rec.Code)
	}
	if rec.Header().Get(version.Header) != "" {
		t.Fatal("banned response carried the server version")
	}
	if strings.Count(buf.String(), "rejected") != 1 || !strings.Contains(buf.String(), "banned version "+next) {
		t.Fatalf("ban log: %s", buf.String())
	}
	postPresence(s, cid, id, next, true)
	if strings.Count(buf.String(), "rejected") != 1 {
		t.Fatalf("ban repeated: %s", buf.String())
	}

	rec = postPresence(s, cid, id, "evil\ninjected", false)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("sig: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get(version.Header) != "" {
		t.Fatal("rejected signature carried the server version")
	}
	if !strings.Contains(buf.String(), "invalid signature version evilinjected") {
		t.Fatalf("sig log: %s", buf.String())
	}
}

// postPresenceCompat sends one heartbeat that also announces a compatibility number.
func postPresenceCompat(s *Server, cid string, id *protocol.PeerIdentity, claimed string, compat int) *httptest.ResponseRecorder {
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
		"version":             claimed,
		"compat":              compat,
		"timestamp":           ts,
		"signature":           base64.StdEncoding.EncodeToString(sig),
	})
	rec := httptest.NewRecorder()
	s.handlePresence(rec, httptest.NewRequest(http.MethodPost, "/v1/presence", bytes.NewReader(body)))
	return rec
}

// TestPeersPublishVersionAndCompat checks that members see the unsigned claims,
// that a missing compat stays 0, and that an oversized compat is stored as 0.
func TestPeersPublishVersionAndCompat(t *testing.T) {
	s, cid := wallChainFixture(t)
	reader, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	peer, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, reader)
	claimed := "0123456789ab 2026-12-13 dirty"
	rec := postPresenceCompat(s, cid, peer, claimed, protocol.Compat)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("accept: %d %s", rec.Code, rec.Body.String())
	}

	q := signedSensitiveReadQuery(cid, reader, "list", "list")
	list := httptest.NewRecorder()
	s.handlePeers(list, httptest.NewRequest(http.MethodGet, "/v1/peers?"+q.Encode(), nil))
	if list.Code != http.StatusOK {
		t.Fatalf("peers: %d %s", list.Code, list.Body.String())
	}
	var page struct {
		Peers []struct {
			PeerID  string `json:"peer_id"`
			Version string `json:"version"`
			Compat  int    `json:"compat"`
		} `json:"peers"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range page.Peers {
		if row.PeerID != peer.ID {
			continue
		}
		found = true
		if row.Version != claimed || row.Compat != protocol.Compat {
			t.Fatalf("published claim: %+v", row)
		}
	}
	if !found {
		t.Fatal("announced peer missing from the list")
	}

	s.mu.Lock()
	c := s.communities[cid]
	s.mu.Unlock()
	c.mu.Lock()
	events, _ := peerEventsSince(c, 0)
	c.mu.Unlock()
	seen := false
	for _, ev := range events {
		if ev.PeerID == peer.ID && ev.Online {
			seen = true
			if ev.Version != claimed || ev.Compat != protocol.Compat {
				t.Fatalf("event claim: %+v", ev)
			}
		}
	}
	if !seen {
		t.Fatal("join event omitted the claim")
	}

	rec = postPresenceCompat(s, cid, peer, claimed, 2048)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("oversized compat: %d %s", rec.Code, rec.Body.String())
	}
	s.mu.Lock()
	stored := s.communities[cid].peers[peer.ID]
	s.mu.Unlock()
	if stored == nil || stored.Compat != 0 {
		t.Fatalf("oversized compat stored as %+v", stored)
	}
}

// TestClaimOnlyPresenceDoesNotFloodEvents checks that rewriting version or
// compat stores the new claim immediately, and that the event log is not
// filled until the claim gap has passed.
func TestClaimOnlyPresenceDoesNotFloodEvents(t *testing.T) {
	s, cid := wallChainFixture(t)
	peer, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if rec := postPresenceCompat(s, cid, peer, "build-a", protocol.Compat); rec.Code != http.StatusNoContent {
		t.Fatalf("join: %d %s", rec.Code, rec.Body.String())
	}
	s.mu.Lock()
	c := s.communities[cid]
	s.mu.Unlock()
	c.mu.Lock()
	before := c.peerSeq
	c.mu.Unlock()

	for i := 0; i < 8; i++ {
		claimed := "build-" + strconv.Itoa(i)
		if rec := postPresenceCompat(s, cid, peer, claimed, protocol.Compat); rec.Code != http.StatusNoContent {
			t.Fatalf("claim %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	c.mu.Lock()
	stored := c.peers[peer.ID]
	after := c.peerSeq
	c.mu.Unlock()
	if stored == nil || stored.Version != "build-7" {
		t.Fatalf("stored claim: %+v", stored)
	}
	if after != before {
		t.Fatalf("claim-only changes published %d events", after-before)
	}

	c.mu.Lock()
	prev := c.claimAnnounced[peer.ID]
	prev.at = time.Now().Add(-claimAnnounceGap)
	c.claimAnnounced[peer.ID] = prev
	c.mu.Unlock()
	if rec := postPresenceCompat(s, cid, peer, "build-7", protocol.Compat); rec.Code != http.StatusNoContent {
		t.Fatalf("flush: %d %s", rec.Code, rec.Body.String())
	}
	c.mu.Lock()
	flushed := c.peerSeq
	events, _ := peerEventsSince(c, before)
	c.mu.Unlock()
	if flushed != before+1 || len(events) != 1 || events[0].Version != "build-7" {
		t.Fatalf("delayed claim seq %d events %+v", flushed, events)
	}
}
