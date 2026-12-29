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
	if rec.Code != http.StatusNoContent || !strings.Contains(buf.String(), "updated") || !strings.Contains(buf.String(), "version "+next) {
		t.Fatalf("update: %s", buf.String())
	}

	s.mu.Lock()
	raw, err := json.Marshal(s.communities[cid].peers[id.ID])
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "version") || strings.Contains(string(raw), "Version") {
		t.Fatalf("peer list would leak the claim: %s", raw)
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
