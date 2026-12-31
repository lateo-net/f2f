package main

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/session"
)

// TestShortServerSilenceDoesNotOpenFallback checks that one failed probe leaves
// the last list in place and keeps the directory closed.
func TestShortServerSilenceDoesNotOpenFallback(t *testing.T) {
	c, communityID, peerID := newKnownPeersTestClient(t)
	now := time.Now()
	c.mu.Lock()
	c.serverChecked = now
	c.serverOK = false
	c.serverSeenAt = now.Add(-8 * time.Second)
	c.peerListOK[communityID] = true
	c.peerListAt[communityID] = now.Add(-8 * time.Second)
	c.peers[communityID] = []PeerView{{PeerID: peerID}}
	c.directorySeen = now.Add(-8 * time.Second)
	c.directoryEpoch[communityID] = []directoryEpochPeer{{PeerID: peerID}}
	c.expireServerAdmissionLocked(now)
	fallback := c.directoryFallbackLocked(communityID, now)
	listOK := c.peerListOK[communityID]
	allowed := c.newSessionAllowedLocked(peerID, communityID)
	c.mu.Unlock()
	if fallback {
		t.Fatal("fallback opened before 64 seconds")
	}
	if !listOK || !allowed {
		t.Fatal("last server list stopped admitting during a short silence")
	}
}

// TestConfirmedOutageOpensFallback checks that 64 seconds without a peer that
// still sees the server opens the directory.
func TestConfirmedOutageOpensFallback(t *testing.T) {
	c, communityID, _ := newKnownPeersTestClient(t)
	now := time.Now()
	c.mu.Lock()
	c.serverChecked = now
	c.serverOK = false
	c.serverSeenAt = now.Add(-serverOutageConfirm)
	c.peerListOK[communityID] = true
	c.peerListAt[communityID] = now.Add(-serverOutageConfirm)
	c.directorySeen = now.Add(-serverOutageConfirm)
	c.directoryEpoch[communityID] = []directoryEpochPeer{{PeerID: strings.Repeat("b", 64)}}
	c.expireServerAdmissionLocked(now)
	fallback := c.directoryFallbackLocked(communityID, now)
	c.mu.Unlock()
	if !fallback {
		t.Fatal("fallback stayed closed after a confirmed outage")
	}
}

// TestPeerSightHoldsFallback checks that a connected peer who still sees the
// server keeps this client out of fallback, and that a stale list then stops
// admitting new sessions.
func TestPeerSightHoldsFallback(t *testing.T) {
	c, communityID, peerID := newKnownPeersTestClient(t)
	now := time.Now()
	c.mu.Lock()
	c.serverChecked = now
	c.serverOK = false
	c.serverSeenAt = now.Add(-serverOutageConfirm)
	c.peerListOK[communityID] = true
	c.peerListAt[communityID] = now.Add(-serverListGrace)
	c.directorySeen = now.Add(-serverOutageConfirm)
	c.directoryEpoch[communityID] = []directoryEpochPeer{{PeerID: peerID}}
	c.conns[peerID] = &session.SecureConn{}
	c.linkCommunity[peerID] = communityID
	c.serverSight[communityID] = map[string]time.Time{peerID: now.Add(-8 * time.Second)}
	c.expireServerAdmissionLocked(now)
	fallback := c.directoryFallbackLocked(communityID, now)
	listOK := c.peerListOK[communityID]
	allowed := c.newSessionAllowedLocked(peerID, communityID)
	c.mu.Unlock()
	if fallback {
		t.Fatal("fallback opened while a connected peer still saw the server")
	}
	if listOK || allowed {
		t.Fatal("stale server list kept admitting new sessions")
	}
}

// TestServerSightRejectsBadReplies checks unsigned, stale, and disconnected replies.
func TestServerSightRejectsBadReplies(t *testing.T) {
	c, communityID, _ := newKnownPeersTestClient(t)
	secret := "test-secret-with-letters-123"
	remote, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	comm := CommunityConfig{ID: communityID, Secret: secret}
	c.config.Communities = []CommunityConfig{comm}
	now := time.Now()

	reply, err := signSightForTest(remote, comm, now.Unix())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}

	c.acceptServerSight(remote.ID, comm, raw)
	c.mu.Lock()
	_, stored := c.serverSight[communityID][remote.ID]
	c.mu.Unlock()
	if stored {
		t.Fatal("reply from a disconnected peer was stored")
	}

	c.mu.Lock()
	c.conns[remote.ID] = &session.SecureConn{}
	c.linkCommunity[remote.ID] = communityID
	c.mu.Unlock()

	bad := reply
	bad.Signature = ""
	badRaw, _ := json.Marshal(bad)
	c.acceptServerSight(remote.ID, comm, badRaw)

	stale, err := signSightForTest(remote, comm, now.Add(-serverSightFresh-time.Second).Unix())
	if err != nil {
		t.Fatal(err)
	}
	staleRaw, _ := json.Marshal(stale)
	c.acceptServerSight(remote.ID, comm, staleRaw)

	c.mu.Lock()
	_, stored = c.serverSight[communityID][remote.ID]
	c.mu.Unlock()
	if stored {
		t.Fatal("unsigned or stale reply was stored")
	}

	c.acceptServerSight(remote.ID, comm, raw)
	c.mu.Lock()
	seen := c.serverSight[communityID][remote.ID]
	c.mu.Unlock()
	if seen.IsZero() {
		t.Fatal("fresh signed reply was ignored")
	}
}

// signSightForTest signs one sight reply as the remote peer.
func signSightForTest(id *protocol.PeerIdentity, comm CommunityConfig, serverSeen int64) (serverSightReply, error) {
	ts := time.Now().Unix()
	msg := serverSightReply{
		CommunityID: comm.ID,
		PeerID:      id.ID,
		Timestamp:   ts,
		ServerSeen:  serverSeen,
		PublicKey:   base64.StdEncoding.EncodeToString(id.PublicKey),
	}
	payload := serverSightReplyPayload(msg)
	msg.Signature = base64.StdEncoding.EncodeToString(id.Sign(comm.ID, id.ID, ts, payload))
	key, err := protocol.DeriveCommunityKey(comm.ID, comm.Secret)
	if err != nil {
		return serverSightReply{}, err
	}
	msg.CommunitySignature = base64.StdEncoding.EncodeToString(key.Sign(comm.ID, id.ID, ts, payload))
	return msg, nil
}
