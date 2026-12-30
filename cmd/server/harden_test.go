//go:build linux

package main

import (
	"bytes"
	"context"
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

// TestAuthLockoutUsesClientIPAndIPv6 checks that the lockout key is the same
// address failAuth records, including a forwarded visitor and a full IPv6 peer.
func TestAuthLockoutUsesClientIPAndIPv6(t *testing.T) {
	s := &Server{lockouts: map[string]*lockout{}}
	cid := "abcdef0123456789"

	req := httptest.NewRequest(http.MethodGet, "/v1/peers", nil)
	req.RemoteAddr = "[2001:db8::1]:4242"
	if got := clientIP(req); got != "2001:db8::1" {
		t.Fatalf("ipv6 peer %q", got)
	}

	fwd := httptest.NewRequest(http.MethodGet, "/v1/peers", nil)
	fwd.RemoteAddr = "127.0.0.1:9"
	fwd = fwd.WithContext(context.WithValue(fwd.Context(), clientIPContextKey{}, "8.8.8.8"))
	s.recordFailure("8.8.8.8", cid)
	s.lockouts["8.8.8.8|"+cid].until = time.Now().Add(time.Minute)
	rec := httptest.NewRecorder()
	if s.checkAuthAllowed(rec, fwd, cid) {
		t.Fatal("forwarded visitor was not locked out")
	}
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("lockout status %d", rec.Code)
	}

	other := httptest.NewRequest(http.MethodGet, "/v1/peers", nil)
	other.RemoteAddr = "127.0.0.1:9"
	rec = httptest.NewRecorder()
	if !s.checkAuthAllowed(rec, other, cid) {
		t.Fatal("loopback inherited the forwarded lockout")
	}
}

// TestPeersRejectAMismatchedPeerID checks that a valid signature cannot name another peer.
func TestPeersRejectAMismatchedPeerID(t *testing.T) {
	s, cid := wallChainFixture(t)
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, id)
	other, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Now().Unix()
	sig := id.Sign(cid, other.ID, ts, []byte("list"))
	q := url.Values{}
	q.Set("community_id", cid)
	q.Set("peer_id", other.ID)
	q.Set("timestamp", itoa64(ts))
	q.Set("signature", base64.StdEncoding.EncodeToString(sig))
	q.Set("public_key", base64.StdEncoding.EncodeToString(id.PublicKey))
	q.Set("community_signature", testCommunityProofForPeer(cid, other.ID, id, ts, "list"))
	u := "/v1/peers?" + q.Encode()
	rec := httptest.NewRecorder()
	s.handlePeers(rec, httptest.NewRequest(http.MethodGet, u, nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("mismatched peer: %d %s", rec.Code, rec.Body.String())
	}
}

