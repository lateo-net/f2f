package main

import (
	"net"
	"sync/atomic"
	"testing"
	"time"

	clientapi "f2f/internal/client"
	"f2f/internal/protocol"
	"f2f/internal/session"
)

// smallerPeerPair returns a local identity that is allowed to initiate the link.
func smallerPeerPair(t *testing.T, c *Client) *protocol.PeerIdentity {
	t.Helper()
	remote, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if c.identity.ID > remote.ID {
		c.identity, remote = remote, c.identity
	}
	return remote
}

// serveDirectPeer accepts handshakes and keeps each session until the test closes it.
func serveDirectPeer(t *testing.T, ln net.Listener, remote *protocol.PeerIdentity, secret string) (<-chan *session.SecureConn, *atomic.Int32) {
	t.Helper()
	sessions := make(chan *session.SecureConn, 4)
	var accepts atomic.Int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			accepts.Add(1)
			go func() {
				defer conn.Close()
				if _, _, _, err := clientapi.HandleHandshake(conn, remote); err != nil {
					return
				}
				localNonce, remoteNonce, err := session.ExchangeNonces(conn)
				if err != nil {
					return
				}
				sendKey, recvKey := session.DeriveSessionKeys(secret, localNonce, remoteNonce, false)
				sec, err := session.NewSecureConn(conn, sendKey, recvKey)
				if err != nil {
					return
				}
				sessions <- sec
				for {
					if _, err := sec.ReadMessage(); err != nil {
						return
					}
				}
			}()
		}
	}()
	return sessions, &accepts
}

// waitDirectSession waits until the client installed a session for peerID.
func waitDirectSession(t *testing.T, c *Client, peerID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		c.mu.RLock()
		connected := c.conns[peerID] != nil
		c.mu.RUnlock()
		if connected {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("client did not install the direct session")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestClosedSessionRedialsWhileListIsFresh checks that a dropped direct link
// is opened again immediately when the last server list is still fresh.
func TestClosedSessionRedialsWhileListIsFresh(t *testing.T) {
	c, communityID, _ := newKnownPeersTestClient(t)
	remote := smallerPeerPair(t, c)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	secret := c.config.Communities[0].Secret
	c.config.ServerURL = "http://127.0.0.1:1"
	c.peers[communityID] = []PeerView{{PeerID: remote.ID, Endpoint: ln.Addr().String()}}
	c.peerListOK[communityID] = true
	sessions, accepts := serveDirectPeer(t, ln, remote, secret)

	c.autoConnectCommunity(communityID)
	var first *session.SecureConn
	select {
	case first = <-sessions:
	case <-time.After(5 * time.Second):
		t.Fatal("first handshake did not reach the local peer")
	}
	waitDirectSession(t, c, remote.ID)
	_ = first.Close()

	select {
	case second := <-sessions:
		defer second.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("closed session did not redial while the peer list was fresh")
	}
	waitDirectSession(t, c, remote.ID)
	if got := accepts.Load(); got < 2 {
		t.Fatalf("accept count = %d, want a second dial", got)
	}

	c.mu.Lock()
	sec := c.revokeDirectConnLocked(remote.ID, communityID)
	c.mu.Unlock()
	if sec != nil {
		_ = sec.Close()
	}
}

// TestReconnectClosedPeerRequiresFreshAdmission checks that a stale list or a
// peer missing from that list does not start a new dial.
func TestReconnectClosedPeerRequiresFreshAdmission(t *testing.T) {
	c, communityID, _ := newKnownPeersTestClient(t)
	peerID := "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
	key := communityID + "|" + peerID
	c.config.ServerURL = "http://127.0.0.1:1"
	c.identity.ID = "0000000000000000000000000000000000000000000000000000000000000000"
	c.peers[communityID] = []PeerView{{PeerID: peerID, Endpoint: "127.0.0.1:1"}}
	c.peerListOK[communityID] = false
	c.reconnectClosedPeer(peerID, communityID)
	c.mu.RLock()
	_, dialing := c.dialing[key]
	c.mu.RUnlock()
	if dialing {
		t.Fatal("stale list started a reconnect dial")
	}

	c.mu.Lock()
	c.peerListOK[communityID] = true
	c.peers[communityID] = nil
	c.mu.Unlock()
	c.reconnectClosedPeer(peerID, communityID)
	c.mu.RLock()
	_, dialing = c.dialing[key]
	c.mu.RUnlock()
	if dialing {
		t.Fatal("departed peer started a reconnect dial")
	}
}

// TestRapidSessionCloseKeepsDialBackoff checks that a second close inside the
// heartbeat window does not redial immediately.
func TestRapidSessionCloseKeepsDialBackoff(t *testing.T) {
	c, communityID, _ := newKnownPeersTestClient(t)
	peerID := "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
	key := communityID + "|" + peerID
	c.config.ServerURL = "http://127.0.0.1:1"
	c.identity.ID = "0000000000000000000000000000000000000000000000000000000000000000"
	c.peers[communityID] = []PeerView{{PeerID: peerID, Endpoint: "127.0.0.1:1"}}
	c.peerListOK[communityID] = true
	c.directClosedAt[key] = time.Now()

	c.reconnectClosedPeer(peerID, communityID)
	c.mu.RLock()
	_, dialing := c.dialing[key]
	retry := c.dialRetryAt[key]
	c.mu.RUnlock()
	if dialing {
		t.Fatal("rapid close started an immediate reconnect dial")
	}
	if retry.IsZero() || !retry.After(time.Now()) {
		t.Fatalf("rapid close retry = %v, want a future backoff", retry)
	}
}
