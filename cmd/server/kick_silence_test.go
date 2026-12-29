//go:build linux

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"f2f/internal/protocol"
)

// postModAction sends one signed moderation action through the server handler.
func postModAction(t *testing.T, s *Server, cid string, actor *protocol.PeerIdentity, target, action string) *httptest.ResponseRecorder {
	t.Helper()
	ts := time.Now().Unix()
	payload := []byte(action + "|" + target)
	sig := actor.Sign(cid, actor.ID, ts, payload)
	body, err := json.Marshal(map[string]any{
		"community_id": cid,
		"peer_id":      actor.ID,
		"target":       target,
		"action":       action,
		"timestamp":    ts,
		"signature":    base64.StdEncoding.EncodeToString(sig),
		"public_key":   base64.StdEncoding.EncodeToString(actor.PublicKey),
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/mod", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	s.handleMod(rec, req)
	return rec
}

// TestKickBlocksReconnectForConfiguredSilence checks that kick uses the
// configured silence deadline and rejects reconnection until it expires.
func TestKickBlocksReconnectForConfiguredSilence(t *testing.T) {
	s, cid, _, moderator, other := newCommunityItemFixture(t)
	s.silenceDuration = 2 * time.Minute
	rec := postModAction(t, s, cid, moderator, other.ID, "kick")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("kick: %d %s", rec.Code, rec.Body.String())
	}

	c := s.communities[cid]
	c.mu.RLock()
	_, present := c.peers[other.ID]
	until := c.silenced[other.ID]
	c.mu.RUnlock()
	if present {
		t.Fatal("kicked peer remains present")
	}
	if until < time.Now().Add(time.Minute).Unix() {
		t.Fatalf("kick did not use configured silence duration: %d", until)
	}

	rec = postPresence(s, cid, other, "", true)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "silenced") {
		t.Fatalf("reconnect during silence: %d %s", rec.Code, rec.Body.String())
	}

	c.mu.Lock()
	c.silenced[other.ID] = time.Now().Add(-time.Second).Unix()
	c.mu.Unlock()
	rec = postPresence(s, cid, other, "", true)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("reconnect after silence expiry: %d %s", rec.Code, rec.Body.String())
	}
}

// TestSilenceAndKickShareConfiguredDuration checks that silence and kick use
// the same deadline and that kick never shortens an existing silence.
func TestSilenceAndKickShareConfiguredDuration(t *testing.T) {
	s, cid, _, moderator, other := newCommunityItemFixture(t)
	s.silenceDuration = 3 * time.Minute
	rec := postModAction(t, s, cid, moderator, other.ID, "silence")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("silence: %d %s", rec.Code, rec.Body.String())
	}
	c := s.communities[cid]
	c.mu.RLock()
	until := c.silenced[other.ID]
	c.mu.RUnlock()
	if until < time.Now().Add(2*time.Minute).Unix() {
		t.Fatalf("silence duration not applied: %d", until)
	}

	rec = postModAction(t, s, cid, moderator, other.ID, "kick")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("kick after silence: %d %s", rec.Code, rec.Body.String())
	}
	c.mu.RLock()
	kickUntil := c.silenced[other.ID]
	c.mu.RUnlock()
	if kickUntil < until {
		t.Fatalf("kick shortened the silence: before=%d after=%d", until, kickUntil)
	}
}

// TestSilenceForDefaults checks the thirty-minute default and custom duration.
func TestSilenceForDefaults(t *testing.T) {
	s := &Server{}
	if got := s.silenceFor(); got != 30*time.Minute {
		t.Fatalf("default silence duration = %s", got)
	}
	s.silenceDuration = 45 * time.Second
	if got := s.silenceFor(); got != 45*time.Second {
		t.Fatalf("configured silence duration = %s", got)
	}
}