// TestPeersOmitsExpiredPresence checks the signed peer listing without
// waiting for the periodic cleanup pass.
func TestPeersOmitsExpiredPresence(t *testing.T) {
	s, cid := wallChainFixture(t)
	requester, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	active, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	expired, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, requester)
	announcePresence(t, s, cid, active)
	announcePresence(t, s, cid, expired)
	c := s.existingCommunity(cid)
	c.mu.Lock()
	c.peers[expired.ID].LastSeen = time.Now().Unix() - presenceTTL - 1
	c.mu.Unlock()

	q := signedSensitiveReadQuery(cid, requester, "list", "list")
	rec := httptest.NewRecorder()
	s.handlePeers(rec, httptest.NewRequest(http.MethodGet, "/v1/peers?"+q.Encode(), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("peer list: %d %s", rec.Code, rec.Body.String())
	}
	var page struct {
		Peers []struct {
			PeerID string `json:"peer_id"`
		} `json:"peers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	for _, peer := range page.Peers {
		if peer.PeerID == expired.ID {
			t.Fatal("expired peer was returned")
		}
		if peer.PeerID == active.ID {
			return
		}
	}
	t.Fatal("current peer was not returned")
}

// TestRoleRequiresAMatchingSignature checks that GET /v1/role is signed
// and that the claimed peer id is the hash of the key.
func TestRoleRequiresAMatchingSignature(t *testing.T) {
	s, cid := wallChainFixture(t)
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store.SetCreator(cid, id.ID); err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, id)

	rec := httptest.NewRecorder()
	s.handleRole(rec, httptest.NewRequest(http.MethodGet, "/v1/role?community_id="+cid+"&peer_id="+id.ID, nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unsigned role: %d %s", rec.Code, rec.Body.String())
	}

	ts := time.Now().Unix()
	sig := id.Sign(cid, id.ID, ts, []byte("role"))
	q := url.Values{}
	q.Set("community_id", cid)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", itoa64(ts))
	q.Set("signature", base64.StdEncoding.EncodeToString(sig))
	q.Set("public_key", base64.StdEncoding.EncodeToString(id.PublicKey))
	q.Set("community_signature", testCommunityProof(cid, id, ts, "role"))
	u := "/v1/role?" + q.Encode()
	rec = httptest.NewRecorder()
	s.handleRole(rec, httptest.NewRequest(http.MethodGet, u, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("signed role: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Role string `json:"role"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Role != "creator" {
		t.Fatalf("role %+v err %v", out, err)
	}

	other, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	sig = id.Sign(cid, other.ID, ts, []byte("role"))
	q = url.Values{}
	q.Set("community_id", cid)
	q.Set("peer_id", other.ID)
	q.Set("timestamp", itoa64(ts))
	q.Set("signature", base64.StdEncoding.EncodeToString(sig))
	q.Set("public_key", base64.StdEncoding.EncodeToString(id.PublicKey))
	q.Set("community_signature", testCommunityProofForPeer(cid, other.ID, id, ts, "role"))
	u = "/v1/role?" + q.Encode()
	rec = httptest.NewRecorder()
	s.handleRole(rec, httptest.NewRequest(http.MethodGet, u, nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("mismatched role: %d %s", rec.Code, rec.Body.String())
	}
}

// TestWallGetDoesNotCreateACommunity checks that an unauthenticated wall
// read is refused without materializing a community in memory.
func TestWallGetDoesNotCreateACommunity(t *testing.T) {
	s, cid := wallChainFixture(t)
	rec := httptest.NewRecorder()
	s.handleWall(rec, httptest.NewRequest(http.MethodGet, "/v1/wall?community_id="+cid, nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unsigned get: %d %s", rec.Code, rec.Body.String())
	}
	if s.existingCommunity(cid) != nil {
		t.Fatal("wall read created a community")
	}
}

// TestAdminRoutesStayLocal checks that metrics, alerts, and a blocklist
// reload refuse a remote TCP peer and answer a loopback peer.
func TestAdminRoutesStayLocal(t *testing.T) {
	s := &Server{communities: map[string]*Community{}}
	remote := httptest.NewRequest(http.MethodGet, "/v1/metrics", nil)
	remote.RemoteAddr = "8.8.8.8:9"
	rec := httptest.NewRecorder()
	s.handleMetrics(rec, remote)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("remote metrics: %d", rec.Code)
	}

	local := httptest.NewRequest(http.MethodGet, "/v1/metrics", nil)
	local.RemoteAddr = "127.0.0.1:9"
	rec = httptest.NewRecorder()
	s.handleMetrics(rec, local)
	if rec.Code != http.StatusOK {
		t.Fatalf("local metrics: %d %s", rec.Code, rec.Body.String())
	}

	// The proxy socket is loopback, but the forwarded visitor is not.
	proxied := httptest.NewRequest(http.MethodGet, "/v1/metrics", nil)
	proxied.RemoteAddr = "127.0.0.1:9"
	proxied = proxied.WithContext(context.WithValue(proxied.Context(), clientIPContextKey{}, "8.8.8.8"))
	rec = httptest.NewRecorder()
	s.handleMetrics(rec, proxied)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("proxied metrics: %d", rec.Code)
	}

	alert := httptest.NewRequest(http.MethodGet, "/v1/alert", nil)
	alert.RemoteAddr = "8.8.8.8:9"
	rec = httptest.NewRecorder()
	s.handleAlert(rec, alert)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("remote alert: %d", rec.Code)
	}

	upd := httptest.NewRequest(http.MethodPost, "/v1/blocklist/update", bytes.NewReader(nil))
	upd.RemoteAddr = "127.0.0.1:9"
	rec = httptest.NewRecorder()
	s.handleBlocklistUpdate(rec, upd)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"reloaded"`)) {
		t.Fatalf("reload: %d %s", rec.Code, rec.Body.String())
	}
}

// TestTemplateGetIncludesRevisionMetadata checks that the stylesheet response
// carries the same revision used by the client cache freshness check.
func TestTemplateGetIncludesRevisionMetadata(t *testing.T) {
	s, _ := wallChainFixture(t)
	const id = "themeone"
	if _, err := s.store.SaveTemplateUpload(id, "Army", "<p>one</p>", "body{color:#111}", "", "", "", 100); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	s.handleTemplateGet(rec, httptest.NewRequest(http.MethodGet, "/v1/template?id="+id, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var out map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["id"] != id || out["created_at"] != "100" || out["version"] != "1" {
		t.Fatalf("template metadata = %+v", out)
	}
}

// itoa64 formats a unix timestamp for a query string.
func itoa64(n int64) string {
	return strconv.FormatInt(n, 10)
}
